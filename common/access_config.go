//go:generate packer-sdc struct-markdown
//go:generate packer-sdc mapstructure-to-hcl2 -type AccessConfig

// Package common holds configuration shared by the builder and the data source.
package common

import (
	"errors"
	"fmt"
	"os"

	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"

	"github.com/Pantech-Dynamics/packer-plugin-pantech/internal/pantechapi"
	"github.com/Pantech-Dynamics/packer-plugin-pantech/version"
)

// EnvAPIKey is the environment variable read when api_key is not set.
const EnvAPIKey = "PANTECH_API_KEY" //nolint:gosec // the variable's name, not a credential

// EnvAPIURL is the environment variable read when api_url is not set.
const EnvAPIURL = "PANTECH_API_URL"

// AccessConfig is how the plugin signs in to the Pantech API.
type AccessConfig struct {
	// A Pantech API key (`PAN_...`). Defaults to the `PANTECH_API_KEY`
	// environment variable, which keeps the key out of templates. Treat it as
	// sensitive: declare the variable that holds it with `sensitive = true`.
	// The key is never written to logs. Building an image needs a key with
	// the **Read and write** scope; the data source needs only **Read only**.
	APIKey string `mapstructure:"api_key" required:"true"`
	// The public API's base URL. Defaults to the `PANTECH_API_URL`
	// environment variable, then to `https://api.pantechdynamics.com/public/v1`.
	// It must use `https`; `http` is accepted only for `localhost`.
	APIURL string `mapstructure:"api_url" required:"false"`
}

// Prepare fills defaults from the environment and validates the settings.
// It registers the API key with Packer's log filter so it is redacted from
// every log line.
func (c *AccessConfig) Prepare() []error {
	var errs []error
	if c.APIKey == "" {
		c.APIKey = os.Getenv(EnvAPIKey)
	}
	if c.APIURL == "" {
		c.APIURL = os.Getenv(EnvAPIURL)
	}
	if c.APIURL == "" {
		c.APIURL = pantechapi.DefaultBaseURL
	}
	if c.APIKey != "" {
		packersdk.LogSecretFilter.Set(c.APIKey)
	}
	if err := pantechapi.ValidateAPIKey(c.APIKey); err != nil {
		errs = append(errs, err)
	}
	if u, err := pantechapi.ValidateBaseURL(c.APIURL); err != nil {
		errs = append(errs, err)
	} else {
		c.APIURL = u.String()
	}
	return errs
}

// Client returns an API client for these settings.
func (c *AccessConfig) Client(opts ...func(*pantechapi.Options)) (*pantechapi.Client, error) {
	if c == nil {
		return nil, errors.New("missing access configuration")
	}
	o := pantechapi.Options{
		BaseURL:   c.APIURL,
		APIKey:    c.APIKey,
		UserAgent: fmt.Sprintf("packer-plugin-pantech/%s", version.PluginVersion.FormattedVersion()),
	}
	for _, f := range opts {
		f(&o)
	}
	return pantechapi.New(o)
}
