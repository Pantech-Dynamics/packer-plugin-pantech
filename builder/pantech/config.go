//go:generate packer-sdc struct-markdown
//go:generate packer-sdc mapstructure-to-hcl2 -type Config

package pantech

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hashicorp/packer-plugin-sdk/common"
	"github.com/hashicorp/packer-plugin-sdk/communicator"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
	"github.com/hashicorp/packer-plugin-sdk/template/config"
	"github.com/hashicorp/packer-plugin-sdk/template/interpolate"

	pcommon "github.com/Pantech-Dynamics/packer-plugin-pantech/common"
)

const (
	defaultCreateTimeout  = 20 * time.Minute
	defaultStopTimeout    = 15 * time.Minute
	defaultImageTimeout   = 60 * time.Minute
	defaultCleanupTimeout = 15 * time.Minute

	maxUserDataBytes   = 10240
	maxImageNameLength = 64
	maxSourceCIDRs     = 10
	maxTags            = 50
)

var instanceNameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// validRef accepts an id, slug or code: at most 128 characters with no
// slash, whitespace or control character, and not "." or "..". Values are
// also path-escaped when sent, so this keeps any reference inside its own
// URL segment. (It is deliberately loose: during packer validate, values
// from data sources are placeholders.)
func validRef(s string) bool {
	if s == "" || len(s) > 128 || s == "." || s == ".." {
		return false
	}
	for _, r := range s {
		if r <= ' ' || r == 0x7f || r == '/' || r == '\\' || r == '?' || r == '#' || r == '%' {
			return false
		}
	}
	return true
}

// Config is the configuration of the `pantech` builder.
type Config struct {
	common.PackerConfig  `mapstructure:",squash"`
	pcommon.AccessConfig `mapstructure:",squash"`
	Comm                 communicator.Config `mapstructure:",squash"`

	// The plan (size) of the temporary build server, such as `starter`.
	// List plans with `GET /public/v1/plans`. The plan's disk must hold the
	// image you build: servers launched from the image need a plan at least
	// as large.
	PlanSlug string `mapstructure:"plan_slug" required:"true"`
	// The catalogue image to start from, such as `ubuntu-24-04`. Set either
	// `image_slug` or `image_id`.
	ImageSlug string `mapstructure:"image_slug" required:"false"`
	// An image id to start from instead of `image_slug`: a catalogue image's
	// `img_...` id or one of your custom images (`cimg_...`), for example to
	// layer a build on top of an earlier one. A custom image builds only in
	// the region it was made in.
	ImageID string `mapstructure:"image_id" required:"false"`
	// The region to build in, such as `af-abj`. Defaults to the platform's
	// region. The custom image is made in the region the build server ran in.
	Region string `mapstructure:"region" required:"false"`
	// Build inside one of your VPC subnets instead of on a standard server
	// with its own public address. The server then has a private address
	// only, so the builder attaches a temporary public IP to reach it over
	// SSH (see `use_private_ip`).
	SubnetID string `mapstructure:"subnet_id" required:"false"`
	// The subnet's VPC. Optional with `subnet_id`; looked up when not set.
	NetworkID string `mapstructure:"network_id" required:"false"`
	// Connect to the build server's private address instead of attaching a
	// temporary public IP. Only with `subnet_id`, and only when Packer runs
	// somewhere that can reach the subnet (for example through
	// `ssh_bastion_host`, or from a server in the same VPC).
	UsePrivateIP bool `mapstructure:"use_private_ip" required:"false"`
	// An existing security group to attach to a standard build server. When
	// not set, the builder creates a temporary group that allows SSH only
	// from `temporary_security_group_source_cidrs`, and deletes it at the end.
	SecurityGroupID string `mapstructure:"security_group_id" required:"false"`
	// IPv4 ranges allowed to reach the build server's SSH port, such as
	// `["203.0.113.10/32"]`. Used for the temporary security group and the
	// temporary subnet firewall rule. Set this to the address Packer connects
	// from: on a CI runner, its public egress address or range. For a
	// standard server, set this or `source_ip_lookup_url`: with neither, the
	// build refuses to start rather than open SSH to the whole internet
	// (see `temporary_security_group_allow_any`). In a subnet, without it no
	// temporary firewall rule is made.
	TemporarySecurityGroupSourceCIDRs []string `mapstructure:"temporary_security_group_source_cidrs" required:"false"`
	// An HTTPS address that answers with the caller's public IPv4 address as
	// plain text. When set (and `temporary_security_group_source_cidrs` is
	// not), the builder asks it for Packer's public address and allows SSH
	// from that address only. Redirects are not followed and the answer must
	// be a single public IPv4 address.
	SourceIPLookupURL string `mapstructure:"source_ip_lookup_url" required:"false"`
	// Let the temporary security group allow SSH from any address
	// (`0.0.0.0/0`) for the length of the build. Not recommended: a server
	// with SSH open to the internet is found by automated scanners within
	// minutes and gets password and exploit attempts for as long as it is
	// up. Needed only when neither `temporary_security_group_source_cidrs`
	// nor `source_ip_lookup_url` can be used, or to list `0.0.0.0/0` in
	// `temporary_security_group_source_cidrs`. Defaults to `false`: without
	// a source range the build refuses to start.
	TemporarySecurityGroupAllowAny bool `mapstructure:"temporary_security_group_allow_any" required:"false"`
	// Do not create a temporary security group. The build server then uses
	// `security_group_id`, or your organization's default group, which must
	// allow SSH from Packer.
	SkipTemporarySecurityGroup bool `mapstructure:"skip_temporary_security_group" required:"false"`
	// Do not add a temporary rule to the subnet's firewall when building in
	// a subnet. The subnet's firewall must then already allow SSH from Packer.
	SkipTemporaryFirewallRule bool `mapstructure:"skip_temporary_firewall_rule" required:"false"`

	// The build server's name. Defaults to `packer-<timestamp>-<random>`.
	// Lowercase letters, digits and hyphens, starting and ending with a
	// letter or digit.
	InstanceName string `mapstructure:"instance_name" required:"false"`
	// cloud-init user data for the build server's first boot: the text
	// itself (not base64), at most 10 KiB, starting with `#cloud-config`,
	// `#!`, `#cloud-boothook`, `## template: jinja` or
	// `Content-Type: multipart/mixed`. Treated as sensitive: never logged.
	UserData string `mapstructure:"user_data" required:"false"`
	// A file to read `user_data` from. Not with `user_data`.
	UserDataFile string `mapstructure:"user_data_file" required:"false"`
	// Tags (string keys and values) for the build server. The builder adds
	// `managed-by = "packer"` unless you set that key.
	InstanceTags map[string]string `mapstructure:"instance_tags" required:"false"`
	// Install the Pantech agent on the build server. Defaults to `false`.
	// Servers launched from the image enrol their own agent identity.
	AgentEnabled bool `mapstructure:"agent_enabled" required:"false"`
	// Use an SSH key already registered in your organization instead of a
	// temporary one. Needs `ssh_private_key_file` (or `ssh_agent_auth`)
	// with the matching private key. Without it, the builder registers a
	// temporary key for the build and removes it at the end.
	SSHKeyID string `mapstructure:"ssh_key_id" required:"false"`

	// The custom image's name, 1 to 64 characters. Defaults to
	// `packer-{{timestamp}}`. Template functions are allowed.
	ImageName string `mapstructure:"image_name" required:"false"`
	// Run the build and the provisioners but do not make an image. Useful to
	// test a template. No artifact is produced.
	SkipCreateImage bool `mapstructure:"skip_create_image" required:"false"`

	// How long to wait for the build server's order to be provisioned and the
	// server to be running. Defaults to `20m`.
	CreateTimeout time.Duration `mapstructure:"create_timeout" required:"false"`
	// How long to wait for the server to stop. Defaults to `15m` (a new
	// server cannot be stopped during its first 5 minutes).
	StopTimeout time.Duration `mapstructure:"stop_timeout" required:"false"`
	// How long to wait for the image to become available. Defaults to `60m`.
	ImageTimeout time.Duration `mapstructure:"image_timeout" required:"false"`
	// How long to keep trying to delete each temporary resource at the end
	// of the build. Defaults to `15m`.
	CleanupTimeout time.Duration `mapstructure:"cleanup_timeout" required:"false"`

	ctx interpolate.Context
}

// Prepare decodes and validates the configuration.
func (c *Config) Prepare(raws ...any) ([]string, error) {
	err := config.Decode(c, &config.DecodeOpts{
		PluginType:         BuilderID,
		Interpolate:        true,
		InterpolateContext: &c.ctx,
		InterpolateFilter: &interpolate.RenderFilter{
			Exclude: []string{"run_command"},
		},
	}, raws...)
	if err != nil {
		return nil, err
	}

	var errs *packersdk.MultiError
	var warnings []string

	errs = packersdk.MultiErrorAppend(errs, c.AccessConfig.Prepare()...)

	if c.Comm.Type == "" {
		c.Comm.Type = "ssh"
	}
	switch c.Comm.Type {
	case "ssh", "none":
	default:
		errs = packersdk.MultiErrorAppend(errs, fmt.Errorf(
			"communicator %q is not supported: Pantech custom images are Linux only, so use \"ssh\" (or \"none\")", c.Comm.Type))
	}
	if c.Comm.SSHTemporaryKeyPairType == "" {
		c.Comm.SSHTemporaryKeyPairType = "ed25519"
	}
	if c.Comm.Type == "ssh" {
		errs = packersdk.MultiErrorAppend(errs, c.Comm.Prepare(&c.ctx)...)
	}
	if c.Comm.SSHPassword != "" {
		packersdk.LogSecretFilter.Set(c.Comm.SSHPassword)
	}

	// Source image.
	if c.PlanSlug == "" {
		errs = packersdk.MultiErrorAppend(errs, errors.New("plan_slug is required"))
	} else if !validRef(c.PlanSlug) {
		errs = packersdk.MultiErrorAppend(errs, errors.New("plan_slug is not a valid plan slug"))
	}
	switch {
	case c.ImageSlug == "" && c.ImageID == "":
		errs = packersdk.MultiErrorAppend(errs, errors.New("one of image_slug or image_id is required"))
	case c.ImageSlug != "" && c.ImageID != "":
		errs = packersdk.MultiErrorAppend(errs, errors.New("set image_slug or image_id, not both"))
	case c.ImageSlug != "" && !validRef(c.ImageSlug):
		errs = packersdk.MultiErrorAppend(errs, errors.New("image_slug is not a valid image slug"))
	case c.ImageID != "" && !validRef(c.ImageID):
		errs = packersdk.MultiErrorAppend(errs, errors.New("image_id is not a valid image id"))
	}
	if c.Region != "" && !validRef(c.Region) {
		errs = packersdk.MultiErrorAppend(errs, errors.New("region is not a valid region code"))
	}
	for name, v := range map[string]string{
		"subnet_id": c.SubnetID, "network_id": c.NetworkID,
		"security_group_id": c.SecurityGroupID, "ssh_key_id": c.SSHKeyID,
	} {
		if v != "" && !validRef(v) {
			errs = packersdk.MultiErrorAppend(errs, fmt.Errorf("%s is not a valid id", name))
		}
	}

	// Placement and network access.
	if c.SubnetID == "" {
		if c.NetworkID != "" {
			errs = packersdk.MultiErrorAppend(errs, errors.New("network_id needs subnet_id"))
		}
		if c.UsePrivateIP {
			errs = packersdk.MultiErrorAppend(errs, errors.New("use_private_ip needs subnet_id: a standard server has a public address"))
		}
	} else if c.SecurityGroupID != "" {
		errs = packersdk.MultiErrorAppend(errs, errors.New("security_group_id applies to standard servers only, not with subnet_id"))
	}
	if c.SecurityGroupID != "" && c.SkipTemporarySecurityGroup {
		warnings = append(warnings, "skip_temporary_security_group has no effect with security_group_id")
	}
	if len(c.TemporarySecurityGroupSourceCIDRs) > maxSourceCIDRs {
		errs = packersdk.MultiErrorAppend(errs, fmt.Errorf("temporary_security_group_source_cidrs takes at most %d ranges", maxSourceCIDRs))
	}
	for i, cidr := range c.TemporarySecurityGroupSourceCIDRs {
		norm, err := normalizeIPv4CIDR(cidr)
		if err != nil {
			errs = packersdk.MultiErrorAppend(errs, fmt.Errorf("temporary_security_group_source_cidrs[%d]: %w", i, err))
			continue
		}
		c.TemporarySecurityGroupSourceCIDRs[i] = norm
	}
	if c.SourceIPLookupURL != "" {
		if err := validateLookupURL(c.SourceIPLookupURL); err != nil {
			errs = packersdk.MultiErrorAppend(errs, err)
		}
		if len(c.TemporarySecurityGroupSourceCIDRs) > 0 {
			warnings = append(warnings, "source_ip_lookup_url is ignored because temporary_security_group_source_cidrs is set")
		}
	}
	noSourceRange := len(c.TemporarySecurityGroupSourceCIDRs) == 0 && c.SourceIPLookupURL == ""
	listsAnywhere := false
	for _, cidr := range c.TemporarySecurityGroupSourceCIDRs {
		listsAnywhere = listsAnywhere || cidr == "0.0.0.0/0"
	}
	if c.createsTemporarySecurityGroup() {
		switch {
		case (noSourceRange || listsAnywhere) && !c.TemporarySecurityGroupAllowAny:
			errs = packersdk.MultiErrorAppend(errs, errSSHOpenToAnywhere(listsAnywhere))
		case noSourceRange || listsAnywhere:
			warnings = append(warnings, "temporary_security_group_allow_any is true: the temporary security group allows SSH "+
				"from anywhere (0.0.0.0/0) while the image builds. Set temporary_security_group_source_cidrs or "+
				"source_ip_lookup_url instead to allow only Packer's address.")
		}
	}
	if c.TemporarySecurityGroupAllowAny && !noSourceRange && !listsAnywhere {
		warnings = append(warnings, "temporary_security_group_allow_any has no effect: SSH is allowed only from "+
			"temporary_security_group_source_cidrs or the address source_ip_lookup_url returns")
	}
	for _, cidr := range c.TemporarySecurityGroupSourceCIDRs {
		if cidr == "0.0.0.0/0" && c.SubnetID != "" && !c.SkipTemporaryFirewallRule {
			errs = packersdk.MultiErrorAppend(errs, errors.New(
				"temporary_security_group_source_cidrs must not contain 0.0.0.0/0 when building in a subnet: the temporary firewall rule applies to the whole subnet"))
		}
	}

	// SSH key.
	if c.SSHKeyID != "" && c.Comm.Type == "ssh" && c.Comm.SSHPrivateKeyFile == "" && !c.Comm.SSHAgentAuth {
		errs = packersdk.MultiErrorAppend(errs, errors.New("ssh_key_id needs ssh_private_key_file or ssh_agent_auth with the matching private key"))
	}
	if c.SSHKeyID == "" && c.Comm.SSHAgentAuth {
		errs = packersdk.MultiErrorAppend(errs, errors.New("ssh_agent_auth needs ssh_key_id: the builder cannot register a key it cannot read"))
	}
	if c.Comm.SSHPassword != "" {
		warnings = append(warnings, "ssh_password is ignored: Pantech images accept SSH keys only")
		c.Comm.SSHPassword = ""
	}

	// Build server.
	if c.InstanceName == "" {
		c.InstanceName = fmt.Sprintf("packer-%d-%s", time.Now().Unix(), randomHex(3))
	}
	if len(c.InstanceName) > 63 || !instanceNameRe.MatchString(c.InstanceName) {
		errs = packersdk.MultiErrorAppend(errs, errors.New(
			"instance_name must be 1 to 63 lowercase letters, digits and hyphens, starting and ending with a letter or digit"))
	}
	if c.UserData != "" && c.UserDataFile != "" {
		errs = packersdk.MultiErrorAppend(errs, errors.New("set user_data or user_data_file, not both"))
	} else if c.UserDataFile != "" {
		data, err := readLimited(c.UserDataFile, maxUserDataBytes)
		if err != nil {
			errs = packersdk.MultiErrorAppend(errs, fmt.Errorf("user_data_file: %w", err))
		} else {
			c.UserData = data
		}
	}
	if c.UserData != "" {
		if err := validateUserData(c.UserData); err != nil {
			errs = packersdk.MultiErrorAppend(errs, err)
		}
	}
	if len(c.InstanceTags) > maxTags {
		errs = packersdk.MultiErrorAppend(errs, fmt.Errorf("instance_tags takes at most %d tags", maxTags))
	}
	for k, v := range c.InstanceTags {
		if k == "" || len(k) > 128 || len(v) > 256 || hasControl(k) || hasControl(v) {
			errs = packersdk.MultiErrorAppend(errs, fmt.Errorf("instance_tags: tag %q is not valid (keys 1-128 and values up to 256 characters, no control characters)", truncate(k, 40)))
		}
	}
	if c.InstanceTags == nil {
		c.InstanceTags = map[string]string{}
	}
	if _, ok := c.InstanceTags["managed-by"]; !ok {
		c.InstanceTags["managed-by"] = "packer"
	}

	// Image.
	if c.ImageName == "" {
		name, err := interpolate.Render("packer-{{timestamp}}", nil)
		if err != nil {
			errs = packersdk.MultiErrorAppend(errs, fmt.Errorf("rendering the default image_name: %w", err))
		}
		c.ImageName = name
	}
	if l := utf8.RuneCountInString(c.ImageName); l < 1 || l > maxImageNameLength || hasControl(c.ImageName) || strings.TrimSpace(c.ImageName) != c.ImageName {
		errs = packersdk.MultiErrorAppend(errs, fmt.Errorf("image_name must be 1 to %d characters with no control characters or surrounding spaces", maxImageNameLength))
	}

	// Timeouts.
	setDefault(&c.CreateTimeout, defaultCreateTimeout)
	setDefault(&c.StopTimeout, defaultStopTimeout)
	setDefault(&c.ImageTimeout, defaultImageTimeout)
	setDefault(&c.CleanupTimeout, defaultCleanupTimeout)
	for name, d := range map[string]time.Duration{
		"create_timeout": c.CreateTimeout, "stop_timeout": c.StopTimeout,
		"image_timeout": c.ImageTimeout, "cleanup_timeout": c.CleanupTimeout,
	} {
		if d < 0 || d > 24*time.Hour {
			errs = packersdk.MultiErrorAppend(errs, fmt.Errorf("%s must be between 0 and 24h", name))
		}
	}

	if errs != nil && len(errs.Errors) > 0 {
		return warnings, errs
	}
	if c.UserData != "" {
		packersdk.LogSecretFilter.Set(c.UserData)
	}
	return warnings, nil
}

func setDefault(d *time.Duration, v time.Duration) {
	if *d == 0 {
		*d = v
	}
}

// normalizeIPv4CIDR accepts an IPv4 CIDR (or a bare address, read as /32)
// and returns it in canonical form.
func normalizeIPv4CIDR(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "/") {
		s += "/32"
	}
	ip, n, err := net.ParseCIDR(s)
	if err != nil || ip.To4() == nil {
		return "", errors.New("must be an IPv4 range such as 203.0.113.10/32")
	}
	if !ip.Equal(n.IP) {
		return "", fmt.Errorf("%s has host bits set; did you mean %s?", s, n.String())
	}
	return n.String(), nil
}

func validateLookupURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return errors.New("source_ip_lookup_url must be an https URL without credentials")
	}
	return nil
}

var userDataKinds = []string{"#cloud-config", "#!", "#cloud-boothook", "## template: jinja", "content-type: multipart/mixed"}

// validateUserData mirrors the API's checks, so mistakes are reported before
// anything is created. The API checks again.
func validateUserData(s string) error {
	if len(s) > maxUserDataBytes {
		return fmt.Errorf("user_data is %d bytes; the limit is %d bytes (10 KiB)", len(s), maxUserDataBytes)
	}
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return errors.New("user_data must be UTF-8 text with no NUL bytes")
	}
	first := ""
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			first = strings.ToLower(t)
			break
		}
	}
	for _, k := range userDataKinds {
		if strings.HasPrefix(first, k) {
			return nil
		}
	}
	return errors.New("user_data must start with #cloud-config, #!, #cloud-boothook, ## template: jinja or Content-Type: multipart/mixed (send the text itself, not base64)")
}

func readLimited(path string, limit int) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", errors.New("cannot read the file")
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, limit+1)
	n, _ := io.ReadFull(f, buf)
	if n > limit {
		return "", fmt.Errorf("the file is larger than %d bytes (10 KiB)", limit)
	}
	return string(buf[:n]), nil
}

func hasControl(s string) bool {
	for _, r := range s {
		if r < ' ' || r == 0x7f {
			return true
		}
	}
	return false
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand failed: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// createsTemporarySecurityGroup reports whether the build makes its own
// security group for SSH: a standard server (no subnet) with no group of
// the user's and the temporary group not skipped, reached over SSH.
func (c *Config) createsTemporarySecurityGroup() bool {
	return c.SubnetID == "" && c.SecurityGroupID == "" && !c.SkipTemporarySecurityGroup && c.Comm.Type == "ssh"
}

// errSSHOpenToAnywhere is the refusal for a build that would open SSH to
// every address. It says how to fix it, safest option first.
func errSSHOpenToAnywhere(listed bool) error {
	what := "neither temporary_security_group_source_cidrs nor source_ip_lookup_url is set"
	if listed {
		what = "temporary_security_group_source_cidrs contains 0.0.0.0/0"
	}
	return errors.New("refusing to open SSH on the build server to the whole internet: " + what + ". " +
		"Fix it with one of these, safest first: " +
		"(1) set temporary_security_group_source_cidrs to the public IPv4 address Packer connects from, " +
		`for example temporary_security_group_source_cidrs = ["203.0.113.10/32"]; ` +
		"(2) set source_ip_lookup_url to an HTTPS address that answers with your public IPv4 address as plain text, " +
		"and the builder allows that address only; " +
		"(3) only if neither is possible, set temporary_security_group_allow_any = true (not recommended: " +
		"the server can be reached and attacked from anywhere while it builds)")
}
