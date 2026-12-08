package remote

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
)

var hashPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

type meta struct {
	Tag      string `json:"tag,omitempty"`
	Duration int64  `json:"duration"`
}

// Server keeps artifacts under Dir and answers the Turborepo remote cache API; a non-empty Token is required as a Bearer
// token, and the team query of a request is ignored.
type Server struct {
	Dir   string
	Token string
}

func (s Server) authorized(r *http.Request) bool {
	if s.Token == "" {
		return true
	}
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) == 1
}

func artifactName(hash string) string { return hash + ".artifact" }

func (s Server) readMeta(root *os.Root, hash string) (meta, int64, bool) {
	info, err := root.Stat(artifactName(hash))
	if err != nil || !info.Mode().IsRegular() {
		return meta{}, 0, false
	}
	var m meta
	if data, err := root.ReadFile(hash + ".meta"); err == nil {
		_ = json.Unmarshal(data, &m)
	}
	return m, info.Size(), true
}

func (s Server) open(w http.ResponseWriter) (*os.Root, bool) {
	if err := os.MkdirAll(s.Dir, 0o750); err != nil {
		fail(w, http.StatusInternalServerError, "cannot create the store")
		return nil, false
	}
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		fail(w, http.StatusInternalServerError, "cannot open the store")
		return nil, false
	}
	return root, true
}

func fail(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": msg}})
}

// ServeHTTP implements http.Handler for the artifact, status, query and events routes of the API.
func (s Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		fail(w, http.StatusUnauthorized, "missing or wrong token")
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, pathArtifacts)
	switch {
	case r.URL.Path == "/v8/artifacts" && r.Method == http.MethodPost:
		s.query(w, r)
	case !ok:
		fail(w, http.StatusNotFound, "not found")
	case rest == "status" && r.Method == http.MethodGet:
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"enabled"}`)
	case rest == "events" && r.Method == http.MethodPost:
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
		w.WriteHeader(http.StatusOK)
	case !hashPattern.MatchString(rest):
		fail(w, http.StatusBadRequest, "bad artifact hash")
	case r.Method == http.MethodGet || r.Method == http.MethodHead:
		s.read(w, r, rest)
	case r.Method == http.MethodPut:
		s.write(w, r, rest)
	default:
		fail(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s Server) read(w http.ResponseWriter, r *http.Request, hash string) {
	root, ok := s.open(w)
	if !ok {
		return
	}
	defer root.Close()
	m, size, ok := s.readMeta(root, hash)
	if !ok {
		fail(w, http.StatusNotFound, "artifact not found")
		return
	}
	f, err := root.Open(artifactName(hash))
	if err != nil {
		fail(w, http.StatusNotFound, "artifact not found")
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.Header().Set(headerTime, strconv.FormatInt(m.Duration, 10))
	if m.Tag != "" {
		w.Header().Set(headerTag, m.Tag)
	}
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = io.Copy(w, f)
	}
}

func (s Server) write(w http.ResponseWriter, r *http.Request, hash string) {
	root, ok := s.open(w)
	if !ok {
		return
	}
	defer root.Close()
	var nonce [8]byte
	_, _ = rand.Read(nonce[:])
	tmpName := hash + "." + hex.EncodeToString(nonce[:]) + ".tmp"
	tmp, err := root.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		fail(w, http.StatusInternalServerError, "cannot write the store")
		return
	}
	defer func() { _ = root.Remove(tmpName) }()
	_, cerr := io.Copy(tmp, http.MaxBytesReader(w, r.Body, MaxArtifact))
	if err := errors.Join(cerr, tmp.Close()); err != nil {
		code := http.StatusBadRequest
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			code = http.StatusRequestEntityTooLarge
		}
		fail(w, code, "cannot read the artifact")
		return
	}
	d, _ := strconv.ParseInt(r.Header.Get(headerTime), 10, 64)
	data, _ := json.Marshal(meta{Tag: r.Header.Get(headerTag), Duration: d})
	if err := root.WriteFile(hash+".meta", data, 0o600); err != nil {
		fail(w, http.StatusInternalServerError, "cannot write the store")
		return
	}
	if err := root.Rename(tmpName, artifactName(hash)); err != nil {
		fail(w, http.StatusInternalServerError, "cannot write the store")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_, _ = io.WriteString(w, `{"urls":[]}`)
}

func (s Server) query(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Hashes []string `json:"hashes"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "bad query")
		return
	}
	root, ok := s.open(w)
	if !ok {
		return
	}
	defer root.Close()
	out := map[string]any{}
	for _, h := range in.Hashes {
		if !hashPattern.MatchString(h) {
			out[h] = map[string]any{"error": map[string]string{"message": "bad artifact hash"}}
			continue
		}
		m, size, ok := s.readMeta(root, h)
		if !ok {
			out[h] = map[string]any{"error": map[string]string{"message": "artifact not found"}}
			continue
		}
		out[h] = map[string]any{"size": size, "taskDurationMs": m.Duration, "tag": m.Tag}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}
