package pantech

import (
	"context"
	"fmt"
	"strconv"

	"github.com/hashicorp/packer-plugin-sdk/multistep"

	"github.com/Pantech-Dynamics/packer-plugin-pantech/internal/pantechapi"
)

// stepSecurityGroup creates a temporary security group that allows SSH only
// from the source ranges, for a standard (non-VPC) build server.
type stepSecurityGroup struct {
	groupID string
}

func (s *stepSecurityGroup) Run(ctx context.Context, state multistep.StateBag) multistep.StepAction {
	cfg := getConfig(state)
	client := getClient(state)
	ui := getUI(state)

	if cfg.SubnetID != "" {
		return multistep.ActionContinue
	}
	if cfg.SecurityGroupID != "" {
		state.Put(stateSecurityGroupID, cfg.SecurityGroupID)
		return multistep.ActionContinue
	}
	if cfg.SkipTemporarySecurityGroup || cfg.Comm.Type != "ssh" {
		return multistep.ActionContinue
	}

	cidrs := state.Get(stateSourceCIDRs).([]string) //nolint:forcetypeassert // set by stepSourceCIDRs
	port := strconv.Itoa(cfg.Comm.SSHPort)
	rules := make([]pantechapi.SecurityGroupRule, 0, len(cidrs))
	for _, c := range cidrs {
		rules = append(rules, pantechapi.SecurityGroupRule{Direction: "ingress", Protocol: "tcp", PortRange: port, CIDR: c})
	}
	ui.Say("Creating a temporary security group that allows SSH from Packer only...")
	err := withTimeout(ctx, cfg.CreateTimeout, "the temporary security group", func(ctx context.Context) error {
		acc, err := client.CreateSecurityGroup(ctx, pantechapi.NewIdempotencyKey(), "packer-"+cfg.InstanceName, rules)
		if err != nil {
			return err
		}
		s.groupID = acc.ResourceID
		return client.WaitOperation(ctx, acc.OperationID)
	})
	if err != nil {
		return halt(state, fmt.Errorf("creating the temporary security group: %w", err))
	}
	state.Put(stateSecurityGroupID, s.groupID)
	return multistep.ActionContinue
}

func (s *stepSecurityGroup) Cleanup(state multistep.StateBag) {
	if s.groupID == "" {
		return
	}
	client := getClient(state)
	id := s.groupID
	deleteResource(state, "security group", id, func(ctx context.Context, k string) (*pantechapi.Accepted, error) {
		return client.DeleteSecurityGroup(ctx, k, id)
	})
	s.groupID = ""
}

// stepFirewallRule adds temporary rules to a subnet's firewall that allow SSH
// from the source ranges, when building in a subnet. It never opens a subnet
// to anywhere: without explicit ranges it adds nothing and says so.
type stepFirewallRule struct {
	ruleIDs []string
}

func (s *stepFirewallRule) Run(ctx context.Context, state multistep.StateBag) multistep.StepAction {
	cfg := getConfig(state)
	client := getClient(state)
	ui := getUI(state)

	if cfg.SubnetID == "" || cfg.SkipTemporaryFirewallRule || cfg.Comm.Type != "ssh" {
		return multistep.ActionContinue
	}
	if explicit, _ := state.Get(stateSourceExplicit).(bool); !explicit {
		ui.Say("No temporary_security_group_source_cidrs set: no temporary subnet firewall rule is added, so the subnet's firewall must already allow SSH from Packer.")
		return multistep.ActionContinue
	}
	cidrs := state.Get(stateSourceCIDRs).([]string) //nolint:forcetypeassert // set by stepSourceCIDRs

	ui.Say(fmt.Sprintf("Adding temporary SSH rules to subnet %s's firewall...", cfg.SubnetID))
	err := withTimeout(ctx, cfg.CreateTimeout, "the temporary subnet firewall rules", func(ctx context.Context) error {
		used, err := client.ListFirewallRuleNumbers(ctx, cfg.SubnetID)
		if err != nil {
			return err
		}
		next := 100
		for _, c := range cidrs {
			for used[next] {
				next++
			}
			if next > 9999 {
				return fmt.Errorf("the subnet's firewall has no free rule number")
			}
			used[next] = true
			acc, err := client.CreateFirewallRule(ctx, pantechapi.NewIdempotencyKey(), cfg.SubnetID, pantechapi.FirewallRule{
				Number: next, Direction: "ingress", Protocol: "tcp",
				PortStart: cfg.Comm.SSHPort, PortEnd: cfg.Comm.SSHPort, CIDR: c, Action: "allow",
			})
			if err != nil {
				return err
			}
			s.ruleIDs = append(s.ruleIDs, acc.ResourceID)
			if err := client.WaitOperation(ctx, acc.OperationID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return halt(state, fmt.Errorf("adding the temporary subnet firewall rule: %w", err))
	}
	return multistep.ActionContinue
}

func (s *stepFirewallRule) Cleanup(state multistep.StateBag) {
	client := getClient(state)
	for _, id := range s.ruleIDs {
		if id == "" {
			continue
		}
		deleteResource(state, "subnet firewall rule", id, func(ctx context.Context, k string) (*pantechapi.Accepted, error) {
			return client.DeleteFirewallRule(ctx, k, id)
		})
	}
	s.ruleIDs = nil
}

// stepPublicIP attaches a temporary static NAT public IP to a build server in
// a subnet, so Packer can reach it, and releases it at the end.
type stepPublicIP struct {
	ipID string
}

func (s *stepPublicIP) Run(ctx context.Context, state multistep.StateBag) multistep.StepAction {
	cfg := getConfig(state)
	client := getClient(state)
	ui := getUI(state)

	if cfg.SubnetID == "" || cfg.UsePrivateIP || cfg.Comm.Type != "ssh" {
		return multistep.ActionContinue
	}
	inst := state.Get(stateInstance).(*pantechapi.Instance) //nolint:forcetypeassert // set by stepCreateInstance
	networkID := cfg.NetworkID
	if networkID == "" {
		networkID = deref(inst.NetworkID)
	}

	ui.Say("Attaching a temporary public IP to the build server...")
	var address string
	err := withTimeout(ctx, cfg.CreateTimeout, "the temporary public IP", func(ctx context.Context) error {
		if networkID == "" {
			sub, err := client.GetSubnet(ctx, cfg.SubnetID)
			if err != nil {
				return err
			}
			networkID = sub.NetworkID
		}
		acc, err := client.AllocatePublicIP(ctx, pantechapi.NewIdempotencyKey(), networkID, inst.ID)
		if err != nil {
			return err
		}
		s.ipID = acc.ResourceID
		if err := client.WaitOperation(ctx, acc.OperationID); err != nil {
			return err
		}
		return client.Poll(ctx, func(ctx context.Context) (bool, error) {
			ip, err := client.GetPublicIP(ctx, s.ipID)
			if err != nil {
				return false, err
			}
			if ip.ObservedState == "failed" {
				return false, fmt.Errorf("the public IP %s failed", s.ipID)
			}
			address = deref(ip.Address)
			return address != "" && ip.InSync, nil
		})
	})
	if err != nil {
		return halt(state, fmt.Errorf("attaching a temporary public IP: %w", err))
	}
	ui.Say(fmt.Sprintf("Build server reachable at %s", address))
	state.Put(stateSSHHost, address)
	return multistep.ActionContinue
}

func (s *stepPublicIP) Cleanup(state multistep.StateBag) {
	if s.ipID == "" {
		return
	}
	client := getClient(state)
	id := s.ipID
	deleteResource(state, "public IP", id, func(ctx context.Context, k string) (*pantechapi.Accepted, error) {
		return client.ReleasePublicIP(ctx, k, id)
	})
	s.ipID = ""
}
