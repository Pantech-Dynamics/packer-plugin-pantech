// Package pantechapi is a small client for the Pantech public API, written for
// the Packer plugin. It uses only the standard library.
//
// Security properties:
//   - the API key is sent only in the Authorization header and never logged;
//   - redirects are never followed, so the key cannot be sent to another host;
//   - TLS 1.2 or later is required and certificates are always verified;
//   - every write carries an Idempotency-Key, reused on retries, so a retried
//     request never creates a second resource;
//   - responses are size limited and only RFC 9457 problem fields are surfaced.
package pantechapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	mrand "math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is the production public API.
const DefaultBaseURL = "https://api.pantechdynamics.com/public/v1"

const (
	maxResponseBytes  = 8 << 20
	maxErrorBodyBytes = 64 << 10
	defaultMaxRetries = 6
	defaultMinBackoff = 1 * time.Second
	defaultMaxBackoff = 30 * time.Second
	// maxRetryAfter caps how long one Retry-After header can make us wait.
	maxRetryAfter = 5 * time.Minute
	maxKeyLength  = 1024
)

// Options configures a Client.
type Options struct {
	// BaseURL is the API base, for example https://api.pantechdynamics.com/public/v1.
	BaseURL string
	// APIKey is the bearer token (PAN_...).
	APIKey string
	// UserAgent is sent with every request.
	UserAgent string
	// HTTPClient overrides the HTTP client (tests). Its CheckRedirect is
	// always replaced so redirects are never followed.
	HTTPClient *http.Client
	// MaxRetries is the number of retries after the first attempt (default 6).
	MaxRetries int
	// MinBackoff and MaxBackoff bound the exponential backoff.
	MinBackoff, MaxBackoff time.Duration
	// Sleep waits between retries; tests replace it. It must return early
	// with ctx.Err() when ctx is done.
	Sleep func(ctx context.Context, d time.Duration) error
	// PollInterval is how often waiters poll (default 3s).
	PollInterval time.Duration
	// Logf receives one line per request (method, path, status, request id).
	// It never receives headers or bodies. Defaults to log.Printf.
	Logf func(format string, args ...any)
}

// Client calls the Pantech public API.
type Client struct {
	base       *url.URL
	apiKey     string
	userAgent  string
	http       *http.Client
	maxRetries int
	minBackoff time.Duration
	maxBackoff time.Duration
	sleep      func(ctx context.Context, d time.Duration) error
	logf       func(format string, args ...any)
	poll       time.Duration
}

// ValidateBaseURL checks that raw is an absolute https URL (http is allowed
// only for localhost, for local testing) without credentials, query or
// fragment. It returns the cleaned URL.
func ValidateBaseURL(raw string) (*url.URL, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, errors.New("api_url must not be empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("api_url is not a valid URL")
	}
	if u.Host == "" || u.Opaque != "" {
		return nil, errors.New("api_url must be an absolute URL such as https://api.pantechdynamics.com/public/v1")
	}
	if u.User != nil {
		return nil, errors.New("api_url must not contain credentials")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("api_url must not contain a query or fragment")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
	case "http":
		if !isLoopbackHost(u.Hostname()) {
			return nil, errors.New("api_url must use https (http is allowed only for localhost)")
		}
	default:
		return nil, errors.New("api_url must use https")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Path = strings.TrimRight(u.Path, "/")
	return u, nil
}

func isLoopbackHost(h string) bool {
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// ValidateAPIKey checks that key is usable as a bearer token without
// allowing header injection.
func ValidateAPIKey(key string) error {
	if key == "" {
		return errors.New("api_key is required (or set PANTECH_API_KEY)")
	}
	if len(key) > maxKeyLength {
		return errors.New("api_key is too long")
	}
	for _, r := range key {
		if r <= ' ' || r == 0x7f || r > '~' {
			return errors.New("api_key contains characters that are not allowed")
		}
	}
	return nil
}

// New returns a Client.
func New(o Options) (*Client, error) {
	if o.BaseURL == "" {
		o.BaseURL = DefaultBaseURL
	}
	base, err := ValidateBaseURL(o.BaseURL)
	if err != nil {
		return nil, err
	}
	if err := ValidateAPIKey(o.APIKey); err != nil {
		return nil, err
	}
	hc := o.HTTPClient
	if hc == nil {
		tr := http.DefaultTransport.(*http.Transport).Clone() //nolint:forcetypeassert // the standard library's default transport
		tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		tr.ResponseHeaderTimeout = 60 * time.Second
		hc = &http.Client{Transport: tr, Timeout: 2 * time.Minute}
	} else {
		cp := *hc
		hc = &cp
	}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	c := &Client{
		base:       base,
		apiKey:     o.APIKey,
		userAgent:  o.UserAgent,
		http:       hc,
		maxRetries: o.MaxRetries,
		minBackoff: o.MinBackoff,
		maxBackoff: o.MaxBackoff,
		sleep:      o.Sleep,
		logf:       o.Logf,
		poll:       o.PollInterval,
	}
	if c.poll <= 0 {
		c.poll = 3 * time.Second
	}
	if c.maxRetries <= 0 {
		c.maxRetries = defaultMaxRetries
	}
	if c.minBackoff <= 0 {
		c.minBackoff = defaultMinBackoff
	}
	if c.maxBackoff <= 0 {
		c.maxBackoff = defaultMaxBackoff
	}
	if c.sleep == nil {
		c.sleep = sleepContext
	}
	if c.logf == nil {
		c.logf = log.Printf
	}
	if c.userAgent == "" {
		c.userAgent = "packer-plugin-pantech"
	}
	return c, nil
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// NewIdempotencyKey returns a random key for one logical write.
func NewIdempotencyKey() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("crypto/rand failed: " + err.Error())
	}
	return "packer-" + hex.EncodeToString(b[:])
}

// request describes one API call.
type request struct {
	method         string
	path           string
	query          url.Values
	body           any
	idempotencyKey string
}

// do performs the call with retries and decodes a 2xx JSON body into out
// (when out is non-nil). Writes must carry an idempotency key.
func (c *Client) do(ctx context.Context, r request, out any) error {
	var payload []byte
	if r.body != nil {
		b, err := json.Marshal(r.body)
		if err != nil {
			return fmt.Errorf("encoding request: %w", err)
		}
		payload = b
	}
	write := r.method != http.MethodGet && r.method != http.MethodHead
	if write && r.idempotencyKey == "" {
		r.idempotencyKey = NewIdempotencyKey()
	}

	u := *c.base
	u.Path = c.base.Path + r.path
	u.RawQuery = r.query.Encode()

	var lastErr error
	for attempt := 0; ; attempt++ {
		var body io.Reader
		if payload != nil {
			body = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, r.method, u.String(), body)
		if err != nil {
			return fmt.Errorf("building request: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", c.userAgent)
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if write {
			req.Header.Set("Idempotency-Key", r.idempotencyKey)
		}

		resp, err := c.http.Do(req)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			// Transport errors never include the Authorization header, but
			// the URL is reduced to its path so nothing else leaks either.
			lastErr = fmt.Errorf("%s %s: request failed: %s", r.method, r.path, safeTransportError(err))
			c.logf("[DEBUG] pantech api: %s %s: transport error (attempt %d)", r.method, r.path, attempt+1)
			if attempt >= c.maxRetries {
				return lastErr
			}
			if err := c.sleep(ctx, c.backoff(attempt)); err != nil {
				return err
			}
			continue
		}

		reqID := resp.Header.Get("X-Request-Id")
		c.logf("[DEBUG] pantech api: %s %s -> %d (request id %s, attempt %d)", r.method, r.path, resp.StatusCode, safeHeader(reqID), attempt+1)

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			err := decodeBody(resp, out)
			return err
		}

		apiErr := readProblem(resp)
		_ = resp.Body.Close()
		if !retryable(resp.StatusCode) || attempt >= c.maxRetries {
			return apiErr
		}
		wait := c.backoff(attempt)
		if apiErr.RetryAfter > 0 {
			wait = apiErr.RetryAfter
		}
		if err := c.sleep(ctx, wait); err != nil {
			return err
		}
	}
}

func retryable(status int) bool {
	return status == http.StatusTooManyRequests || status >= 500
}

func (c *Client) backoff(attempt int) time.Duration {
	d := float64(c.minBackoff) * math.Pow(2, float64(attempt))
	if d > float64(c.maxBackoff) {
		d = float64(c.maxBackoff)
	}
	// Full jitter between half and all of d.
	half := d / 2
	return time.Duration(half + mrand.Float64()*half) //nolint:gosec // jitter, not a secret
}

func decodeBody(resp *http.Response, out any) error {
	defer func() { _ = resp.Body.Close() }()
	if out == nil || resp.StatusCode == http.StatusNoContent {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBytes))
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("reading response: %w", err)
	}
	if len(data) > maxResponseBytes {
		return errors.New("response from the API is too large")
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("unexpected response from the API (HTTP %d)", resp.StatusCode)
	}
	return nil
}

// parseRetryAfter reads a Retry-After header (seconds or an HTTP date).
func parseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	var d time.Duration
	if secs, err := strconv.Atoi(v); err == nil {
		if secs < 0 {
			return 0
		}
		d = time.Duration(secs) * time.Second
	} else if t, err := http.ParseTime(v); err == nil {
		d = t.Sub(now)
	} else {
		return 0
	}
	if d < 0 {
		return 0
	}
	if d > maxRetryAfter {
		d = maxRetryAfter
	}
	return d
}

func safeTransportError(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timed out"
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timed out"
	}
	var ce *tls.CertificateVerificationError
	if errors.As(err, &ce) {
		return "the server's TLS certificate could not be verified"
	}
	return "could not reach the API"
}

// safeHeader keeps a header value printable and short before logging it.
func safeHeader(v string) string {
	if len(v) > 128 {
		v = v[:128]
	}
	return strings.Map(func(r rune) rune {
		if r < ' ' || r > '~' {
			return -1
		}
		return r
	}, v)
}
