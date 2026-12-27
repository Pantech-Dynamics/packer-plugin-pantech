package pantech

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/hashicorp/packer-plugin-sdk/multistep"
	"github.com/hashicorp/packer-plugin-sdk/packerbuilderdata"

	"github.com/Pantech-Dynamics/packer-plugin-pantech/internal/pantechapi"
)

// stepCreateInstance orders the build server, waits for it to run, and
// deletes it at the end of the build (success, failure or cancel).
type stepCreateInstance struct {
	GeneratedData *packerbuilderdata.GeneratedData
	instanceID    string
}

func (s *stepCreateInstance) Run(ctx context.Context, state multistep.StateBag) multistep.StepAction {
	cfg := getConfig(state)
	client := getClient(state)
	ui := getUI(state)

	req := &pantechapi.CreateInstanceRequest{
		Name:         cfg.InstanceName,
		PlanSlug:     cfg.PlanSlug,
		ImageSlug:    cfg.ImageSlug,
		ImageID:      cfg.ImageID,
		UserData:     cfg.UserData,
		Region:       cfg.Region,
		SubnetID:     cfg.SubnetID,
		NetworkID:    cfg.NetworkID,
		Tags:         cfg.InstanceTags,
		AgentEnabled: cfg.AgentEnabled,
	}
	if v, ok := state.GetOk(stateSSHKeyID); ok {
		req.SSHKeyID, _ = v.(string)
	}
	if v, ok := state.GetOk(stateSecurityGroupID); ok {
		req.SecurityGroupID, _ = v.(string)
	}

	ui.Say(fmt.Sprintf("Creating build server %s (plan %s)...", cfg.InstanceName, cfg.PlanSlug))
	var inst *pantechapi.Instance
	err := withTimeout(ctx, cfg.CreateTimeout, "the build server", func(ctx context.Context) error {
		order, err := client.CreateInstance(ctx, pantechapi.NewIdempotencyKey(), req)
		if err != nil {
			return err
		}
		s.instanceID = order.InstanceID
		state.Put(stateInstanceID, order.InstanceID)
		ui.Say(fmt.Sprintf("Ordered build server %s (order %s), waiting for it to be provisioned...", order.InstanceID, order.ID))

		if order.Status != pantechapi.OrderProvisioned {
			if err := client.Poll(ctx, func(ctx context.Context) (bool, error) {
				o, err := client.GetInstanceOrder(ctx, order.ID)
				if err != nil {
					return false, err
				}
				return orderDone(o)
			}); err != nil {
				return err
			}
		}

		return client.Poll(ctx, func(ctx context.Context) (bool, error) {
			i, err := client.GetInstance(ctx, s.instanceID)
			if err != nil {
				return false, err
			}
			switch i.ObservedState {
			case "running":
				inst = i
				return true, nil
			case "failed", "deleted", "deleting":
				msg := fmt.Sprintf("the build server is %s", i.ObservedState)
				if i.Failure != nil {
					msg += fmt.Sprintf(": %s: %s", i.Failure.Code, i.Failure.Reason)
				}
				return false, errors.New(msg)
			}
			return false, nil
		})
	})
	if err != nil {
		return halt(state, fmt.Errorf("creating the build server: %w", err))
	}

	state.Put(stateInstance, inst)
	switch {
	case cfg.UsePrivateIP:
		if deref(inst.PrivateIPv4) == "" && cfg.Comm.Type == "ssh" {
			return halt(state, errors.New("the build server has no private address"))
		}
		state.Put(stateSSHHost, deref(inst.PrivateIPv4))
	case cfg.SubnetID == "":
		if deref(inst.PublicIPv4) == "" && cfg.Comm.Type == "ssh" {
			return halt(state, errors.New("the build server has no public address"))
		}
		state.Put(stateSSHHost, deref(inst.PublicIPv4))
	}

	source := cfg.ImageSlug
	if source == "" {
		source = cfg.ImageID
	}
	s.GeneratedData.Put("InstanceID", inst.ID)
	s.GeneratedData.Put("InstanceName", inst.Name)
	s.GeneratedData.Put("SourceImage", source)
	s.GeneratedData.Put("SourceImageID", inst.ImageID)
	s.GeneratedData.Put("Region", deref(inst.Region))
	s.GeneratedData.Put("Zone", deref(inst.Zone))
	ui.Say(fmt.Sprintf("Build server %s is running", inst.ID))
	return multistep.ActionContinue
}

// orderDone reports whether an order is provisioned, or fails if it ended
// without a server.
func orderDone(o *pantechapi.InstanceOrder) (bool, error) {
	switch o.Status {
	case pantechapi.OrderProvisioned:
		return true, nil
	case pantechapi.OrderPaymentFailed:
		return false, fmt.Errorf("the order's payment failed (%s): add credit or a default card, then try again", deref(o.FailureCode))
	case pantechapi.OrderFailed:
		return false, fmt.Errorf("the order failed (%s); any payment taken was returned to your credit", deref(o.FailureCode))
	}
	return false, nil
}

func (s *stepCreateInstance) Cleanup(state multistep.StateBag) {
	if s.instanceID == "" {
		return
	}
	client := getClient(state)
	id := s.instanceID
	deleteResource(state, "build server", id, func(ctx context.Context, k string) (*pantechapi.Accepted, error) {
		return client.DeleteInstance(ctx, k, id)
	})
	s.instanceID = ""
}

// stepStopInstance stops the build server before it is imaged.
type stepStopInstance struct{}

func (s *stepStopInstance) Run(ctx context.Context, state multistep.StateBag) multistep.StepAction {
	cfg := getConfig(state)
	client := getClient(state)
	ui := getUI(state)
	if cfg.SkipCreateImage {
		return multistep.ActionContinue
	}
	id := state.Get(stateInstanceID).(string) //nolint:forcetypeassert // set by stepCreateInstance

	ui.Say("Stopping the build server...")
	err := withTimeout(ctx, cfg.StopTimeout, "the build server to stop", func(ctx context.Context) error {
		var acc *pantechapi.Accepted
		for {
			var err error
			acc, err = client.StopInstance(ctx, pantechapi.NewIdempotencyKey(), id)
			if err == nil {
				break
			}
			// A new server cannot be stopped while its first boot finishes.
			if pantechapi.HasCode(err, "INSTANCE_POWER_LOCKED") || pantechapi.StatusOf(err) == http.StatusConflict {
				wait := pantechapi.RetryAfterOf(err)
				if wait <= 0 {
					wait = 15 * time.Second
				}
				ui.Say(fmt.Sprintf("The build server cannot be stopped yet; trying again in %s...", wait.Round(time.Second)))
				if err := client.Sleep(ctx, wait); err != nil {
					return err
				}
				continue
			}
			return err
		}
		if err := client.WaitOperation(ctx, acc.OperationID); err != nil {
			return err
		}
		return client.Poll(ctx, func(ctx context.Context) (bool, error) {
			i, err := client.GetInstance(ctx, id)
			if err != nil {
				return false, err
			}
			if i.ObservedState == "failed" {
				return false, errors.New("the build server failed while stopping")
			}
			return i.ObservedState == "stopped", nil
		})
	})
	if err != nil {
		return halt(state, fmt.Errorf("stopping the build server: %w", err))
	}
	return multistep.ActionContinue
}

func (s *stepStopInstance) Cleanup(multistep.StateBag) {}

// stepCreateImage makes the custom image from the stopped build server. If
// the build fails or is cancelled after the image was requested, the partial
// image is deleted.
type stepCreateImage struct {
	imageID string
}

func (s *stepCreateImage) Run(ctx context.Context, state multistep.StateBag) multistep.StepAction {
	cfg := getConfig(state)
	client := getClient(state)
	ui := getUI(state)
	if cfg.SkipCreateImage {
		ui.Say("skip_create_image is set: no image is made")
		return multistep.ActionContinue
	}
	instanceID := state.Get(stateInstanceID).(string) //nolint:forcetypeassert // set by stepCreateInstance

	ui.Say(fmt.Sprintf("Creating custom image %q...", cfg.ImageName))
	var img *pantechapi.Image
	err := withTimeout(ctx, cfg.ImageTimeout, "the image", func(ctx context.Context) error {
		acc, err := client.CreateImage(ctx, pantechapi.NewIdempotencyKey(), cfg.ImageName, pantechapi.ImageSource{InstanceID: instanceID})
		if err != nil {
			return err
		}
		s.imageID = acc.ResourceID
		state.Put(stateImageID, acc.ResourceID)
		ui.Say(fmt.Sprintf("Waiting for image %s to become available (this can take a while)...", acc.ResourceID))
		if err := client.WaitOperation(ctx, acc.OperationID); err != nil {
			return err
		}
		return client.Poll(ctx, func(ctx context.Context) (bool, error) {
			i, err := client.GetImage(ctx, s.imageID)
			if err != nil {
				return false, err
			}
			switch deref(i.Status) {
			case pantechapi.ImageAvailable:
				img = i
				return true, nil
			case pantechapi.ImageFailed:
				return false, errors.New("the image failed")
			}
			return false, nil
		})
	})
	if err != nil {
		return halt(state, fmt.Errorf("creating the image: %w", err))
	}
	state.Put(stateImage, img)
	ui.Say(fmt.Sprintf("Image %s (%s) is available", img.Name, img.ID))
	return multistep.ActionContinue
}

func (s *stepCreateImage) Cleanup(state multistep.StateBag) {
	if s.imageID == "" {
		return
	}
	_, cancelled := state.GetOk(multistep.StateCancelled)
	_, halted := state.GetOk(multistep.StateHalted)
	if !cancelled && !halted {
		return
	}
	client := getClient(state)
	id := s.imageID
	deleteResource(state, "partial image", id, func(ctx context.Context, k string) (*pantechapi.Accepted, error) {
		return client.DeleteImage(ctx, k, id)
	})
	s.imageID = ""
}
