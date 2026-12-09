package remote

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

var hashPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

const block = 4 << 10

var (
	storeMu sync.Mutex
	usages  = map[string]*usage{}
)

type usage struct {
	used     int64
	reserved int64
	sizes    map[string]int64
	pending  map[string]int
}

func cost(size int64) int64 { return (max(size, 1)+block-1)/block*block + block }

type meta struct {
	Tag      string `json:"tag,omitempty"`
	Duration int64  `json:"duration"`
	Size     int64  `json:"size"`
}

// Server keeps artifacts under Dir and answers the Turborepo remote cache API, ignoring the team query; a non-empty Token is required
// as a Bearer token, else only loopback hosts are answered. MaxUpload bounds one artifact (MaxArtifact when zero), MaxStore all (none when zero).
type Server struct {
	Dir       string
	Token     string
	MaxUpload int64
	MaxStore  int64
}

// LoopbackHost reports whether host, without a port, is localhost, a loopback address or a bracketed loopback IPv6 literal.
func LoopbackHost(host string) bool {
	if inner, ok := strings.CutPrefix(host, "["); ok {
		inner, ok = strings.CutSuffix(inner, "]")
		ip := net.ParseIP(inner)
		return ok && ip != nil && strings.Contains(inner, ":") && ip.IsLoopback()
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func requestHost(host string) string {
	if strings.HasPrefix(host, "[") {
		i := strings.Index(host, "]")
		if i < 0 {
			return host
		}
		if rest := host[i+1:]; rest == "" || (strings.HasPrefix(rest, ":") && !strings.Contains(rest[1:], ":")) {
			return host[:i+1]
		}
		return host
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return host
}

func (s Server) authorized(r *http.Request) bool {
	if s.Token == "" {
		return true
	}
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) == 1
}

func (Server) preflight(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, PUT, POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", preflightHeaders)
	w.WriteHeader(http.StatusNoContent)
}

func (s Server) maxUpload() int64 {
	if s.MaxUpload > 0 {
		return s.MaxUpload
	}
	return MaxArtifact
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
	if m.Size != info.Size() {
		m = meta{}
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
	if s.Token == "" && !LoopbackHost(requestHost(r.Host)) {
		fail(w, http.StatusForbidden, "a server without a token answers only requests addressed to a loopback host")
		return
	}
	if r.Method == http.MethodOptions {
		s.preflight(w)
		return
	}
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
	if r.ContentLength > s.maxUpload() {
		fail(w, http.StatusRequestEntityTooLarge, "the artifact is over the upload limit")
		return
	}
	root, ok := s.open(w)
	if !ok {
		return
	}
	defer root.Close()
	want := r.ContentLength
	if want < 0 {
		want = s.maxUpload()
	}
	if !s.reserve(w, root, hash, cost(want)) {
		return
	}
	defer s.release(hash, cost(want))
	var nonce [8]byte
	_, _ = rand.Read(nonce[:])
	tmpName := hash + "." + hex.EncodeToString(nonce[:]) + ".tmp"
	metaTmp := tmpName + ".meta"
	tmp, err := root.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		fail(w, http.StatusInternalServerError, "cannot write the store")
		return
	}
	defer func() { _ = root.Remove(tmpName); _ = root.Remove(metaTmp) }()
	n, cerr := io.Copy(tmp, http.MaxBytesReader(w, r.Body, want))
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
	data, _ := json.Marshal(meta{Tag: r.Header.Get(headerTag), Duration: d, Size: n})
	if err := root.WriteFile(metaTmp, data, 0o600); err != nil {
		fail(w, http.StatusInternalServerError, "cannot write the store")
		return
	}
	storeMu.Lock()
	defer storeMu.Unlock()
	if err := root.Rename(tmpName, artifactName(hash)); err != nil {
		fail(w, http.StatusInternalServerError, "cannot write the store")
		return
	}
	u := usages[s.storeKey()]
	if old, found := u.sizes[hash]; found {
		u.used -= cost(old)
	}
	u.sizes[hash], u.used = n, u.used+cost(n)
	if err := root.Rename(metaTmp, hash+".meta"); err != nil {
		fail(w, http.StatusInternalServerError, "cannot write the store")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_, _ = io.WriteString(w, `{"urls":[]}`)
}

func (s Server) reserve(w http.ResponseWriter, root *os.Root, hash string, size int64) bool {
	storeMu.Lock()
	defer storeMu.Unlock()
	u, err := s.usage(root)
	if err != nil {
		fail(w, http.StatusInternalServerError, "cannot read the store")
		return false
	}
	free := int64(0)
	if old, found := u.sizes[hash]; found && u.pending[hash] == 0 {
		free = cost(old)
	}
	if s.MaxStore > 0 && u.used-free+u.reserved+size > s.MaxStore {
		fail(w, http.StatusInsufficientStorage, "the store is full")
		return false
	}
	u.reserved += size
	u.pending[hash]++
	return true
}

func (s Server) release(hash string, size int64) {
	storeMu.Lock()
	defer storeMu.Unlock()
	u := usages[s.storeKey()]
	u.reserved -= size
	if u.pending[hash]--; u.pending[hash] == 0 {
		delete(u.pending, hash)
	}
}

func (s Server) storeKey() string {
	if abs, err := filepath.Abs(s.Dir); err == nil {
		return abs
	}
	return filepath.Clean(s.Dir)
}

// Prepare creates Dir, deletes the temporary files an earlier run left in it and counts its artifacts toward MaxStore.
func (s Server) Prepare() error {
	if err := os.MkdirAll(s.Dir, 0o750); err != nil {
		return err
	}
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	storeMu.Lock()
	defer storeMu.Unlock()
	_, err = s.usage(root)
	return err
}

func (s Server) usage(root *os.Root) (*usage, error) {
	if u := usages[s.storeKey()]; u != nil {
		return u, nil
	}
	d, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer d.Close()
	entries, err := d.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	u := &usage{sizes: map[string]int64{}, pending: map[string]int{}}
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(name, ".tmp") || strings.HasSuffix(name, ".tmp.meta") {
			_ = root.Remove(name)
			continue
		}
		hash, ok := strings.CutSuffix(name, ".artifact")
		if !ok {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		u.sizes[hash], u.used = info.Size(), u.used+cost(info.Size())
	}
	usages[s.storeKey()] = u
	return u, nil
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
