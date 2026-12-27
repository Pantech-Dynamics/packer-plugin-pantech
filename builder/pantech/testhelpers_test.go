package pantech

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
	"golang.org/x/crypto/ssh"

	"github.com/Pantech-Dynamics/packer-plugin-pantech/internal/fakeapi"
	"github.com/Pantech-Dynamics/packer-plugin-pantech/internal/pantechapi"
)

const testToken = "PAN_buildertest_abcdef0123456789"

// syncBuffer is a goroutine-safe buffer for UI output.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// harness runs builds against the fake API.
type harness struct {
	t      *testing.T
	api    *fakeapi.Server
	ssh    *sshServer
	out    *syncBuffer
	mu     sync.Mutex
	sleeps []time.Duration
	logs   []string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, api: fakeapi.New(testToken), out: &syncBuffer{}}
	t.Cleanup(h.api.Close)
	h.ssh = newSSHServer(t, h.api)
	h.api.PublicIPv4 = "127.0.0.1"
	return h
}

// config returns a minimal valid builder configuration.
func (h *harness) config(extra map[string]any) map[string]any {
	c := map[string]any{
		"api_key":                               testToken,
		"api_url":                               h.api.BaseURL(),
		"plan_slug":                             "starter",
		"image_slug":                            "ubuntu-24-04",
		"ssh_username":                          "ubuntu",
		"ssh_port":                              h.ssh.port,
		"ssh_timeout":                           "20s",
		"ssh_handshake_attempts":                2,
		"temporary_security_group_source_cidrs": []string{"198.51.100.0/24"},
		"packer_build_name":                     "test",
		"packer_builder_type":                   "pantech",
	}
	for k, v := range extra {
		if v == nil {
			delete(c, k)
			continue
		}
		c[k] = v
	}
	return c
}

func (h *harness) builder(cfg map[string]any) *Builder {
	h.t.Helper()
	b := &Builder{}
	if _, _, err := b.Prepare(cfg); err != nil {
		h.t.Fatalf("Prepare: %v", err)
	}
	b.clientOptions = []func(*pantechapi.Options){func(o *pantechapi.Options) {
		o.MinBackoff = time.Millisecond
		o.MaxBackoff = 2 * time.Millisecond
		o.PollInterval = time.Millisecond
		o.Sleep = func(ctx context.Context, d time.Duration) error {
			h.mu.Lock()
			h.sleeps = append(h.sleeps, d)
			h.mu.Unlock()
			return ctx.Err()
		}
		o.Logf = func(format string, args ...any) {
			h.mu.Lock()
			h.logs = append(h.logs, fmt.Sprintf(format, args...))
			h.mu.Unlock()
		}
	}}
	return b
}

func (h *harness) run(ctx context.Context, b *Builder) (packersdk.Artifact, error) {
	ui := &packersdk.BasicUi{Reader: strings.NewReader(""), Writer: h.out, ErrorWriter: h.out, PB: &packersdk.NoopProgressTracker{}}
	return b.Run(ctx, ui, &packersdk.MockHook{})
}

func (h *harness) assertClean() {
	h.t.Helper()
	if left := h.api.Leftovers(); len(left) > 0 {
		h.t.Errorf("temporary resources left behind: %v", left)
	}
}

func (h *harness) assertNoSecretsLeaked(secrets ...string) {
	h.t.Helper()
	h.mu.Lock()
	logs := strings.Join(h.logs, "\n")
	h.mu.Unlock()
	out := h.out.String()
	for _, s := range append(secrets, testToken) {
		if strings.Contains(logs, s) || strings.Contains(out, s) {
			h.t.Errorf("secret %q leaked into logs or UI output", s)
		}
	}
	for _, c := range h.api.AllCalls() {
		if c.Authorization != "Bearer "+testToken {
			h.t.Errorf("%s %s sent a wrong Authorization header", c.Method, c.Path)
		}
		if c.Method != "GET" && c.IdempotencyKey == "" {
			h.t.Errorf("%s %s has no Idempotency-Key", c.Method, c.Path)
		}
	}
}

// sshServer is a minimal SSH server that accepts only public keys that are
// registered in the fake API, so a build proves it registered the key it
// connects with.
type sshServer struct {
	port      int
	rejectAll bool
	mu        sync.Mutex
	accepted  int
	ln        net.Listener
}

func newSSHServer(t *testing.T, api *fakeapi.Server) *sshServer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	s := &sshServer{}
	cfg := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			s.mu.Lock()
			reject := s.rejectAll
			s.mu.Unlock()
			if reject {
				return nil, fmt.Errorf("rejected")
			}
			offered := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
			for _, c := range api.CallsTo("POST /ssh-keys") {
				if strings.Contains(c.Body, offered) {
					return &ssh.Permissions{}, nil
				}
			}
			if api.AllowedSSHKey != "" && strings.Contains(api.AllowedSSHKey, offered) {
				return &ssh.Permissions{}, nil
			}
			return nil, fmt.Errorf("unknown key")
		},
	}
	cfg.AddHostKey(signer)
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.ln = ln
	s.port = ln.Addr().(*net.TCPAddr).Port
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(conn, cfg)
		}
	}()
	return s
}

func (s *sshServer) serve(conn net.Conn, cfg *ssh.ServerConfig) {
	defer func() { _ = conn.Close() }()
	_, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.accepted++
	s.mu.Unlock()
	go ssh.DiscardRequests(reqs)
	for ch := range chans {
		_ = ch.Reject(ssh.Prohibited, "no sessions in tests")
	}
}

func (s *sshServer) connections() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accepted
}
