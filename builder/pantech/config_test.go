package pantech

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/packer-plugin-sdk/multistep"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
)

func baseConfig() map[string]any {
	return map[string]any{
		"api_key":                               testToken,
		"plan_slug":                             "starter",
		"image_slug":                            "ubuntu-24-04",
		"ssh_username":                          "ubuntu",
		"temporary_security_group_source_cidrs": []string{"203.0.113.10/32"},
	}
}

func with(m map[string]any, kv ...any) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	for i := 0; i < len(kv); i += 2 {
		if kv[i+1] == nil {
			delete(out, kv[i].(string))
			continue
		}
		out[kv[i].(string)] = kv[i+1]
	}
	return out
}

func TestConfigValid(t *testing.T) {
	var c Config
	warns, err := c.Prepare(baseConfig())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(warns) != 0 {
		t.Fatalf("unexpected warnings: %v", warns)
	}
	if c.APIURL != "https://api.pantechdynamics.com/public/v1" {
		t.Errorf("api_url default = %q", c.APIURL)
	}
	if c.Comm.SSHTemporaryKeyPairType != "ed25519" {
		t.Errorf("temporary key type = %q, want ed25519", c.Comm.SSHTemporaryKeyPairType)
	}
	if !instanceNameRe.MatchString(c.InstanceName) || !strings.HasPrefix(c.ImageName, "packer-") {
		t.Errorf("defaults: instance %q image %q", c.InstanceName, c.ImageName)
	}
	if c.InstanceTags["managed-by"] != "packer" {
		t.Errorf("managed-by tag missing: %v", c.InstanceTags)
	}
	if c.CreateTimeout == 0 || c.ImageTimeout == 0 || c.StopTimeout == 0 || c.CleanupTimeout == 0 {
		t.Error("timeouts not defaulted")
	}
}

func TestConfigAPIKeyFromEnvironment(t *testing.T) {
	t.Setenv("PANTECH_API_KEY", "PAN_fromenv_123")
	var c Config
	if _, err := c.Prepare(with(baseConfig(), "api_key", nil)); err != nil {
		t.Fatal(err)
	}
	if c.APIKey != "PAN_fromenv_123" {
		t.Fatalf("api_key = %q", c.APIKey)
	}
}

func TestConfigInvalid(t *testing.T) {
	t.Setenv("PANTECH_API_KEY", "")
	t.Setenv("PANTECH_API_URL", "")
	big := "#!/bin/sh\n" + strings.Repeat("x", maxUserDataBytes)
	cases := map[string]struct {
		cfg  map[string]any
		want string
	}{
		"no api key":             {with(baseConfig(), "api_key", nil), "api_key is required"},
		"header injection key":   {with(baseConfig(), "api_key", "PAN_x\r\nX-A: b"), "not allowed"},
		"http remote api":        {with(baseConfig(), "api_url", "http://api.pantechdynamics.com/public/v1"), "https"},
		"api url credentials":    {with(baseConfig(), "api_url", "https://u:p@api.pantechdynamics.com"), "credentials"},
		"no plan":                {with(baseConfig(), "plan_slug", nil), "plan_slug is required"},
		"bad plan":               {with(baseConfig(), "plan_slug", "../etc"), "plan_slug"},
		"no image":               {with(baseConfig(), "image_slug", nil), "one of image_slug or image_id"},
		"both images":            {with(baseConfig(), "image_id", "cimg_1"), "not both"},
		"bad image id":           {with(baseConfig(), "image_slug", nil, "image_id", "cimg_1/../x"), "image_id"},
		"winrm":                  {with(baseConfig(), "communicator", "winrm", "winrm_username", "a"), "Linux only"},
		"no ssh user":            {with(baseConfig(), "ssh_username", nil), "ssh_username"},
		"bad instance name":      {with(baseConfig(), "instance_name", "Bad_Name"), "instance_name"},
		"long instance name":     {with(baseConfig(), "instance_name", strings.Repeat("a", 64)), "instance_name"},
		"user data both":         {with(baseConfig(), "user_data", "#!/bin/sh", "user_data_file", "x"), "not both"},
		"user data base64":       {with(baseConfig(), "user_data", "IyEvYmluL3NoCg=="), "not base64"},
		"user data too large":    {with(baseConfig(), "user_data", big), "limit is 10240"},
		"user data nul":          {with(baseConfig(), "user_data", "#!/bin/sh\x00"), "NUL"},
		"user data file absent":  {with(baseConfig(), "user_data_file", "/does/not/exist"), "user_data_file"},
		"bad cidr":               {with(baseConfig(), "temporary_security_group_source_cidrs", []string{"300.1.1.1/32"}), "IPv4 range"},
		"ipv6 cidr":              {with(baseConfig(), "temporary_security_group_source_cidrs", []string{"2001:db8::/64"}), "IPv4 range"},
		"host bits":              {with(baseConfig(), "temporary_security_group_source_cidrs", []string{"203.0.113.10/24"}), "host bits"},
		"too many cidrs":         {with(baseConfig(), "temporary_security_group_source_cidrs", strings.Split(strings.Repeat("10.0.0.1,", 11)[:99], ",")), "at most"},
		"world open subnet":      {with(baseConfig(), "subnet_id", "subnet_1", "temporary_security_group_source_cidrs", []string{"0.0.0.0/0"}), "whole subnet"},
		"lookup url http":        {with(baseConfig(), "source_ip_lookup_url", "http://example.invalid/ip"), "https"},
		"no source range":        {with(baseConfig(), "temporary_security_group_source_cidrs", nil), "refusing to open SSH"},
		"world open standard":    {with(baseConfig(), "temporary_security_group_source_cidrs", []string{"0.0.0.0/0"}), "contains 0.0.0.0/0"},
		"network without subnet": {with(baseConfig(), "network_id", "net_1"), "needs subnet_id"},
		"private ip standard":    {with(baseConfig(), "use_private_ip", true), "needs subnet_id"},
		"sg with subnet":         {with(baseConfig(), "subnet_id", "subnet_1", "security_group_id", "sg_1"), "standard servers only"},
		"key id without key":     {with(baseConfig(), "ssh_key_id", "key_1"), "ssh_private_key_file"},
		"agent without key id":   {with(baseConfig(), "ssh_agent_auth", true), "needs ssh_key_id"},
		"image name too long":    {with(baseConfig(), "image_name", strings.Repeat("n", 65)), "image_name"},
		"image name control":     {with(baseConfig(), "image_name", "a\nb"), "image_name"},
		"bad tag":                {with(baseConfig(), "instance_tags", map[string]string{"": "x"}), "instance_tags"},
		"negative timeout":       {with(baseConfig(), "create_timeout", "-1m"), "create_timeout"},
		"bad region":             {with(baseConfig(), "region", "AF ABJ"), "region"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var c Config
			_, err := c.Prepare(tc.cfg)
			if err == nil {
				t.Fatalf("expected an error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q lacks %q", err, tc.want)
			}
			if strings.Contains(err.Error(), testToken) {
				t.Fatal("the API key appears in a configuration error")
			}
		})
	}
}

// Without a source range a standard server's build refuses to start, and
// the refusal says how to fix it, safest option first.
func TestConfigRefusesSSHOpenToAnywhere(t *testing.T) {
	var c Config
	_, err := c.Prepare(with(baseConfig(), "temporary_security_group_source_cidrs", nil))
	if err == nil {
		t.Fatal("a build with SSH open to anywhere was accepted")
	}
	msg := err.Error()
	if !strings.Contains(msg, "neither temporary_security_group_source_cidrs nor source_ip_lookup_url is set") {
		t.Fatalf("refusal %q does not say what is missing", msg)
	}
	msg = msg[strings.Index(msg, "Fix it"):]
	fixes := []string{"(1) set temporary_security_group_source_cidrs", `= ["203.0.113.10/32"]`, "(2) set source_ip_lookup_url",
		"(3) only if neither is possible, set temporary_security_group_allow_any = true", "not recommended"}
	last := -1
	for _, fix := range fixes {
		i := strings.Index(msg, fix)
		if i < 0 {
			t.Fatalf("refusal %q lacks %q", msg, fix)
		}
		if i < last {
			t.Fatalf("refusal %q does not list the fixes safest first", msg)
		}
		last = i
	}
}

// Only the temporary security group of a standard server is guarded: the
// user's own group, a skipped group, a subnet (no rule without explicit
// ranges) and no communicator open nothing to anywhere.
func TestConfigAllowsNoSourceRangeWhereNothingIsOpened(t *testing.T) {
	for name, cfg := range map[string]map[string]any{
		"own group":     with(baseConfig(), "temporary_security_group_source_cidrs", nil, "security_group_id", "sg_1"),
		"skipped group": with(baseConfig(), "temporary_security_group_source_cidrs", nil, "skip_temporary_security_group", true),
		"subnet":        with(baseConfig(), "temporary_security_group_source_cidrs", nil, "subnet_id", "subnet_1"),
		"no ssh":        with(baseConfig(), "temporary_security_group_source_cidrs", nil, "communicator", "none"),
		"lookup url":    with(baseConfig(), "temporary_security_group_source_cidrs", nil, "source_ip_lookup_url", "https://example.invalid/ip"),
	} {
		t.Run(name, func(t *testing.T) {
			var c Config
			warns, err := c.Prepare(cfg)
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range warns {
				if strings.Contains(w, "0.0.0.0/0") {
					t.Fatalf("warning %q", w)
				}
			}
		})
	}
}

func TestConfigAllowAnyOpensWithAWarning(t *testing.T) {
	for name, cfg := range map[string]map[string]any{
		"no range":      with(baseConfig(), "temporary_security_group_source_cidrs", nil, "temporary_security_group_allow_any", true),
		"listed anyway": with(baseConfig(), "temporary_security_group_source_cidrs", []string{"0.0.0.0/0"}, "temporary_security_group_allow_any", true),
	} {
		t.Run(name, func(t *testing.T) {
			var c Config
			warns, err := c.Prepare(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if len(warns) != 1 || !strings.Contains(warns[0], "0.0.0.0/0") || !strings.Contains(warns[0], "temporary_security_group_allow_any") {
				t.Fatalf("warnings = %v", warns)
			}
		})
	}
}

func TestConfigAllowAnyWithARangeHasNoEffect(t *testing.T) {
	var c Config
	warns, err := c.Prepare(with(baseConfig(), "temporary_security_group_allow_any", true))
	if err != nil {
		t.Fatal(err)
	}
	if len(warns) != 1 || !strings.Contains(warns[0], "no effect") {
		t.Fatalf("warnings = %v", warns)
	}
}

func TestConfigNormalisesCIDRsAndReadsUserDataFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "user-data")
	if err := os.WriteFile(path, []byte("#cloud-config\npackages: [nginx]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var c Config
	if _, err := c.Prepare(with(baseConfig(), "temporary_security_group_source_cidrs", []string{"203.0.113.10"}, "user_data_file", path)); err != nil {
		t.Fatal(err)
	}
	if c.TemporarySecurityGroupSourceCIDRs[0] != "203.0.113.10/32" {
		t.Errorf("cidr = %v", c.TemporarySecurityGroupSourceCIDRs)
	}
	if !strings.HasPrefix(c.UserData, "#cloud-config") {
		t.Errorf("user data not read")
	}
}

func TestSecretsAreRegisteredWithLogFilter(t *testing.T) {
	var c Config
	ud := "#!/bin/sh\necho filter-me-please\n"
	if _, err := c.Prepare(with(baseConfig(), "user_data", ud)); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	packersdk.LogSecretFilter.SetOutput(&buf)
	defer packersdk.LogSecretFilter.SetOutput(os.Stderr)
	fmt.Fprintf(&packersdk.LogSecretFilter, "key=%s data=%s\n", testToken, ud)
	if strings.Contains(buf.String(), testToken) || strings.Contains(buf.String(), "filter-me-please") {
		t.Fatalf("secrets not redacted: %q", buf.String())
	}
}

func TestSourceIPLookup(t *testing.T) {
	cases := map[string]struct {
		handler http.HandlerFunc
		want    string
		errHas  string
	}{
		"public address":  {func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("198.51.100.23\n")) }, "198.51.100.23/32", ""},
		"private address": {func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("10.0.0.1")) }, "", "not public"},
		"garbage":         {func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("<html>hello</html>")) }, "", "not an IPv4"},
		"ipv6":            {func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("2001:db8::1")) }, "", "not an IPv4"},
		"huge":            {func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(strings.Repeat("1", 10000))) }, "", "not an IPv4"},
		"redirect": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://169.254.169.254/latest", http.StatusFound)
		}, "", "HTTP 302"},
		"error": {func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }, "", "HTTP 500"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewTLSServer(tc.handler)
			defer srv.Close()
			cfg := &Config{SourceIPLookupURL: srv.URL + "/ip"}
			cfg.Comm.Type = "ssh"
			state := new(multistep.BasicStateBag)
			state.Put(stateConfig, cfg)
			out := &syncBuffer{}
			state.Put(stateUI, &packersdk.BasicUi{Reader: strings.NewReader(""), Writer: out, ErrorWriter: out, PB: &packersdk.NoopProgressTracker{}})
			step := &stepSourceCIDRs{httpClient: srv.Client()}
			action := step.Run(context.Background(), state)
			if tc.errHas != "" {
				if action != multistep.ActionHalt {
					t.Fatal("expected the step to halt")
				}
				if err := state.Get(stateError).(error); !strings.Contains(err.Error(), tc.errHas) {
					t.Fatalf("error %q lacks %q", err, tc.errHas)
				}
				return
			}
			if got := state.Get(stateSourceCIDRs).([]string); len(got) != 1 || got[0] != tc.want {
				t.Fatalf("cidrs = %v", got)
			}
			if explicit := state.Get(stateSourceExplicit).(bool); !explicit {
				t.Fatal("a looked-up address must count as explicit")
			}
		})
	}
}

func TestSourceCIDRsDefaultIsWorldButNotExplicit(t *testing.T) {
	// A subnet build without ranges: the anywhere default is never applied
	// as a rule there (stepSubnetFirewall needs explicit ranges).
	cfg := &Config{SubnetID: "subnet_1"}
	cfg.Comm.Type = "ssh"
	state := new(multistep.BasicStateBag)
	state.Put(stateConfig, cfg)
	state.Put(stateUI, packersdk.TestUi(t))
	if action := (&stepSourceCIDRs{}).Run(context.Background(), state); action != multistep.ActionContinue {
		t.Fatalf("action = %v", action)
	}
	if got := state.Get(stateSourceCIDRs).([]string); got[0] != "0.0.0.0/0" || state.Get(stateSourceExplicit).(bool) {
		t.Fatalf("cidrs = %v explicit = %v", got, state.Get(stateSourceExplicit))
	}
}

// Even if Prepare were bypassed, the step refuses to open a temporary
// security group to anywhere without temporary_security_group_allow_any.
func TestSourceCIDRsRefusesAnywhereForTheTemporaryGroup(t *testing.T) {
	for _, allowAny := range []bool{false, true} {
		cfg := &Config{TemporarySecurityGroupAllowAny: allowAny}
		cfg.Comm.Type = "ssh"
		state := new(multistep.BasicStateBag)
		state.Put(stateConfig, cfg)
		state.Put(stateUI, packersdk.TestUi(t))
		action := (&stepSourceCIDRs{}).Run(context.Background(), state)
		if !allowAny {
			if action != multistep.ActionHalt {
				t.Fatalf("allow_any=false: action = %v", action)
			}
			if err, _ := state.Get(stateError).(error); err == nil || !strings.Contains(err.Error(), "refusing to open SSH") {
				t.Fatalf("allow_any=false: error = %v", state.Get(stateError))
			}
			if state.Get(stateSourceCIDRs) != nil {
				t.Fatal("allow_any=false: source ranges were set")
			}
			continue
		}
		if action != multistep.ActionContinue || state.Get(stateSourceCIDRs).([]string)[0] != "0.0.0.0/0" {
			t.Fatalf("allow_any=true: action = %v cidrs = %v", action, state.Get(stateSourceCIDRs))
		}
	}
}

func TestValidateUserDataKinds(t *testing.T) {
	ok := []string{"#cloud-config\n{}", "#!/bin/bash\necho hi", "#cloud-boothook\n#!/bin/sh", "## template: jinja\n#cloud-config",
		"Content-Type: multipart/mixed; boundary=x\n", "\n\n#cloud-config\n"}
	for _, s := range ok {
		if err := validateUserData(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	for _, s := range []string{"hello", "#include https://x", "\xff\xfe"} {
		if validateUserData(s) == nil {
			t.Errorf("%q accepted", s)
		}
	}
}
