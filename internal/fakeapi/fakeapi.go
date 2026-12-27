// Package fakeapi is an in-memory fake of the parts of the Pantech public API
// the plugin uses, for tests. It checks authentication, idempotency keys and
// request schemas (unknown fields are refused, like the real API), records
// every call, and can be told to fail any call or operation.
package fakeapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
)

// Call is one recorded request.
type Call struct {
	Method         string
	Path           string
	IdempotencyKey string
	Authorization  string
	Body           string
}

// Failure makes matching requests fail.
type Failure struct {
	Status     int
	Code       string
	RetryAfter string
	// Times is how many requests fail; 0 means every request.
	Times int
}

// Server is the fake API.
type Server struct {
	*httptest.Server
	Token string

	mu sync.Mutex
	// Calls records every request in order.
	Calls []Call
	// Fail maps "METHOD /path-pattern" (ids replaced by {id}) to a failure.
	Fail map[string]*Failure
	// FailOperation maps an operation kind (e.g. "image.create") to a
	// failure code; that operation ends failed.
	FailOperation map[string]string
	// OrderFinal is the order's final status (default provisioned).
	OrderFinal string
	// InstanceFinal is the server's state once created (default running).
	InstanceFinal string
	// ImageFinal is the image's final status (default available).
	ImageFinal string
	// PowerLocked is how many stop requests get 409 INSTANCE_POWER_LOCKED.
	PowerLocked int
	// PublicIPv4 is the address given to standard servers.
	PublicIPv4 string
	// AllowedSSHKey is the public key of the pre-registered key
	// "key_existing" (for builds that use ssh_key_id).
	AllowedSSHKey string
	// OnRequest runs before each request is handled (outside the lock).
	OnRequest func(method, pattern string)

	seq        int
	idem       map[string]idemEntry
	sshKeys    map[string]map[string]any
	groups     map[string]map[string]any
	rules      map[string]map[string]any
	instances  map[string]map[string]any
	orders     map[string]map[string]any
	publicIPs  map[string]map[string]any
	images     map[string]map[string]any
	operations map[string]*operation
	subnets    map[string]map[string]any
}

type idemEntry struct {
	status int
	body   []byte
}

type operation struct {
	id, kind, resourceType, resourceID string
	polls                              int
	onSuccess                          func()
	failCode                           string
}

// New starts a fake API. Close it with Close.
func New(token string) *Server {
	s := &Server{
		Token:         token,
		Fail:          map[string]*Failure{},
		FailOperation: map[string]string{},
		PublicIPv4:    "203.0.113.10",
		idem:          map[string]idemEntry{},
		sshKeys:       map[string]map[string]any{},
		groups:        map[string]map[string]any{},
		rules:         map[string]map[string]any{},
		instances:     map[string]map[string]any{},
		orders:        map[string]map[string]any{},
		publicIPs:     map[string]map[string]any{},
		images:        map[string]map[string]any{},
		operations:    map[string]*operation{},
		subnets: map[string]map[string]any{
			"subnet_1": {"id": "subnet_1", "network_id": "net_1", "name": "build", "cidr": "10.0.1.0/24",
				"region": "af-abj", "zone": "af-abj-1", "desired_state": "present", "observed_state": "active"},
		},
	}
	s.Server = httptest.NewServer(http.HandlerFunc(s.handle))
	return s
}

// BaseURL is the fake's API base.
func (s *Server) BaseURL() string { return s.URL + "/public/v1" }

// AddImage adds an image to the catalogue or the organization.
func (s *Server) AddImage(img map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.images[img["id"].(string)] = img
}

// AddSSHKey registers a key as if it had been added earlier.
func (s *Server) AddSSHKey(id, name, publicKey string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sshKeys[id] = map[string]any{"id": id, "name": name, "fingerprint": "SHA256:test", "public_key": publicKey}
}

// AllCalls returns every recorded call.
func (s *Server) AllCalls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Call(nil), s.Calls...)
}

// CallsTo returns the recorded calls whose "METHOD pattern" matches.
func (s *Server) CallsTo(key string) []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Call
	for _, c := range s.Calls {
		if c.Method+" "+pattern(c.Path) == key {
			out = append(out, c)
		}
	}
	return out
}

// Leftovers lists temporary resources that still exist.
func (s *Server) Leftovers() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for id := range s.sshKeys {
		out = append(out, "ssh key "+id)
	}
	for id, g := range s.groups {
		if g["desired_state"] != "deleted" {
			out = append(out, "security group "+id)
		}
	}
	for id, r := range s.rules {
		if r["desired_state"] != "deleted" {
			out = append(out, "firewall rule "+id)
		}
	}
	for id, i := range s.instances {
		if i["desired_state"] != "deleted" {
			out = append(out, "instance "+id)
		}
	}
	for id, p := range s.publicIPs {
		if p["desired_state"] != "deleted" {
			out = append(out, "public ip "+id)
		}
	}
	return out
}

// Images returns the organization's custom images that are not deleted.
func (s *Server) Images() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []map[string]any
	for _, img := range s.images {
		if img["visibility"] == "private" && img["status"] != "deleted" {
			out = append(out, img)
		}
	}
	return out
}

// Instance returns a copy of an instance's record.
func (s *Server) Instance(id string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := map[string]any{}
	for k, v := range s.instances[id] {
		cp[k] = v
	}
	return cp
}

func (s *Server) nextID(prefix string) string {
	s.seq++
	return fmt.Sprintf("%s_%04d", prefix, s.seq)
}

// pattern replaces id segments with {id}.
func pattern(path string) string {
	parts := strings.Split(strings.TrimPrefix(path, "/public/v1"), "/")
	for i, p := range parts {
		if strings.Contains(p, "_") {
			parts[i] = "{id}"
		}
	}
	return strings.Join(parts, "/")
}

func problem(w http.ResponseWriter, status int, code, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("X-Request-Id", "req_test")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type": "about:blank", "title": http.StatusText(status), "status": status,
		"code": code, "detail": detail, "request_id": "req_test",
	})
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	pat := pattern(r.URL.Path)
	key := r.Method + " " + pat

	if s.OnRequest != nil {
		s.OnRequest(r.Method, pat)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls = append(s.Calls, Call{
		Method: r.Method, Path: r.URL.Path, IdempotencyKey: r.Header.Get("Idempotency-Key"),
		Authorization: r.Header.Get("Authorization"), Body: string(body),
	})

	if r.Header.Get("Authorization") != "Bearer "+s.Token {
		problem(w, http.StatusUnauthorized, "UNAUTHENTICATED", "The API key is missing or not valid.")
		return
	}
	write := r.Method != http.MethodGet
	ik := r.Header.Get("Idempotency-Key")
	if write && ik == "" {
		problem(w, http.StatusBadRequest, "IDEMPOTENCY_KEY_REQUIRED", "Send an Idempotency-Key.")
		return
	}
	if f, ok := s.Fail[key]; ok && (f.Times >= 0) {
		if f.RetryAfter != "" {
			w.Header().Set("Retry-After", f.RetryAfter)
		}
		problem(w, f.Status, f.Code, "injected failure")
		if f.Times > 0 {
			f.Times--
			if f.Times == 0 {
				f.Times = -1
			}
		}
		return
	}
	if write {
		if e, ok := s.idem[key+" "+ik]; ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(e.status)
			_, _ = w.Write(e.body)
			return
		}
	}

	rec := httptest.NewRecorder()
	s.route(rec, r, pat, body)
	if write && rec.Code < 300 {
		s.idem[key+" "+ik] = idemEntry{status: rec.Code, body: rec.Body.Bytes()}
	}
	for k, v := range rec.Header() {
		w.Header()[k] = v
	}
	w.WriteHeader(rec.Code)
	_, _ = w.Write(rec.Body.Bytes())
}

func decodeStrict(body []byte, v any) error {
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func (s *Server) newOp(kind, rtype, rid string, onSuccess func()) map[string]any {
	op := &operation{id: s.nextID("op"), kind: kind, resourceType: rtype, resourceID: rid, onSuccess: onSuccess}
	if code, ok := s.FailOperation[kind]; ok {
		op.failCode = code
	}
	s.operations[op.id] = op
	return map[string]any{"operation_id": op.id, "resource_id": rid, "status": "submitted"}
}

// idOf returns the id in a path such as /public/v1/instances/{id}/stop.
func idOf(path string) string {
	parts := strings.Split(strings.TrimPrefix(path, "/public/v1/"), "/")
	if len(parts) > 1 {
		return parts[1]
	}
	return ""
}
