package remote

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// ErrSignature is returned for an artifact whose tag is missing or wrong while signing is on.
var ErrSignature = errors.New("artifact signature mismatch")

// DefaultTimeout bounds every request of a Client that sets none.
const DefaultTimeout = 30 * time.Second

const (
	pathArtifacts = "/v8/artifacts/"
	headerTag     = "x-artifact-tag"
	headerTime    = "x-artifact-duration"
	signContext   = "artifact-signature:v2"
)

// Client talks to a remote cache at API, the token to its host only; Team team_... is sent as teamId, others as slug; SignKey signs.
// UploadTimeout bounds Put (Timeout when zero); Preflight asks OPTIONS first, goes to its Location and follows redirects.
type Client struct {
	API           string
	Token         string
	Team          string
	SignKey       []byte
	Timeout       time.Duration
	UploadTimeout time.Duration
	Preflight     bool
	HTTP          *http.Client
}

const maxRedirects = 10

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	if !c.Preflight {
		return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return &http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return fmt.Errorf("the remote cache redirected more than %d times", maxRedirects)
		}
		if !sameOrigin(r.URL, via[0].URL) {
			r.Header.Del("Authorization")
		}
		if r.Header.Get("Authorization") != "" && insecure(r.URL) {
			return fmt.Errorf("the remote cache redirected to %s, plain http to a host that is not loopback, so the token is not sent", r.URL.Redacted())
		}
		return nil
	}}
}

func sameOrigin(a, b *url.URL) bool {
	return a.Scheme == b.Scheme && strings.EqualFold(a.Host, b.Host)
}

func insecure(u *url.URL) bool {
	return u.Scheme == "http" && !LoopbackHost(u.Hostname())
}

func (c *Client) request(ctx context.Context, method, hash string, body []byte, timeout time.Duration) (*http.Request, context.CancelFunc, error) {
	u, err := url.Parse(strings.TrimRight(c.API, "/") + pathArtifacts + url.PathEscape(hash))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, nil, fmt.Errorf("the remote cache address %q is not an http or https URL", c.API)
	}
	if c.Token != "" && u.Scheme == "http" && !LoopbackHost(u.Hostname()) {
		return nil, nil, fmt.Errorf("the remote cache address %q is plain http to a host that is not loopback, so the token is not sent (fix: use https)", c.API)
	}
	q := u.Query()
	switch {
	case strings.HasPrefix(c.Team, "team_"):
		q.Set("teamId", c.Team)
	case c.Team != "":
		q.Set("slug", c.Team)
	}
	u.RawQuery = q.Encode()
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	auth := c.Token != ""
	if c.Preflight {
		if u, auth, err = c.preflight(ctx, method, u); err != nil {
			cancel()
			return nil, nil, err
		}
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	if auth {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	req.Header.Set("User-Agent", "shinsoku")
	return req, cancel, nil
}

const preflightHeaders = "Authorization, Content-Type, User-Agent, " + headerTag + ", " + headerTime

func (c *Client) preflight(ctx context.Context, method string, u *url.URL) (*url.URL, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodOptions, u.String(), nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Access-Control-Request-Method", method)
	req.Header.Set("Access-Control-Request-Headers", preflightHeaders)
	req.Header.Set("User-Agent", "shinsoku")
	resp, err := c.http().Do(req)
	if err != nil {
		return nil, false, fmt.Errorf("preflight: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if err := status(resp); err != nil {
		return nil, false, fmt.Errorf("preflight: %w", err)
	}
	next := u
	if loc := resp.Header.Get("Location"); loc != "" {
		if next, err = u.Parse(loc); err != nil || (next.Scheme != "http" && next.Scheme != "https") || next.Host == "" {
			return nil, false, fmt.Errorf("preflight: the Location %q is not an http or https URL", loc)
		}
	}
	auth := c.Token != "" && allows(resp.Header.Values("Access-Control-Allow-Headers"), "authorization")
	if auth && insecure(next) {
		return nil, false, fmt.Errorf("preflight: %s is plain http to a host that is not loopback, so the token is not sent (fix: use https)", next.Redacted())
	}
	return next, auth && sameOrigin(next, u), nil
}

func allows(values []string, header string) bool {
	for _, v := range values {
		for name := range strings.SplitSeq(v, ",") {
			name = strings.TrimSpace(name)
			if name == "*" || strings.EqualFold(name, header) {
				return true
			}
		}
	}
	return false
}

func status(resp *http.Response) error {
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("the remote cache refused the credentials (HTTP %d)", resp.StatusCode)
	case resp.StatusCode/100 != 2:
		return fmt.Errorf("the remote cache answered HTTP %d", resp.StatusCode)
	}
	return nil
}

// KeyID names a signing key without revealing it, so trust earned under one key ends when the key changes; empty for no key.
func KeyID(key []byte) string {
	if len(key) == 0 {
		return ""
	}
	m := hmac.New(sha256.New, key)
	m.Write([]byte("shinsoku-remote-key-id:v1"))
	return hex.EncodeToString(m.Sum(nil)[:16])
}

// Tag is the base64 HMAC-SHA256 of an artifact under key, bound to its hash and team.
func Tag(key []byte, hash, team string, body []byte) string {
	sum, _ := tagOf(key, hash, team, int64(len(body)), bytes.NewReader(body))
	return base64.StdEncoding.EncodeToString(sum)
}

func tagOf(key []byte, hash, team string, size int64, body io.Reader) ([]byte, error) {
	m := hmac.New(sha256.New, key)
	field := func(b []byte) {
		_ = binary.Write(m, binary.LittleEndian, uint64(len(b)))
		m.Write(b)
	}
	field([]byte(signContext))
	field([]byte(hash))
	field([]byte(team))
	_ = binary.Write(m, binary.LittleEndian, size)
	if n, err := io.Copy(m, body); err != nil || n != size {
		return nil, errors.Join(err, errors.New("the artifact changed while it was verified"))
	}
	return m.Sum(nil), nil
}

func (c *Client) verify(hash string, size int64, body io.Reader, tag string) error {
	if len(c.SignKey) == 0 {
		return nil
	}
	got, err := base64.StdEncoding.DecodeString(tag)
	want, werr := tagOf(c.SignKey, hash, c.Team, size, body)
	if err != nil || werr != nil || !hmac.Equal(got, want) {
		return ErrSignature
	}
	return nil
}

func (c *Client) fetch(ctx context.Context, hash string, dst io.Writer) (int64, string, bool, error) {
	req, cancel, err := c.request(ctx, http.MethodGet, hash, nil, c.Timeout)
	if err != nil {
		return 0, "", false, err
	}
	defer cancel()
	resp, err := c.http().Do(req)
	if err != nil {
		return 0, "", false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return 0, "", false, nil
	}
	if err := status(resp); err != nil {
		return 0, "", false, err
	}
	n, err := io.Copy(dst, io.LimitReader(resp.Body, MaxArtifact+1))
	if err != nil {
		return 0, "", false, err
	}
	if n > MaxArtifact {
		return 0, "", false, fmt.Errorf("the remote artifact is over %d bytes", MaxArtifact)
	}
	return n, resp.Header.Get(headerTag), true, nil
}

// Get reads the artifact of hash: false for a missing one, ErrSignature for one that fails verification.
func (c *Client) Get(ctx context.Context, hash string) ([]byte, bool, error) {
	var body bytes.Buffer
	n, tag, found, err := c.fetch(ctx, hash, &body)
	if err != nil || !found {
		return nil, false, err
	}
	if err := c.verify(hash, n, bytes.NewReader(body.Bytes()), tag); err != nil {
		return nil, false, err
	}
	return body.Bytes(), true, nil
}

// Fetch writes the artifact of hash to dst, then verifies it from the start of dst: false for a missing one, ErrSignature for
// one that fails verification. dst is read back from offset zero, so it starts empty.
func (c *Client) Fetch(ctx context.Context, hash string, dst *os.File) (bool, error) {
	n, tag, found, err := c.fetch(ctx, hash, dst)
	if err != nil || !found {
		return false, err
	}
	if _, err := dst.Seek(0, io.SeekStart); err != nil {
		return false, err
	}
	if err := c.verify(hash, n, dst, tag); err != nil {
		return false, err
	}
	return true, nil
}

// Exists reports whether the remote cache holds hash.
func (c *Client) Exists(ctx context.Context, hash string) (bool, error) {
	req, cancel, err := c.request(ctx, http.MethodHead, hash, nil, c.Timeout)
	if err != nil {
		return false, err
	}
	defer cancel()
	resp, err := c.http().Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return false, nil
	}
	return true, status(resp)
}

// Put stores body as the artifact of hash, with the task duration in milliseconds, signed when a key is set.
func (c *Client) Put(ctx context.Context, hash string, body []byte, durationMS int64) error {
	if len(body) > MaxArtifact {
		return fmt.Errorf("the artifact is over %d bytes", MaxArtifact)
	}
	req, cancel, err := c.request(ctx, http.MethodPut, hash, body, cmp.Or(c.UploadTimeout, c.Timeout))
	if err != nil {
		return err
	}
	defer cancel()
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set(headerTime, strconv.FormatInt(durationMS, 10))
	if len(c.SignKey) > 0 {
		req.Header.Set(headerTag, Tag(c.SignKey, hash, c.Team, body))
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	return status(resp)
}
