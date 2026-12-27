package image

import (
	"strings"
	"testing"
	"time"

	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
	"github.com/zclconf/go-cty/cty"

	"github.com/Pantech-Dynamics/packer-plugin-pantech/internal/fakeapi"
	"github.com/Pantech-Dynamics/packer-plugin-pantech/internal/pantechapi"
)

const token = "PAN_datasourcetest_123456"

var _ packersdk.Datasource = &Datasource{}

func newFake(t *testing.T) *fakeapi.Server {
	t.Helper()
	api := fakeapi.New(token)
	t.Cleanup(api.Close)
	api.AddImage(map[string]any{"id": "img_ubuntu", "slug": "ubuntu-24-04", "name": "Ubuntu 24.04", "version": "1",
		"zones": []string{"af-abj-1"}, "os_family": "linux", "visibility": "public", "owner": nil, "status": nil})
	api.AddImage(map[string]any{"id": "cimg_old", "slug": "", "name": "web-base", "version": "1", "zones": []string{"af-abj-1"},
		"os_family": "linux", "visibility": "private", "owner": "org", "status": "available", "min_disk_gb": 20,
		"size_bytes": 1073741824, "source_image_id": "img_ubuntu", "created_at": "2026-12-01T10:00:00Z"})
	api.AddImage(map[string]any{"id": "cimg_new", "slug": "", "name": "web-base", "version": "1", "zones": []string{"af-abj-1"},
		"os_family": "linux", "visibility": "private", "owner": "org", "status": "available", "min_disk_gb": 25,
		"size_bytes": 2147483648, "source_image_id": "img_ubuntu", "created_at": "2026-12-20T10:00:00Z"})
	api.AddImage(map[string]any{"id": "cimg_wip", "slug": "", "name": "wip", "version": "1", "zones": []string{"af-abj-1"},
		"os_family": "linux", "visibility": "private", "owner": "org", "status": "creating"})
	return api
}

func run(t *testing.T, api *fakeapi.Server, cfg map[string]any) (cty.Value, error) {
	t.Helper()
	d := &Datasource{clientOptions: []func(*pantechapi.Options){func(o *pantechapi.Options) {
		o.MinBackoff, o.MaxBackoff = time.Millisecond, time.Millisecond
		o.Logf = func(string, ...any) {}
	}}}
	cfg["api_key"] = token
	cfg["api_url"] = api.BaseURL()
	if err := d.Configure(cfg); err != nil {
		return cty.NilVal, err
	}
	return d.Execute()
}

func TestLookupBySlug(t *testing.T) {
	v, err := run(t, newFake(t), map[string]any{"slug": "ubuntu-24-04", "visibility": "public"})
	if err != nil {
		t.Fatal(err)
	}
	if v.GetAttr("id").AsString() != "img_ubuntu" || v.GetAttr("os_family").AsString() != "linux" {
		t.Fatalf("output = %#v", v)
	}
}

func TestLookupByID(t *testing.T) {
	v, err := run(t, newFake(t), map[string]any{"id": "cimg_old"})
	if err != nil {
		t.Fatal(err)
	}
	if v.GetAttr("name").AsString() != "web-base" || v.GetAttr("visibility").AsString() != "private" {
		t.Fatalf("output = %#v", v)
	}
	if mb, _ := v.GetAttr("min_disk_gb").AsBigFloat().Int64(); mb != 20 {
		t.Fatalf("min_disk_gb = %d", mb)
	}
}

func TestLookupByNameAmbiguous(t *testing.T) {
	api := newFake(t)
	if _, err := run(t, api, map[string]any{"name": "web-base"}); err == nil || !strings.Contains(err.Error(), "most_recent") {
		t.Fatalf("err = %v", err)
	}
	v, err := run(t, api, map[string]any{"name": "web-base", "most_recent": true, "visibility": "private"})
	if err != nil {
		t.Fatal(err)
	}
	if v.GetAttr("id").AsString() != "cimg_new" {
		t.Fatalf("picked %s, want the newest", v.GetAttr("id").AsString())
	}
}

func TestLookupSkipsUnavailableAndOtherZones(t *testing.T) {
	api := newFake(t)
	if _, err := run(t, api, map[string]any{"name": "wip"}); err == nil {
		t.Fatal("an image still being created was returned")
	}
	if _, err := run(t, api, map[string]any{"id": "cimg_wip"}); err == nil {
		t.Fatal("an image still being created was returned by id")
	}
	if _, err := run(t, api, map[string]any{"slug": "ubuntu-24-04", "zone": "af-lag-1"}); err == nil {
		t.Fatal("an image outside the zone was returned")
	}
	if _, err := run(t, api, map[string]any{"id": "cimg_missing"}); err == nil || !strings.Contains(err.Error(), "no image") {
		t.Fatalf("missing id err = %v", err)
	}
}

func TestConfigureValidation(t *testing.T) {
	api := newFake(t)
	for _, cfg := range []map[string]any{
		{},
		{"id": "cimg_old", "name": "web-base"},
		{"slug": "x", "visibility": "everyone"},
		{"id": "../../etc/passwd"},
		{"name": strings.Repeat("n", 65)},
	} {
		if _, err := run(t, api, cfg); err == nil {
			t.Errorf("%v: expected an error", cfg)
		}
	}
}

func TestWrongKeyIsReportedWithoutLeakingIt(t *testing.T) {
	api := newFake(t)
	d := &Datasource{clientOptions: []func(*pantechapi.Options){func(o *pantechapi.Options) { o.Logf = func(string, ...any) {} }}}
	if err := d.Configure(map[string]any{"api_key": "PAN_wrongkey_999", "api_url": api.BaseURL(), "slug": "ubuntu-24-04"}); err != nil {
		t.Fatal(err)
	}
	_, err := d.Execute()
	if err == nil || !strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), "PAN_wrongkey_999") {
		t.Fatalf("err = %v", err)
	}
}
