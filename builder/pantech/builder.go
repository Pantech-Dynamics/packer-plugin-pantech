// Package pantech is the Packer builder that makes Pantech custom images.
package pantech

import (
	"context"
	"errors"
	"fmt"

	"github.com/hashicorp/hcl/v2/hcldec"
	"github.com/hashicorp/packer-plugin-sdk/communicator"
	"github.com/hashicorp/packer-plugin-sdk/multistep"
	"github.com/hashicorp/packer-plugin-sdk/multistep/commonsteps"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
	"github.com/hashicorp/packer-plugin-sdk/packerbuilderdata"

	"github.com/Pantech-Dynamics/packer-plugin-pantech/internal/pantechapi"
)

// BuilderID identifies artifacts made by this builder.
const BuilderID = "pantech.builder"

// Builder builds Pantech custom images.
type Builder struct {
	config Config
	runner multistep.Runner

	// clientOptions and sourceCIDRs are replaced in tests.
	clientOptions []func(*pantechapi.Options)
	sourceCIDRs   *stepSourceCIDRs
}

// ConfigSpec returns the HCL2 spec of the builder's configuration.
func (b *Builder) ConfigSpec() hcldec.ObjectSpec { return b.config.FlatMapstructure().HCL2Spec() }

// Prepare validates the configuration.
func (b *Builder) Prepare(raws ...any) ([]string, []string, error) {
	warnings, err := b.config.Prepare(raws...)
	if err != nil {
		return nil, warnings, err
	}
	generated := []string{"InstanceID", "InstanceName", "SourceImage", "SourceImageID", "Region", "Zone"}
	return generated, warnings, nil
}

// Run builds the image.
func (b *Builder) Run(ctx context.Context, ui packersdk.Ui, hook packersdk.Hook) (packersdk.Artifact, error) {
	client, err := b.config.Client(b.clientOptions...)
	if err != nil {
		return nil, err
	}

	state := new(multistep.BasicStateBag)
	state.Put(stateConfig, &b.config)
	state.Put(stateClient, client)
	state.Put(stateHook, hook)
	state.Put(stateUI, ui)
	generatedData := &packerbuilderdata.GeneratedData{State: state}

	sourceCIDRs := b.sourceCIDRs
	if sourceCIDRs == nil {
		sourceCIDRs = &stepSourceCIDRs{}
	}

	steps := []multistep.Step{}
	if !b.config.Comm.SSHAgentAuth {
		steps = append(steps, &communicator.StepSSHKeyGen{
			CommConf:            &b.config.Comm,
			SSHTemporaryKeyPair: b.config.Comm.SSHTemporaryKeyPair,
		})
	}
	steps = append(steps,
		multistep.If(b.config.PackerDebug && b.config.SSHKeyID == "" && b.config.Comm.Type == "ssh",
			&communicator.StepDumpSSHKey{
				Path: fmt.Sprintf("pantech_%s.pem", b.config.PackerBuildName),
				SSH:  &b.config.Comm.SSH,
			}),
		&stepSSHKey{},
		sourceCIDRs,
		&stepSecurityGroup{},
		&stepFirewallRule{},
		&stepCreateInstance{GeneratedData: generatedData},
		&stepPublicIP{},
		&communicator.StepConnect{
			Config:    &b.config.Comm,
			Host:      commHost(b.config.Comm.Host()),
			SSHConfig: b.config.Comm.SSHConfigFunc(),
		},
		&commonsteps.StepProvision{},
		&commonsteps.StepCleanupTempKeys{Comm: &b.config.Comm},
		&stepStopInstance{},
		&stepCreateImage{},
	)

	b.runner = commonsteps.NewRunner(steps, b.config.PackerConfig, ui)
	b.runner.Run(ctx, state)

	if rawErr, ok := state.GetOk(stateError); ok {
		if err, ok := rawErr.(error); ok {
			return nil, err
		}
		return nil, errors.New("the build failed")
	}
	if _, ok := state.GetOk(multistep.StateCancelled); ok {
		return nil, errors.New("build was cancelled")
	}
	if _, ok := state.GetOk(multistep.StateHalted); ok {
		return nil, errors.New("build was halted")
	}

	raw, ok := state.GetOk(stateImage)
	if !ok {
		// skip_create_image: the build ran but there is nothing to keep.
		return nil, nil
	}
	img := raw.(*pantechapi.Image)                          //nolint:forcetypeassert // set by stepCreateImage
	inst := state.Get(stateInstance).(*pantechapi.Instance) //nolint:forcetypeassert // set by stepCreateInstance

	return &Artifact{
		ImageID:       img.ID,
		ImageName:     img.Name,
		Region:        deref(inst.Region),
		Zone:          deref(inst.Zone),
		SourceImage:   firstNonEmpty(b.config.ImageSlug, b.config.ImageID),
		SourceImageID: inst.ImageID,
		StateData:     map[string]any{"generated_data": state.Get("generated_data")},
		client:        client,
		timeout:       b.config.CleanupTimeout,
	}, nil
}

// commHost returns the address Packer connects to: ssh_host when set,
// otherwise the address the steps found.
func commHost(host string) func(multistep.StateBag) (string, error) {
	return func(state multistep.StateBag) (string, error) {
		if host != "" {
			return host, nil
		}
		if v, ok := state.GetOk(stateSSHHost); ok {
			if s, _ := v.(string); s != "" {
				return s, nil
			}
		}
		return "", errors.New("the build server has no address to connect to yet")
	}
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
