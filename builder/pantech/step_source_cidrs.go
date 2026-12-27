package pantech

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/hashicorp/packer-plugin-sdk/multistep"
)

// stepSourceCIDRs decides which addresses may reach the build server's SSH
// port: the configured ranges, else Packer's own public address from
// source_ip_lookup_url, else anywhere, which a standard server's temporary
// security group allows only with temporary_security_group_allow_any (see
// Prepare).
type stepSourceCIDRs struct {
	// httpClient is replaced in tests.
	httpClient *http.Client
}

func (s *stepSourceCIDRs) Run(ctx context.Context, state multistep.StateBag) multistep.StepAction {
	cfg := getConfig(state)
	ui := getUI(state)

	switch {
	case len(cfg.TemporarySecurityGroupSourceCIDRs) > 0:
		state.Put(stateSourceCIDRs, cfg.TemporarySecurityGroupSourceCIDRs)
		state.Put(stateSourceExplicit, true)
	case cfg.SourceIPLookupURL != "" && cfg.Comm.Type == "ssh":
		hc := s.httpClient
		if hc == nil {
			hc = lookupHTTPClient()
		}
		ip, err := lookupPublicIPv4(ctx, hc, cfg.SourceIPLookupURL)
		if err != nil {
			return halt(state, fmt.Errorf("finding Packer's public address: %w", err))
		}
		ui.Say(fmt.Sprintf("SSH will be allowed from %s only", ip))
		state.Put(stateSourceCIDRs, []string{ip + "/32"})
		state.Put(stateSourceExplicit, true)
	default:
		// Prepare refuses this already; checked again so no path opens SSH
		// to every address without temporary_security_group_allow_any.
		if cfg.createsTemporarySecurityGroup() && !cfg.TemporarySecurityGroupAllowAny {
			return halt(state, errSSHOpenToAnywhere(false))
		}
		state.Put(stateSourceCIDRs, []string{"0.0.0.0/0"})
		state.Put(stateSourceExplicit, false)
	}
	return multistep.ActionContinue
}

func (s *stepSourceCIDRs) Cleanup(multistep.StateBag) {}

func lookupHTTPClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone() //nolint:forcetypeassert // the standard library's default
	tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	return &http.Client{
		Transport: tr,
		Timeout:   15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// lookupPublicIPv4 asks an HTTPS endpoint that echoes the caller's address
// for Packer's public IPv4 address. The answer must be one public IPv4 address.
func lookupPublicIPv4(ctx context.Context, hc *http.Client, url string) (string, error) {
	if !strings.HasPrefix(url, "https://") {
		return "", errors.New("source_ip_lookup_url must use https")
	}
	cp := *hc
	cp.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", errors.New("source_ip_lookup_url is not valid")
	}
	req.Header.Set("Accept", "text/plain")
	resp, err := cp.Do(req)
	if err != nil {
		return "", errors.New("the address lookup service could not be reached")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the address lookup service answered HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 65))
	if err != nil || len(body) > 64 {
		return "", errors.New("the address lookup service's answer is not an IPv4 address")
	}
	ip := net.ParseIP(strings.TrimSpace(string(body)))
	if ip == nil || ip.To4() == nil {
		return "", errors.New("the address lookup service's answer is not an IPv4 address")
	}
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return "", errors.New("the address lookup service returned an address that is not public")
	}
	return ip.To4().String(), nil
}
