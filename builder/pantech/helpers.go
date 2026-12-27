package pantech

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/hashicorp/packer-plugin-sdk/multistep"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"

	"github.com/Pantech-Dynamics/packer-plugin-pantech/internal/pantechapi"
)

// State bag keys.
const (
	stateConfig          = "config"
	stateClient          = "client"
	stateUI              = "ui"
	stateHook            = "hook"
	stateSSHKeyID        = "ssh_key_id"
	stateSourceCIDRs     = "ssh_source_cidrs"
	stateSourceExplicit  = "ssh_source_explicit"
	stateSecurityGroupID = "security_group_id"
	stateInstanceID      = "instance_id"
	stateInstance        = "instance"
	stateSSHHost         = "ssh_host"
	stateImageID         = "image_id"
	stateImage           = "image"
	stateError           = "error"
)

func getConfig(state multistep.StateBag) *Config {
	return state.Get(stateConfig).(*Config) //nolint:forcetypeassert // set by Run
}

func getClient(state multistep.StateBag) *pantechapi.Client {
	return state.Get(stateClient).(*pantechapi.Client) //nolint:forcetypeassert // set by Run
}

func getUI(state multistep.StateBag) packersdk.Ui {
	return state.Get(stateUI).(packersdk.Ui) //nolint:forcetypeassert // set by Run
}

// halt records err, shows it and stops the build.
func halt(state multistep.StateBag, err error) multistep.StepAction {
	state.Put(stateError, err)
	getUI(state).Error(err.Error())
	return multistep.ActionHalt
}

// withTimeout runs fn under a deadline and turns a deadline into a clear
// error (a cancelled build keeps context.Canceled).
func withTimeout(ctx context.Context, d time.Duration, what string, fn func(ctx context.Context) error) error {
	tctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	err := fn(tctx)
	if err != nil && errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return fmt.Errorf("timed out after %s waiting for %s", d, what)
	}
	return err
}

// cleanupContext is used by Cleanup, which runs even when the build was
// cancelled, so it does not inherit the build's context.
func cleanupContext(cfg *Config) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), cfg.CleanupTimeout)
}

// deleteResource deletes one temporary resource and waits for it to go. It
// retries while the API reports a conflict (for example a security group
// still attached to a server being deleted) or a transient error, until the
// cleanup timeout. A resource that is already gone counts as deleted. On
// failure it tells the user what to delete by hand.
func deleteResource(state multistep.StateBag, what, id string, del func(ctx context.Context, idemKey string) (*pantechapi.Accepted, error)) {
	cfg := getConfig(state)
	client := getClient(state)
	ui := getUI(state)
	ctx, cancel := cleanupContext(cfg)
	defer cancel()

	ui.Say(fmt.Sprintf("Deleting temporary %s %s...", what, id))
	err := retryConflicts(ctx, client, func(ctx context.Context) error {
		acc, err := del(ctx, pantechapi.NewIdempotencyKey())
		if err != nil {
			return err
		}
		if acc == nil {
			return nil
		}
		return client.WaitOperation(ctx, acc.OperationID)
	})
	if err != nil && !pantechapi.IsNotFound(err) {
		ui.Error(fmt.Sprintf("Could not delete the temporary %s %s: %s. Delete it yourself to stop any charges.", what, id, err))
		return
	}
}

// retryConflicts runs fn until it succeeds, returns an error that is not a
// conflict or transient, or ctx ends. A 409 means nothing changed, so each
// attempt uses a fresh idempotency key (fn builds its own).
func retryConflicts(ctx context.Context, client *pantechapi.Client, fn func(ctx context.Context) error) error {
	var last error
	for {
		err := fn(ctx)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			if last == nil {
				last = err
			}
			return last
		}
		var opErr *pantechapi.OperationError
		status := pantechapi.StatusOf(err)
		switch {
		case status == http.StatusConflict, status == http.StatusTooManyRequests, status >= 500:
		case errors.As(err, &opErr):
			// A failed delete operation may succeed when tried again.
		default:
			return err
		}
		last = err
		wait := pantechapi.RetryAfterOf(err)
		if wait <= 0 {
			wait = client.PollInterval()
		}
		if serr := client.Sleep(ctx, wait); serr != nil {
			return last
		}
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
