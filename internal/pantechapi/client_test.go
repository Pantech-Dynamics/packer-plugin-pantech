package pantechapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const testToken = "PAN_testsecret_0123456789"

type recorder struct {
	mu     sync.Mutex
	sleeps []time.Duration
	logs   []string
}

func (r *recorder) sleep(ctx context.Context, d time.Duration) error {
	r.mu.Lock()
	r.sleeps = append(r.sleeps, d)
	r.mu.Unlock()
	return ctx.Err()
}

func (r *recorder) logf(format string, args ...any) {
	r.mu.Lock()
	r.logs = append(r.logs, fmt.Sprintf(format, args...))
	r.mu.Unlock()
}

func newTestClient(t *testing.T, url string, rec *recorder) *Client {
	t.Helper()
	c, err := New(Options{
		BaseURL: url, APIKey: testToken, MaxRetries: 3,
		MinBackoff: time.Millisecond, MaxBackoff: 4 * time.Millisecond, PollInterval: time.Millisecond,
		Sleep: rec.sleep, Logf: rec.logf,
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestValidateBaseURL(t *testing.T) {
	ok := []string{
		"https://api.pantechdynamics.com/public/v1",
		"https://api.pantechdynamics.com/public/v1/",
		"http://localhost:8080/public/v1",
		"http://127.0.0.1:9000/public/v1",
		"http://[::1]:9000/public/v1",
	}
	for _, u := range ok {
		if _, err := ValidateBaseURL(u); err != nil {
			t.Errorf("%s: unexpected error %v", u, err)
		}
	}
	bad := []string{
		"", "api.pantechdynamics.com", "http://api.pantechdynamics.com/public/v1",
		"http://10.0.0.5/public/v1", "ftp://api.pantechdynamics.com", "https://user:pass@api.pantechdynamics.com",
		"https://api.pantechdynamics.com/public/v1?x=1", "https://api.pantechdynamics.com/#frag",
		"http://localhost.evil.example/public/v1", "javascript:alert(1)",
	}
	for _, u := range bad {
		if _, err := ValidateBaseURL(u); err == nil {
			t.Errorf("%q: expected an error", u)
		}
	}
	if u, _ := ValidateBaseURL("https://api.pantechdynamics.com/public/v1/"); u.String() != "https://api.pantechdynamics.com/public/v1" {
		t.Errorf("trailing slash not trimmed: %s", u)
	}
}

func TestValidateAPIKey(t *testing.T) {
	if ValidateAPIKey(testToken) != nil {
		t.Fatal("valid key refused")
	}
	for _, k := range []string{"", "PAN_a b", "PAN_a\r\nX-Evil: 1", "PAN_\x00", strings.Repeat("a", 2000), "PAN_é"} {
		if ValidateAPIKey(k) == nil {
			t.Errorf("%q: expected an error", k)
		}
	}
}

func TestRetryAfterHonouredAndIdempotencyKeyReused(t *testing.T) {
	var mu sync.Mutex
	var keys []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		n := len(keys)
		mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			t.Errorf("bad authorization header")
		}
		if n == 1 {
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"code":"RATE_LIMITED","status":429,"title":"Too Many Requests","detail":"slow down","request_id":"r1"}`))
			return
		}
		if n == 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"operation_id":"op_1","resource_id":"sg_1","status":"submitted"}`))
	}))
	defer srv.Close()
	rec := &recorder{}
	c := newTestClient(t, srv.URL+"/public/v1", rec)

	acc, err := c.CreateSecurityGroup(context.Background(), "", "g", nil)
	if err != nil {
		t.Fatal(err)
	}
	if acc.ResourceID != "sg_1" {
		t.Fatalf("resource id = %q", acc.ResourceID)
	}
	if len(keys) != 3 || keys[0] == "" || keys[0] != keys[1] || keys[1] != keys[2] {
		t.Fatalf("idempotency keys not reused across retries: %q", keys)
	}
	if len(rec.sleeps) != 2 || rec.sleeps[0] != 3*time.Second {
		t.Fatalf("sleeps = %v, want first 3s from Retry-After", rec.sleeps)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	cases := map[string]time.Duration{
		"":                              0,
		"5":                             5 * time.Second,
		"-3":                            0,
		"junk":                          0,
		"999999":                        maxRetryAfter,
		"Sun, 27 Dec 2026 10:00:10 GMT": 10 * time.Second,
		"Sun, 27 Dec 2026 09:00:00 GMT": 0,
	}
	for in, want := range cases {
		if got := parseRetryAfter(in, now); got != want {
			t.Errorf("parseRetryAfter(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestRetriesExhausted(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, &recorder{})
	_, err := c.GetInstance(context.Background(), "inst_1")
	if StatusOf(err) != http.StatusBadGateway {
		t.Fatalf("err = %v", err)
	}
	if n != 4 {
		t.Fatalf("attempts = %d, want 4 (1 + 3 retries)", n)
	}
}

func TestNoRetryOnClientErrors(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"type":"about:blank","title":"Unprocessable","status":422,"code":"VALIDATION_FAILED","detail":"Fix the fields.","request_id":"req_9","errors":[{"field":"name","code":"REQUIRED","message":"name is required"}]}`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, &recorder{})
	_, err := c.CreateImage(context.Background(), "k", "", ImageSource{InstanceID: "inst_1"})
	if n != 1 {
		t.Fatalf("attempts = %d, want 1", n)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "VALIDATION_FAILED" || len(apiErr.Errors) != 1 {
		t.Fatalf("err = %#v", err)
	}
	msg := err.Error()
	for _, want := range []string{"422", "VALIDATION_FAILED", "Fix the fields.", "name: name is required", "req_9"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q lacks %q", msg, want)
		}
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	hits := 0
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.Header.Get("Authorization") != "" {
			t.Error("the API key was sent to the redirect target")
		}
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusFound)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, &recorder{})
	_, err := c.GetImage(context.Background(), "cimg_1")
	if err == nil || StatusOf(err) != http.StatusFound {
		t.Fatalf("err = %v, want a 302 API error", err)
	}
	if hits != 0 {
		t.Fatalf("redirect target was called %d times", hits)
	}
}

func TestTokenNeverLoggedOrInErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":"UNAUTHENTICATED","detail":"bad key","status":401}`))
		}
	}))
	rec := &recorder{}
	c := newTestClient(t, srv.URL, rec)
	var errs []error
	errs = append(errs, c.do(context.Background(), request{method: "GET", path: "/ok"}, &struct{}{}))
	errs = append(errs, c.do(context.Background(), request{method: "POST", path: "/fail", body: map[string]string{"user_data": "#!/bin/sh\necho SECRETDATA"}}, nil))
	srv.Close()
	errs = append(errs, c.do(context.Background(), request{method: "GET", path: "/down"}, nil))

	for _, l := range rec.logs {
		if strings.Contains(l, testToken) || strings.Contains(l, "SECRETDATA") || strings.Contains(l, "Bearer") {
			t.Errorf("log line leaks a secret: %q", l)
		}
	}
	for _, err := range errs {
		if err != nil && (strings.Contains(err.Error(), testToken) || strings.Contains(err.Error(), "SECRETDATA")) {
			t.Errorf("error leaks a secret: %v", err)
		}
	}
	if errs[2] == nil || !strings.Contains(errs[2].Error(), "could not reach the API") {
		t.Errorf("transport error = %v", errs[2])
	}
	if len(rec.logs) == 0 {
		t.Error("expected request log lines")
	}
}

func TestProblemTextIsSanitised(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte("{\"code\":\"X\\u001b[31m\",\"detail\":\"line1\\n[INFO] forged \\u001b]0;title\\u0007" + strings.Repeat("a", 3000) + "\"}"))
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, &recorder{})
	_, err := c.GetImage(context.Background(), "cimg_1")
	msg := err.Error()
	if strings.ContainsAny(msg, "\n\x1b\x07") {
		t.Fatalf("control characters survived: %q", msg)
	}
	if len(msg) > 1300 {
		t.Fatalf("detail not truncated: %d bytes", len(msg))
	}
}

func TestResponseTooLarge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"`))
		_, _ = w.Write([]byte(strings.Repeat("a", maxResponseBytes+10)))
		_, _ = w.Write([]byte(`"}`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, &recorder{})
	if _, err := c.GetImage(context.Background(), "cimg_1"); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("err = %v", err)
	}
}

func TestCancelledContextStopsRetries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	c, err := New(Options{BaseURL: srv.URL, APIKey: testToken, MinBackoff: time.Hour, MaxBackoff: time.Hour, Logf: func(string, ...any) {}})
	if err != nil {
		t.Fatal(err)
	}
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	start := time.Now()
	_, err = c.GetInstance(ctx, "inst_1")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("cancel did not interrupt the backoff")
	}
}

func TestWaitOperationFailure(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if n < 3 {
			_, _ = w.Write([]byte(`{"id":"op_1","kind":"image.create","status":"submitted"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"op_1","kind":"image.create","status":"failed","failure":{"code":"IMAGE_SOURCE_NOT_STOPPED","reason":"Stop it first."}}`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, &recorder{})
	err := c.WaitOperation(context.Background(), "op_1")
	var oe *OperationError
	if !errors.As(err, &oe) || oe.Code != "IMAGE_SOURCE_NOT_STOPPED" {
		t.Fatalf("err = %v", err)
	}
	if err := c.WaitOperation(context.Background(), ""); err != nil {
		t.Fatalf("empty operation id: %v", err)
	}
}

func TestNewRequiresHTTPSAndKey(t *testing.T) {
	if _, err := New(Options{BaseURL: "http://api.pantechdynamics.com", APIKey: testToken}); err == nil {
		t.Error("http to a remote host accepted")
	}
	if _, err := New(Options{APIKey: ""}); err == nil {
		t.Error("empty key accepted")
	}
	c, err := New(Options{APIKey: testToken})
	if err != nil || c.base.String() != DefaultBaseURL {
		t.Errorf("default base = %v, %v", c, err)
	}
}

func TestIdempotencyKeysAreUnique(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		k := NewIdempotencyKey()
		if seen[k] || len(k) > 255 {
			t.Fatalf("bad key %q", k)
		}
		seen[k] = true
	}
}
