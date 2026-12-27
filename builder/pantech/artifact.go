package pantech

import (
	"context"
	"fmt"
	"time"

	registryimage "github.com/hashicorp/packer-plugin-sdk/packer/registry/image"

	"github.com/Pantech-Dynamics/packer-plugin-pantech/internal/pantechapi"
)

// Artifact is a Pantech custom image.
type Artifact struct {
	// ImageID is the image's id (cimg_...), used with image_id to launch servers.
	ImageID string
	// ImageName is the image's name.
	ImageName string
	// Region and Zone are where the image was made; it launches there only.
	Region string
	Zone   string
	// SourceImage is the image_slug or image_id the build started from, and
	// SourceImageID that image's id.
	SourceImage   string
	SourceImageID string
	// StateData holds the build's generated data for post-processors.
	StateData map[string]any

	client  *pantechapi.Client
	timeout time.Duration
}

// BuilderId returns the builder's id.
func (*Artifact) BuilderId() string { return BuilderID } //nolint:revive // Packer's interface name

// Files returns nothing: the image lives in Pantech.
func (*Artifact) Files() []string { return nil }

// Id returns the image id.
func (a *Artifact) Id() string { return a.ImageID } //nolint:revive // Packer's interface name

// String describes the artifact.
func (a *Artifact) String() string {
	where := a.Zone
	if where == "" {
		where = a.Region
	}
	if where == "" {
		return fmt.Sprintf("A custom image was created: %s (%s)", a.ImageName, a.ImageID)
	}
	return fmt.Sprintf("A custom image was created: %s (%s) in %s", a.ImageName, a.ImageID, where)
}

// State returns build data, including the HCP Packer registry metadata.
func (a *Artifact) State(name string) any {
	if name == registryimage.ArtifactStateURI {
		return a.registryMetadata()
	}
	if a.StateData == nil {
		return nil
	}
	return a.StateData[name]
}

func (a *Artifact) registryMetadata() any {
	region := a.Zone
	if region == "" {
		region = a.Region
	}
	labels := map[string]any{"image_name": a.ImageName}
	if a.Region != "" {
		labels["region"] = a.Region
	}
	if a.SourceImage != "" {
		labels["source_image"] = a.SourceImage
	}
	img, err := registryimage.FromArtifact(a,
		registryimage.WithProvider("pantech"),
		registryimage.WithID(a.ImageID),
		registryimage.WithSourceID(a.SourceImageID),
		registryimage.WithRegion(region),
		registryimage.SetLabels(labels),
	)
	if err != nil {
		return nil
	}
	return img
}

// Destroy deletes the image (packer build -force replacing an artifact,
// or a post-processor discarding it).
func (a *Artifact) Destroy() error {
	if a.client == nil || a.ImageID == "" {
		return nil
	}
	timeout := a.timeout
	if timeout <= 0 {
		timeout = defaultCleanupTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	acc, err := a.client.DeleteImage(ctx, pantechapi.NewIdempotencyKey(), a.ImageID)
	if err != nil {
		if pantechapi.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("deleting image %s: %w", a.ImageID, err)
	}
	if err := a.client.WaitOperation(ctx, acc.OperationID); err != nil {
		return fmt.Errorf("deleting image %s: %w", a.ImageID, err)
	}
	return nil
}
