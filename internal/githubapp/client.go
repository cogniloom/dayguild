package githubapp

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type APIError struct {
	Status    int
	RetryAt   time.Time
	RequestID string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("GitHub returned HTTP %d (request %s).", e.Status, e.RequestID)
}

type cachedToken struct {
	value  string
	expiry time.Time
}
type cacheEntry struct {
	body   []byte
	header http.Header
	etag   string
}
type Client struct {
	store      *Store
	http       *http.Client
	now        func() time.Time
	mu         sync.Mutex
	tokens     map[string]cachedToken
	cache      map[string]cacheEntry
	cacheBytes int
	blocked    map[int64]time.Time
}

func NewClient(s *Store, c Config) *Client {
	tr := c.Transport
	if tr == nil {
		tr = http.DefaultTransport
	}
	now := c.Clock
	if now == nil {
		now = time.Now
	}
	return &Client{store: s, http: &http.Client{Transport: tr, Timeout: 25 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}, now: now, tokens: map[string]cachedToken{}, cache: map[string]cacheEntry{}, blocked: map[int64]time.Time{}}
}
func privateKey(value string) (*rsa.PrivateKey, error) {
	b, _ := pem.Decode([]byte(value))
	if b == nil {
		return nil, fmt.Errorf("invalid GitHub App PEM")
	}
	var key *rsa.PrivateKey
	if v, e := x509.ParsePKCS1PrivateKey(b.Bytes); e == nil {
		key = v
	} else if v, e := x509.ParsePKCS8PrivateKey(b.Bytes); e == nil {
		key, _ = v.(*rsa.PrivateKey)
	}
	if key == nil || key.N.BitLen() < 2048 {
		return nil, fmt.Errorf("GitHub App requires an RSA key of at least 2048 bits")
	}
	if e := key.Validate(); e != nil {
		return nil, e
	}
	return key, nil
}
func (c *Client) jwt(a App) (string, error) {
	key, e := privateKey(a.PrivateKey)
	if e != nil {
		return "", e
	}
	enc := base64.RawURLEncoding.EncodeToString
	h := enc([]byte(`{"alg":"RS256","typ":"JWT"}`))
	p := enc([]byte(jsonText(map[string]any{"iat": c.now().Add(-60 * time.Second).Unix(), "exp": c.now().Add(8 * time.Minute).Unix(), "iss": fmt.Sprint(a.ID)})))
	message := h + "." + p
	digest := sha256.Sum256([]byte(message))
	sig, e := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if e != nil {
		return "", e
	}
	return message + "." + enc(sig), nil
}
func (c *Client) do(ctx context.Context, method, host, path, token string, data any, extra http.Header) ([]byte, http.Header, error) {
	if host != "https://api.github.com" && host != "https://github.com" {
		return nil, nil, fmt.Errorf("untrusted GitHub endpoint")
	}
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.ContainsAny(path, "\r\n\\") {
		return nil, nil, core.Bad("Invalid GitHub API path.")
	}
	var reader io.Reader
	if data != nil {
		reader = bytes.NewBufferString(jsonText(data))
	}
	req, e := http.NewRequestWithContext(ctx, method, host+path, reader)
	if e != nil {
		return nil, nil, e
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Strata-GitHub-App/"+core.Version)
	req.Header.Set("X-GitHub-Api-Version", APIVersion)
	if host == "https://github.com" {
		req.Header.Set("Accept", "application/json")
	}
	if data != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range extra {
		req.Header[k] = v
	}
	response, e := c.http.Do(req)
	if e != nil {
		return nil, nil, fmt.Errorf("GitHub transport failed: %w", e)
	}
	defer response.Body.Close()
	body, e := io.ReadAll(io.LimitReader(response.Body, (8<<20)+1))
	if e != nil {
		return nil, response.Header, e
	}
	if len(body) > 8<<20 {
		return nil, response.Header, fmt.Errorf("GitHub response exceeds 8 MB")
	}
	if response.StatusCode == 304 {
		return nil, response.Header, nil
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		problem := &APIError{Status: response.StatusCode, RequestID: bounded(response.Header.Get("X-GitHub-Request-Id"), 100)}
		if response.StatusCode == 429 || response.StatusCode == 403 && (response.Header.Get("Retry-After") != "" || response.Header.Get("X-RateLimit-Remaining") == "0" || strings.Contains(strings.ToLower(string(body)), "rate limit")) {
			problem.RetryAt = c.now().Add(time.Minute)
			if n, e := strconv.ParseInt(response.Header.Get("Retry-After"), 10, 64); e == nil && n > 0 {
				problem.RetryAt = c.now().Add(time.Duration(n) * time.Second)
			} else if t, e := http.ParseTime(response.Header.Get("Retry-After")); e == nil {
				problem.RetryAt = t
			}
			if response.Header.Get("X-RateLimit-Remaining") == "0" {
				if n, e := strconv.ParseInt(response.Header.Get("X-RateLimit-Reset"), 10, 64); e == nil && time.Unix(n, 0).After(problem.RetryAt) {
					problem.RetryAt = time.Unix(n, 0)
				}
			}
		}
		return nil, response.Header, problem
	}
	return body, response.Header, nil
}
func (c *Client) appRequest(ctx context.Context, method, path string, data any) ([]byte, http.Header, error) {
	a, e := c.store.App()
	if e != nil {
		return nil, nil, e
	}
	jwt, e := c.jwt(a)
	if e != nil {
		return nil, nil, e
	}
	return c.do(ctx, method, "https://api.github.com", path, jwt, data, nil)
}
func (c *Client) token(ctx context.Context, r Repository, permissions map[string]string) (string, error) {
	key := fmt.Sprintf("%d/%d/%s", r.InstallationID, r.ID, jsonText(permissions))
	// Serialize token refresh, not ordinary requests; credentials stay in memory.
	c.mu.Lock()
	defer c.mu.Unlock()
	if until := c.blocked[r.InstallationID]; until.After(c.now()) {
		return "", &APIError{Status: 429, RetryAt: until}
	}
	if t, ok := c.tokens[key]; ok && t.expiry.After(c.now().Add(time.Minute)) {
		return t.value, nil
	}
	b, _, e := c.appRequest(ctx, "POST", fmt.Sprintf("/app/installations/%d/access_tokens", r.InstallationID), map[string]any{"repository_ids": []int64{r.ID}, "permissions": permissions})
	if e != nil {
		if x, ok := e.(*APIError); ok && !x.RetryAt.IsZero() {
			c.blocked[r.InstallationID] = x.RetryAt
		}
		return "", e
	}
	v := obj(b)
	token := str(v["token"])
	expires, e := time.Parse(time.RFC3339, str(v["expires_at"]))
	if token == "" || e != nil || !expires.After(c.now()) {
		return "", fmt.Errorf("GitHub returned an invalid installation token")
	}
	if len(c.tokens) > 2048 {
		c.tokens = map[string]cachedToken{}
	}
	c.tokens[key] = cachedToken{token, expires}
	return token, nil
}
func (c *Client) request(ctx context.Context, r Repository, method, path, permission, level string, data any) ([]byte, http.Header, error) {
	permissions := map[string]string{"metadata": "read"}
	if permission != "" {
		permissions[permission] = level
	}
	token, e := c.token(ctx, r, permissions)
	if e != nil {
		return nil, nil, e
	}
	cacheKey := fmt.Sprintf("%d:%d:%s:%s", r.InstallationID, r.ID, permission, path)
	headers := http.Header{}
	if method == "GET" {
		c.mu.Lock()
		if v, ok := c.cache[cacheKey]; ok {
			headers.Set("If-None-Match", v.etag)
		}
		c.mu.Unlock()
	}
	b, h, e := c.do(ctx, method, "https://api.github.com", path, token, data, headers)
	if x, ok := e.(*APIError); ok {
		c.mu.Lock()
		if !x.RetryAt.IsZero() {
			c.blocked[r.InstallationID] = x.RetryAt
		}
		if x.Status == 401 {
			for k := range c.tokens {
				if strings.HasPrefix(k, fmt.Sprintf("%d/", r.InstallationID)) {
					delete(c.tokens, k)
				}
			}
		}
		c.mu.Unlock()
	}
	if e != nil {
		return nil, h, e
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if method == "GET" {
		if b == nil {
			if v, ok := c.cache[cacheKey]; ok {
				return append([]byte{}, v.body...), v.header.Clone(), nil
			}
			return nil, h, fmt.Errorf("GitHub returned 304 without a cached representation")
		}
		if etag := h.Get("ETag"); etag != "" && len(b) < 1<<20 {
			if c.cacheBytes+len(b) > 16<<20 {
				c.cache = map[string]cacheEntry{}
				c.cacheBytes = 0
			}
			c.cacheBytes -= len(c.cache[cacheKey].body)
			c.cache[cacheKey] = cacheEntry{append([]byte{}, b...), h.Clone(), etag}
			c.cacheBytes += len(b)
		}
	} else {
		c.cache = map[string]cacheEntry{}
		c.cacheBytes = 0
	}
	return b, h, nil
}
func (c *Client) invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tokens = map[string]cachedToken{}
	c.cache = map[string]cacheEntry{}
	c.cacheBytes = 0
}
func nextPage(h http.Header) bool {
	for _, part := range strings.Split(h.Get("Link"), ",") {
		if strings.Contains(part, `rel="next"`) {
			return true
		}
	}
	return false
}
func repoPath(r Repository) string {
	parts := strings.Split(r.FullName, "/")
	if len(parts) != 2 {
		return ""
	}
	return "/repos/" + url.PathEscape(parts[0]) + "/" + url.PathEscape(parts[1])
}

func (c *Client) invalidateData() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cache = map[string]cacheEntry{}
	c.cacheBytes = 0
}
