package pantech

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/hashicorp/packer-plugin-sdk/multistep"

	"github.com/Pantech-Dynamics/packer-plugin-pantech/internal/pantechapi"
)

// stepSSHKey registers the build's public key with the API, unless an
// existing key (ssh_key_id) is used. The private key never leaves Packer.
type stepSSHKey struct {
	keyID string
}

func (s *stepSSHKey) Run(ctx context.Context, state multistep.StateBag) multistep.StepAction {
	cfg := getConfig(state)
	client := getClient(state)
	ui := getUI(state)

	if cfg.SSHKeyID != "" {
		ui.Say(fmt.Sprintf("Using SSH key %s", cfg.SSHKeyID))
		state.Put(stateSSHKeyID, cfg.SSHKeyID)
		return multistep.ActionContinue
	}

	pub := strings.TrimSpace(string(cfg.Comm.SSHPublicKey))
	if pub == "" {
		return halt(state, errors.New("no SSH public key to register"))
	}
	name := "packer-" + cfg.InstanceName
	ui.Say("Registering the temporary SSH key...")
	key, err := client.CreateSSHKey(ctx, pantechapi.NewIdempotencyKey(), name, pub)
	if pantechapi.HasCode(err, "SSH_KEY_NAME_TAKEN") {
		// A retried request may have gone through: adopt the key only if it
		// is ours (same name and same public key).
		key, err = findSSHKey(ctx, client, name, pub)
	}
	if err != nil {
		return halt(state, fmt.Errorf("registering the temporary SSH key: %w", err))
	}
	s.keyID = key.ID
	state.Put(stateSSHKeyID, key.ID)
	return multistep.ActionContinue
}

func findSSHKey(ctx context.Context, client *pantechapi.Client, name, pub string) (*pantechapi.SSHKey, error) {
	keys, err := client.ListSSHKeys(ctx)
	if err != nil {
		return nil, err
	}
	for i := range keys {
		if keys[i].Name == name && sameKey(keys[i].PublicKey, pub) {
			return &keys[i], nil
		}
	}
	return nil, fmt.Errorf("an SSH key named %q already exists", name)
}

// sameKey compares the type and key fields, ignoring the comment.
func sameKey(a, b string) bool {
	fa, fb := strings.Fields(a), strings.Fields(b)
	return len(fa) >= 2 && len(fb) >= 2 && fa[0] == fb[0] && fa[1] == fb[1]
}

func (s *stepSSHKey) Cleanup(state multistep.StateBag) {
	if s.keyID == "" {
		return
	}
	client := getClient(state)
	id := s.keyID
	deleteResource(state, "SSH key", id, func(ctx context.Context, k string) (*pantechapi.Accepted, error) {
		return nil, client.DeleteSSHKey(ctx, k, id)
	})
	s.keyID = ""
}
