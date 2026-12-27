package pantech

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/packer-plugin-sdk/multistep"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
	registryimage "github.com/hashicorp/packer-plugin-sdk/packer/registry/image"
	"golang.org/x/crypto/ssh"

	"github.com/Pantech-Dynamics/packer-plugin-pantech/internal/fakeapi"
)

func TestBuilderImplementsInterface(t *testing.T) {
	var _ packersdk.Builder = &Builder{}
	var _ packersdk.Artifact = &Artifact{}
}

const testUserData = "#cloud-config\nwrite_files:\n  - path: /etc/secret\n    content: USERDATA-SECRET-42\n"

func TestBuildStandardHappyPath(t *testing.T) {
	h := newHarness(t)
	b := h.builder(h.config(map[string]any{
		"user_data":     testUserData,
		"instance_tags": map[string]string{"team": "platform"},
		"image_name":    "web-base",
	}))

	art, err := h.run(context.Background(), b)
	if err != nil {
		t.Fatalf("build failed: %v\n%s", err, h.out.String())
	}
	a := art.(*Artifact)
	if !strings.HasPrefix(a.Id(), "cimg_") || a.ImageName != "web-base" || a.Zone != "af-abj-1" {
		t.Fatalf("artifact = %+v", a)
	}
	if !strings.Contains(a.String(), "web-base") || a.BuilderId() != BuilderID || a.Files() != nil {
		t.Fatalf("artifact string/id/files = %q %q %v", a.String(), a.BuilderId(), a.Files())
	}
	if h.ssh.connections() == 0 {
		t.Fatal("the build never connected over SSH with the registered key")
	}

	// The image is kept; every temporary resource is gone.
	h.assertClean()
	imgs := h.api.Images()
	if len(imgs) != 1 || imgs[0]["status"] != "available" {
		t.Fatalf("images = %v", imgs)
	}

	// The temporary security group allows SSH from the configured range only.
	sg := h.api.CallsTo("POST /security-groups")
	if len(sg) != 1 || !strings.Contains(sg[0].Body, `"cidr":"198.51.100.0/24"`) || !strings.Contains(sg[0].Body, `"port_range":"`) ||
		strings.Contains(sg[0].Body, "0.0.0.0/0") {
		t.Fatalf("security group request = %v", sg)
	}

	// The create request carries the user data, the key, the group and tags.
	ci := h.api.CallsTo("POST /instances")
	if len(ci) != 1 {
		t.Fatalf("instance creates = %d", len(ci))
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(ci[0].Body), &body); err != nil {
		t.Fatal(err)
	}
	if body["user_data"] != testUserData || body["ssh_key_id"] == "" || !strings.HasPrefix(body["security_group_id"].(string), "sg_") {
		t.Fatalf("create body = %v", body)
	}
	tags := body["tags"].(map[string]any)
	if tags["managed-by"] != "packer" || tags["team"] != "platform" {
		t.Fatalf("tags = %v", tags)
	}

	// Order of calls: key, group, server, stop, image, then clean-up.
	order := []string{"POST /ssh-keys", "POST /security-groups", "POST /instances", "POST /instances/{id}/stop",
		"POST /images", "DELETE /instances/{id}", "DELETE /security-groups/{id}", "DELETE /ssh-keys/{id}"}
	assertOrder(t, h.api, order)

	// HCP Packer registry metadata.
	reg, ok := a.State(registryimage.ArtifactStateURI).(*registryimage.Image)
	if !ok || reg.ImageID != a.ImageID || reg.ProviderName != "pantech" || reg.ProviderRegion != "af-abj-1" || reg.SourceImageID != "img_ubuntu" {
		t.Fatalf("registry metadata = %#v", a.State(registryimage.ArtifactStateURI))
	}
	gd, ok := a.State("generated_data").(map[string]any)
	if !ok || gd["SourceImage"] != "ubuntu-24-04" || !strings.HasPrefix(gd["InstanceID"].(string), "inst_") {
		t.Fatalf("generated data = %#v", a.State("generated_data"))
	}

	h.assertNoSecretsLeaked("USERDATA-SECRET-42")

	// Destroy deletes the image.
	if err := a.Destroy(); err != nil {
		t.Fatal(err)
	}
	if len(h.api.Images()) != 0 {
		t.Fatal("Destroy did not delete the image")
	}
}

func assertOrder(t *testing.T, api *fakeapi.Server, want []string) {
	t.Helper()
	pos := map[string]int{}
	for i, c := range api.AllCalls() {
		k := c.Method + " " + patternOf(c.Path)
		if _, seen := pos[k]; !seen {
			pos[k] = i
		}
	}
	last := -1
	for _, k := range want {
		p, ok := pos[k]
		if !ok {
			t.Fatalf("no %s call", k)
		}
		if p < last {
			t.Fatalf("%s happened out of order", k)
		}
		last = p
	}
}

func patternOf(path string) string {
	parts := strings.Split(strings.TrimPrefix(path, "/public/v1"), "/")
	for i, p := range parts {
		if strings.Contains(p, "_") {
			parts[i] = "{id}"
		}
	}
	return strings.Join(parts, "/")
}

func TestBuildInSubnetWithTemporaryPublicIP(t *testing.T) {
	h := newHarness(t)
	b := h.builder(h.config(map[string]any{
		"subnet_id": "subnet_1",
		"ssh_host":  "127.0.0.1", // the fake's public IP is not routable
	}))
	art, err := h.run(context.Background(), b)
	if err != nil {
		t.Fatalf("build failed: %v\n%s", err, h.out.String())
	}
	if art == nil {
		t.Fatal("no artifact")
	}
	h.assertClean()
	if n := len(h.api.CallsTo("POST /security-groups")); n != 0 {
		t.Fatalf("security groups created in a subnet build: %d", n)
	}
	rules := h.api.CallsTo("POST /subnets/{id}/firewall-rules")
	if len(rules) != 1 || !strings.Contains(rules[0].Body, `"number":101`) || !strings.Contains(rules[0].Body, `"cidr":"198.51.100.0/24"`) {
		t.Fatalf("firewall rule requests = %v", rules)
	}
	ips := h.api.CallsTo("POST /public-ips")
	if len(ips) != 1 || !strings.Contains(ips[0].Body, `"network_id":"net_1"`) || !strings.Contains(ips[0].Body, `"static_nat"`) {
		t.Fatalf("public ip requests = %v", ips)
	}
	assertOrder(t, h.api, []string{"POST /subnets/{id}/firewall-rules", "POST /instances", "POST /public-ips", "POST /images",
		"DELETE /public-ips/{id}", "DELETE /instances/{id}", "DELETE /firewall-rules/{id}", "DELETE /ssh-keys/{id}"})
	h.assertNoSecretsLeaked()
}

func TestBuildInSubnetWithoutSourceRangesAddsNoRule(t *testing.T) {
	h := newHarness(t)
	b := h.builder(h.config(map[string]any{
		"subnet_id": "subnet_1", "ssh_host": "127.0.0.1",
		"temporary_security_group_source_cidrs": nil,
	}))
	if _, err := h.run(context.Background(), b); err != nil {
		t.Fatalf("build failed: %v", err)
	}
	if n := len(h.api.CallsTo("POST /subnets/{id}/firewall-rules")); n != 0 {
		t.Fatalf("a subnet was opened without explicit source ranges (%d rules)", n)
	}
	h.assertClean()
}

func TestBuildFailuresCleanUp(t *testing.T) {
	cases := []struct {
		name   string
		extra  map[string]any
		setup  func(api *fakeapi.Server)
		errHas string
	}{
		{"ssh key registration", nil, func(a *fakeapi.Server) {
			a.Fail["POST /ssh-keys"] = &fakeapi.Failure{Status: 403, Code: "FORBIDDEN"}
		}, "registering the temporary SSH key"},
		{"security group create", nil, func(a *fakeapi.Server) {
			a.Fail["POST /security-groups"] = &fakeapi.Failure{Status: 422, Code: "SECURITY_GROUPS_NOT_AVAILABLE"}
		}, "SECURITY_GROUPS_NOT_AVAILABLE"},
		{"security group operation", nil, func(a *fakeapi.Server) {
			a.FailOperation["security_group.create"] = "PROVIDER_ERROR"
		}, "PROVIDER_ERROR"},
		{"instance create refused", nil, func(a *fakeapi.Server) {
			a.Fail["POST /instances"] = &fakeapi.Failure{Status: 402, Code: "INSUFFICIENT_CREDIT"}
		}, "INSUFFICIENT_CREDIT"},
		{"order payment failed", nil, func(a *fakeapi.Server) { a.OrderFinal = "payment_failed" }, "payment failed"},
		{"order failed", nil, func(a *fakeapi.Server) { a.OrderFinal = "failed" }, "order failed"},
		{"instance failed", nil, func(a *fakeapi.Server) { a.InstanceFinal = "failed" }, "DEPLOY_FAILED"},
		{"ssh refused", map[string]any{"ssh_handshake_attempts": 1, "ssh_timeout": "3s"}, func(a *fakeapi.Server) {
			a.Fail["POST /ssh-keys"] = nil
			delete(a.Fail, "POST /ssh-keys")
		}, ""},
		{"stop refused", nil, func(a *fakeapi.Server) {
			a.Fail["POST /instances/{id}/stop"] = &fakeapi.Failure{Status: 422, Code: "INSTANCE_NOT_RUNNING"}
		}, "INSTANCE_NOT_RUNNING"},
		{"stop operation", nil, func(a *fakeapi.Server) { a.FailOperation["instance.stop"] = "STOP_FAILED" }, "STOP_FAILED"},
		{"image refused", nil, func(a *fakeapi.Server) {
			a.Fail["POST /images"] = &fakeapi.Failure{Status: 403, Code: "IMAGE_LIMIT_REACHED"}
		}, "IMAGE_LIMIT_REACHED"},
		{"image operation", nil, func(a *fakeapi.Server) { a.FailOperation["image.create"] = "IMAGE_CREATE_FAILED" }, "IMAGE_CREATE_FAILED"},
		{"image failed", nil, func(a *fakeapi.Server) { a.ImageFinal = "failed" }, "the image failed"},
		{"subnet rule", map[string]any{"subnet_id": "subnet_1", "ssh_host": "127.0.0.1"}, func(a *fakeapi.Server) {
			a.FailOperation["network_acl_rule.create"] = "ACL_FAILED"
		}, "ACL_FAILED"},
		{"public ip", map[string]any{"subnet_id": "subnet_1", "ssh_host": "127.0.0.1"}, func(a *fakeapi.Server) {
			a.Fail["POST /public-ips"] = &fakeapi.Failure{Status: 409, Code: "PUBLIC_IP_LIMIT_REACHED"}
		}, "PUBLIC_IP_LIMIT_REACHED"},
		{"public ip operation", map[string]any{"subnet_id": "subnet_1", "ssh_host": "127.0.0.1"}, func(a *fakeapi.Server) {
			a.FailOperation["public_ip.create"] = "NAT_FAILED"
		}, "NAT_FAILED"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			tc.setup(h.api)
			if tc.name == "ssh refused" {
				// The server only accepts this unrelated key.
				h.api.AllowedSSHKey = "ssh-ed25519 AAAAnotthekey"
				h.ssh.mu.Lock()
				h.ssh.rejectAll = true
				h.ssh.mu.Unlock()
			}
			b := h.builder(h.config(tc.extra))
			art, err := h.run(context.Background(), b)
			if err == nil {
				t.Fatalf("expected the build to fail; artifact %v", art)
			}
			if tc.errHas != "" && !strings.Contains(err.Error(), tc.errHas) {
				t.Fatalf("error %q lacks %q", err, tc.errHas)
			}
			h.assertClean()
			if imgs := h.api.Images(); len(imgs) != 0 {
				t.Fatalf("partial image kept: %v", imgs)
			}
			h.assertNoSecretsLeaked()
		})
	}
}

func TestBuildCancelledCleansUp(t *testing.T) {
	h := newHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.api.OnRequest = func(method, pattern string) {
		if method == "GET" && pattern == "/images/{id}" {
			cancel()
		}
	}
	b := h.builder(h.config(nil))
	_, err := h.run(ctx, b)
	if err == nil {
		t.Fatal("expected a cancelled build to fail")
	}
	h.api.OnRequest = nil
	h.assertClean()
	if imgs := h.api.Images(); len(imgs) != 0 {
		t.Fatalf("partial image kept after cancel: %v", imgs)
	}
}

func TestStopWaitsForPowerLock(t *testing.T) {
	h := newHarness(t)
	h.api.PowerLocked = 2
	b := h.builder(h.config(nil))
	if _, err := h.run(context.Background(), b); err != nil {
		t.Fatalf("build failed: %v", err)
	}
	if n := len(h.api.CallsTo("POST /instances/{id}/stop")); n != 3 {
		t.Fatalf("stop calls = %d, want 3", n)
	}
	sevens := 0
	for _, d := range h.sleeps {
		if d == 7*time.Second {
			sevens++
		}
	}
	if sevens != 2 {
		t.Fatalf("Retry-After of the power lock not honoured: sleeps %v", h.sleeps)
	}
	h.assertClean()
}

func TestRetryAfterOnCreateDoesNotDuplicate(t *testing.T) {
	h := newHarness(t)
	h.api.Fail["POST /instances"] = &fakeapi.Failure{Status: 429, Code: "RATE_LIMITED", RetryAfter: "4", Times: 1}
	b := h.builder(h.config(nil))
	if _, err := h.run(context.Background(), b); err != nil {
		t.Fatalf("build failed: %v", err)
	}
	calls := h.api.CallsTo("POST /instances")
	if len(calls) != 2 || calls[0].IdempotencyKey != calls[1].IdempotencyKey {
		t.Fatalf("create calls = %d (keys must match across the retry)", len(calls))
	}
	found := false
	for _, d := range h.sleeps {
		if d == 4*time.Second {
			found = true
		}
	}
	if !found {
		t.Fatalf("Retry-After not honoured: %v", h.sleeps)
	}
	h.assertClean()
}

func TestSkipCreateImage(t *testing.T) {
	h := newHarness(t)
	b := h.builder(h.config(map[string]any{"skip_create_image": true}))
	art, err := h.run(context.Background(), b)
	if err != nil || art != nil {
		t.Fatalf("artifact %v, err %v", art, err)
	}
	if n := len(h.api.CallsTo("POST /images")) + len(h.api.CallsTo("POST /instances/{id}/stop")); n != 0 {
		t.Fatalf("image or stop calls made: %d", n)
	}
	h.assertClean()
}

func writeTestKey(t *testing.T) (path, authorized string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	sp, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return path, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sp)))
}

func TestExistingSSHKeyIsNotRegisteredOrDeleted(t *testing.T) {
	h := newHarness(t)
	path, pub := writeTestKey(t)
	h.api.AllowedSSHKey = pub
	b := h.builder(h.config(map[string]any{"ssh_key_id": "key_existing", "ssh_private_key_file": path}))
	if _, err := h.run(context.Background(), b); err != nil {
		t.Fatalf("build failed: %v\n%s", err, h.out.String())
	}
	if n := len(h.api.CallsTo("POST /ssh-keys")) + len(h.api.CallsTo("DELETE /ssh-keys/{id}")); n != 0 {
		t.Fatalf("existing key was registered or deleted (%d calls)", n)
	}
	if h.ssh.connections() == 0 {
		t.Fatal("no SSH connection with the existing key")
	}
}

func TestSSHKeyNameTakenAdoptsOnlyOwnKey(t *testing.T) {
	t.Run("same key", func(t *testing.T) {
		h := newHarness(t)
		path, pub := writeTestKey(t)
		h.api.AddSSHKey("key_prior", "packer-build-one", pub+" comment")
		h.api.AllowedSSHKey = pub
		b := h.builder(h.config(map[string]any{"instance_name": "build-one", "ssh_private_key_file": path}))
		if _, err := h.run(context.Background(), b); err != nil {
			t.Fatalf("build failed: %v", err)
		}
		if d := h.api.CallsTo("DELETE /ssh-keys/{id}"); len(d) != 1 || !strings.HasSuffix(d[0].Path, "/key_prior") {
			t.Fatalf("adopted key not cleaned up: %v", d)
		}
	})
	t.Run("different key", func(t *testing.T) {
		h := newHarness(t)
		path, _ := writeTestKey(t)
		_, other := writeTestKey(t)
		h.api.AddSSHKey("key_prior", "packer-build-two", other)
		b := h.builder(h.config(map[string]any{"instance_name": "build-two", "ssh_private_key_file": path}))
		_, err := h.run(context.Background(), b)
		if err == nil || !strings.Contains(err.Error(), "already exists") {
			t.Fatalf("err = %v", err)
		}
		if n := len(h.api.CallsTo("DELETE /ssh-keys/{id}")); n != 0 {
			t.Fatal("someone else's key was deleted")
		}
	})
}

func TestCustomImageAsSource(t *testing.T) {
	h := newHarness(t)
	b := h.builder(h.config(map[string]any{"image_slug": nil, "image_id": "cimg_base1"}))
	if _, err := h.run(context.Background(), b); err != nil {
		t.Fatalf("build failed: %v", err)
	}
	body := h.api.CallsTo("POST /instances")[0].Body
	if !strings.Contains(body, `"image_id":"cimg_base1"`) || strings.Contains(body, "image_slug") {
		t.Fatalf("create body = %s", body)
	}
}

func TestCommHost(t *testing.T) {
	state := new(multistep.BasicStateBag)
	if _, err := commHost("")(state); err == nil {
		t.Fatal("expected an error with no address")
	}
	state.Put(stateSSHHost, "198.51.100.7")
	if h, _ := commHost("")(state); h != "198.51.100.7" {
		t.Fatalf("host = %s", h)
	}
	if h, _ := commHost("10.1.1.1")(state); h != "10.1.1.1" {
		t.Fatalf("ssh_host override ignored: %s", h)
	}
}
