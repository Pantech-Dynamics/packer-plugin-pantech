//go:generate packer-sdc struct-markdown
//go:generate packer-sdc mapstructure-to-hcl2 -type Config,DatasourceOutput

// Package image is the pantech-image data source: it looks up an image by
// id, name or slug.
package image

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"time"

	"github.com/hashicorp/hcl/v2/hcldec"
	"github.com/hashicorp/packer-plugin-sdk/hcl2helper"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
	"github.com/hashicorp/packer-plugin-sdk/template/config"
	"github.com/zclconf/go-cty/cty"

	pcommon "github.com/Pantech-Dynamics/packer-plugin-pantech/common"
	"github.com/Pantech-Dynamics/packer-plugin-pantech/internal/pantechapi"
)

var idRe = regexp.MustCompile(`^[^/\\\s?#%]{1,128}$`)

// Config is the configuration of the `pantech-image` data source. Set
// exactly one of `id`, `name` or `slug`.
type Config struct {
	pcommon.AccessConfig `mapstructure:",squash"`

	// The image's id (`img_...` or `cimg_...`).
	ID string `mapstructure:"id" required:"false"`
	// The image's exact name, such as the `image_name` of an earlier build.
	Name string `mapstructure:"name" required:"false"`
	// A catalogue image's slug, such as `ubuntu-24-04`.
	Slug string `mapstructure:"slug" required:"false"`
	// Which images to search: `private` (your custom images), `public` (the
	// catalogue) or `all`. Defaults to `all`.
	Visibility string `mapstructure:"visibility" required:"false"`
	// Only images that can launch servers in this zone, such as `af-abj-1`.
	Zone string `mapstructure:"zone" required:"false"`
	// When several images match `name`, use the newest instead of failing.
	MostRecent bool `mapstructure:"most_recent" required:"false"`
}

// DatasourceOutput is what the data source returns.
type DatasourceOutput struct {
	// The image's id. Pass it to the builder's `image_id`, or to an
	// instance's `image_id` to launch servers from it.
	ID string `mapstructure:"id"`
	// The image's name.
	Name string `mapstructure:"name"`
	// The catalogue slug (empty for custom images).
	Slug string `mapstructure:"slug"`
	// `public` (catalogue) or `private` (your custom image).
	Visibility string `mapstructure:"visibility"`
	// `linux` or `windows`.
	OSFamily string `mapstructure:"os_family"`
	// The zones the image can launch servers in.
	Zones []string `mapstructure:"zones"`
	// For custom images, `available`; empty for catalogue images.
	Status string `mapstructure:"status"`
	// The smallest plan disk, in GB, that holds the image (custom images).
	MinDiskGB int64 `mapstructure:"min_disk_gb"`
	// The stored size in bytes (custom images).
	SizeBytes int64 `mapstructure:"size_bytes"`
	// The catalogue image a custom image was made from.
	SourceImageID string `mapstructure:"source_image_id"`
	// When the image was made (RFC 3339), for custom images.
	CreatedAt string `mapstructure:"created_at"`
}

// Datasource looks up one image.
type Datasource struct {
	config Config

	// clientOptions is replaced in tests.
	clientOptions []func(*pantechapi.Options)
}

// ConfigSpec returns the HCL2 spec of the configuration.
func (d *Datasource) ConfigSpec() hcldec.ObjectSpec { return d.config.FlatMapstructure().HCL2Spec() }

// OutputSpec returns the HCL2 spec of the output.
func (d *Datasource) OutputSpec() hcldec.ObjectSpec {
	return (&DatasourceOutput{}).FlatMapstructure().HCL2Spec()
}

// Configure decodes and validates the configuration.
func (d *Datasource) Configure(raws ...any) error {
	if err := config.Decode(&d.config, nil, raws...); err != nil {
		return err
	}
	var errs *packersdk.MultiError
	errs = packersdk.MultiErrorAppend(errs, d.config.Prepare()...)

	set := 0
	for _, v := range []string{d.config.ID, d.config.Name, d.config.Slug} {
		if v != "" {
			set++
		}
	}
	if set != 1 {
		errs = packersdk.MultiErrorAppend(errs, errors.New("set exactly one of id, name or slug"))
	}
	if d.config.ID != "" && (!idRe.MatchString(d.config.ID) || d.config.ID == "." || d.config.ID == "..") {
		errs = packersdk.MultiErrorAppend(errs, errors.New("id is not a valid image id"))
	}
	if len(d.config.Name) > 64 || len(d.config.Slug) > 128 || len(d.config.Zone) > 64 {
		errs = packersdk.MultiErrorAppend(errs, errors.New("name, slug or zone is too long"))
	}
	switch d.config.Visibility {
	case "":
		d.config.Visibility = "all"
	case "all", "public", "private":
	default:
		errs = packersdk.MultiErrorAppend(errs, errors.New(`visibility must be "all", "public" or "private"`))
	}
	if errs != nil && len(errs.Errors) > 0 {
		return errs
	}
	return nil
}

// Execute looks the image up.
func (d *Datasource) Execute() (cty.Value, error) {
	null := cty.NullVal(cty.EmptyObject)
	client, err := d.config.Client(d.clientOptions...)
	if err != nil {
		return null, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	img, err := d.find(ctx, client)
	if err != nil {
		return null, err
	}
	out := DatasourceOutput{
		ID:            img.ID,
		Name:          img.Name,
		Slug:          img.Slug,
		Visibility:    img.Visibility,
		OSFamily:      img.OSFamily,
		Zones:         img.Zones,
		Status:        deref(img.Status),
		SourceImageID: deref(img.SourceImageID),
		CreatedAt:     deref(img.CreatedAt),
	}
	if out.Zones == nil {
		out.Zones = []string{}
	}
	if img.MinDiskGB != nil {
		out.MinDiskGB = *img.MinDiskGB
	}
	if img.SizeBytes != nil {
		out.SizeBytes = *img.SizeBytes
	}
	return hcl2helper.HCL2ValueFromConfig(out, d.OutputSpec()), nil
}

func (d *Datasource) find(ctx context.Context, client *pantechapi.Client) (*pantechapi.Image, error) {
	c := d.config
	if c.ID != "" {
		img, err := client.GetImage(ctx, c.ID)
		if err != nil {
			if pantechapi.IsNotFound(err) {
				return nil, fmt.Errorf("no image with id %q", c.ID)
			}
			return nil, err
		}
		if err := usable(img, c); err != nil {
			return nil, err
		}
		return img, nil
	}

	all, err := client.ListImages(ctx, c.Visibility)
	if err != nil {
		return nil, err
	}
	var matches []pantechapi.Image
	for _, img := range all {
		if (c.Name != "" && img.Name != c.Name) || (c.Slug != "" && img.Slug != c.Slug) {
			continue
		}
		if usable(&img, c) != nil {
			continue
		}
		matches = append(matches, img)
	}
	what := fmt.Sprintf("name %q", c.Name)
	if c.Slug != "" {
		what = fmt.Sprintf("slug %q", c.Slug)
	}
	switch {
	case len(matches) == 0:
		return nil, fmt.Errorf("no available image with %s", what)
	case len(matches) == 1:
		return &matches[0], nil
	case !c.MostRecent:
		return nil, fmt.Errorf("%d images match %s; use id, or set most_recent = true", len(matches), what)
	}
	sort.SliceStable(matches, func(i, j int) bool {
		return created(matches[i]).After(created(matches[j]))
	})
	return &matches[0], nil
}

// usable checks that an image can be launched: available, and in the zone
// asked for.
func usable(img *pantechapi.Image, c Config) error {
	if s := deref(img.Status); s != "" && s != pantechapi.ImageAvailable {
		return fmt.Errorf("image %s is %s, not available", img.ID, s)
	}
	if c.Visibility != "all" && img.Visibility != "" && img.Visibility != c.Visibility {
		return fmt.Errorf("image %s is %s, not %s", img.ID, img.Visibility, c.Visibility)
	}
	if c.Zone != "" {
		for _, z := range img.Zones {
			if z == c.Zone {
				return nil
			}
		}
		return fmt.Errorf("image %s cannot launch servers in %s", img.ID, c.Zone)
	}
	return nil
}

func created(img pantechapi.Image) time.Time {
	t, err := time.Parse(time.RFC3339, deref(img.CreatedAt))
	if err != nil {
		return time.Time{}
	}
	return t
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
