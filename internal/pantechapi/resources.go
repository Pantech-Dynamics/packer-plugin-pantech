package pantechapi

import (
	"context"
	"net/http"
	"net/url"
)

// Accepted is the 202 body of an asynchronous change.
type Accepted struct {
	OperationID string `json:"operation_id"`
	ResourceID  string `json:"resource_id"`
	Status      string `json:"status"`
}

// Failure is a stable failure code and a readable reason.
type Failure struct {
	Code   string `json:"code"`
	Reason string `json:"reason"`
}

// Operation is an asynchronous change.
type Operation struct {
	ID           string   `json:"id"`
	ResourceType string   `json:"resource_type"`
	ResourceID   string   `json:"resource_id"`
	Kind         string   `json:"kind"`
	Status       string   `json:"status"`
	Failure      *Failure `json:"failure"`
}

// Operation statuses.
const (
	OperationSucceeded = "succeeded"
	OperationFailed    = "failed"
)

// GetOperation reads an operation.
func (c *Client) GetOperation(ctx context.Context, id string) (*Operation, error) {
	var op Operation
	err := c.do(ctx, request{method: http.MethodGet, path: "/operations/" + url.PathEscape(id)}, &op)
	return &op, err
}

// SSHKey is a registered SSH public key.
type SSHKey struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	PublicKey   string `json:"public_key"`
}

// CreateSSHKey registers a public key.
func (c *Client) CreateSSHKey(ctx context.Context, idemKey, name, publicKey string) (*SSHKey, error) {
	var k SSHKey
	err := c.do(ctx, request{
		method: http.MethodPost, path: "/ssh-keys", idempotencyKey: idemKey,
		body: map[string]string{"name": name, "public_key": publicKey},
	}, &k)
	return &k, err
}

// ListSSHKeys lists every registered key, following pagination.
func (c *Client) ListSSHKeys(ctx context.Context) ([]SSHKey, error) {
	var all []SSHKey
	cursor := ""
	for page := 0; page < 100; page++ {
		q := url.Values{"limit": {"100"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var resp struct {
			Data       []SSHKey `json:"data"`
			NextCursor *string  `json:"next_cursor"`
		}
		if err := c.do(ctx, request{method: http.MethodGet, path: "/ssh-keys", query: q}, &resp); err != nil {
			return nil, err
		}
		all = append(all, resp.Data...)
		if resp.NextCursor == nil || *resp.NextCursor == "" {
			break
		}
		cursor = *resp.NextCursor
	}
	return all, nil
}

// DeleteSSHKey removes a key.
func (c *Client) DeleteSSHKey(ctx context.Context, idemKey, id string) error {
	return c.do(ctx, request{method: http.MethodDelete, path: "/ssh-keys/" + url.PathEscape(id), idempotencyKey: idemKey}, nil)
}

// SecurityGroupRule is one rule of a security group.
type SecurityGroupRule struct {
	Direction string `json:"direction"`
	Protocol  string `json:"protocol"`
	PortRange string `json:"port_range,omitempty"`
	CIDR      string `json:"cidr"`
}

// CreateSecurityGroup creates a security group.
func (c *Client) CreateSecurityGroup(ctx context.Context, idemKey, name string, rules []SecurityGroupRule) (*Accepted, error) {
	var a Accepted
	err := c.do(ctx, request{
		method: http.MethodPost, path: "/security-groups", idempotencyKey: idemKey,
		body: map[string]any{"name": name, "rules": rules},
	}, &a)
	return &a, err
}

// DeleteSecurityGroup deletes a security group.
func (c *Client) DeleteSecurityGroup(ctx context.Context, idemKey, id string) (*Accepted, error) {
	var a Accepted
	err := c.do(ctx, request{method: http.MethodDelete, path: "/security-groups/" + url.PathEscape(id), idempotencyKey: idemKey}, &a)
	return &a, err
}

// Subnet is a VPC subnet.
type Subnet struct {
	ID        string `json:"id"`
	NetworkID string `json:"network_id"`
	Name      string `json:"name"`
	CIDR      string `json:"cidr"`
	Region    string `json:"region"`
	Zone      string `json:"zone"`
}

// GetSubnet reads a subnet.
func (c *Client) GetSubnet(ctx context.Context, id string) (*Subnet, error) {
	var s Subnet
	err := c.do(ctx, request{method: http.MethodGet, path: "/subnets/" + url.PathEscape(id)}, &s)
	return &s, err
}

// FirewallRule is one subnet firewall rule.
type FirewallRule struct {
	ID        string `json:"id,omitempty"`
	Number    int    `json:"number"`
	Direction string `json:"direction,omitempty"`
	Protocol  string `json:"protocol"`
	PortStart int    `json:"port_start,omitempty"`
	PortEnd   int    `json:"port_end,omitempty"`
	CIDR      string `json:"cidr"`
	Action    string `json:"action,omitempty"`
}

// ListFirewallRuleNumbers returns the rule numbers in use on a subnet,
// including the platform's own rules.
func (c *Client) ListFirewallRuleNumbers(ctx context.Context, subnetID string) (map[int]bool, error) {
	used := map[int]bool{}
	cursor := ""
	for page := 0; page < 100; page++ {
		q := url.Values{}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var resp struct {
			Data        []FirewallRule `json:"data"`
			SystemRules []FirewallRule `json:"system_rules"`
			NextCursor  *string        `json:"next_cursor"`
		}
		if err := c.do(ctx, request{method: http.MethodGet, path: "/subnets/" + url.PathEscape(subnetID) + "/firewall-rules", query: q}, &resp); err != nil {
			return nil, err
		}
		for _, r := range resp.Data {
			used[r.Number] = true
		}
		for _, r := range resp.SystemRules {
			used[r.Number] = true
		}
		if resp.NextCursor == nil || *resp.NextCursor == "" {
			break
		}
		cursor = *resp.NextCursor
	}
	return used, nil
}

// CreateFirewallRule adds a rule to a subnet's firewall.
func (c *Client) CreateFirewallRule(ctx context.Context, idemKey, subnetID string, r FirewallRule) (*Accepted, error) {
	var a Accepted
	err := c.do(ctx, request{
		method: http.MethodPost, path: "/subnets/" + url.PathEscape(subnetID) + "/firewall-rules",
		idempotencyKey: idemKey, body: r,
	}, &a)
	return &a, err
}

// DeleteFirewallRule removes a subnet firewall rule.
func (c *Client) DeleteFirewallRule(ctx context.Context, idemKey, id string) (*Accepted, error) {
	var a Accepted
	err := c.do(ctx, request{method: http.MethodDelete, path: "/firewall-rules/" + url.PathEscape(id), idempotencyKey: idemKey}, &a)
	return &a, err
}

// CreateInstanceRequest is the body of POST /instances.
type CreateInstanceRequest struct {
	Name            string            `json:"name"`
	PlanSlug        string            `json:"plan_slug"`
	ImageSlug       string            `json:"image_slug,omitempty"`
	ImageID         string            `json:"image_id,omitempty"`
	UserData        string            `json:"user_data,omitempty"`
	SSHKeyID        string            `json:"ssh_key_id,omitempty"`
	Region          string            `json:"region,omitempty"`
	SubnetID        string            `json:"subnet_id,omitempty"`
	NetworkID       string            `json:"network_id,omitempty"`
	SecurityGroupID string            `json:"security_group_id,omitempty"`
	Tags            map[string]string `json:"tags,omitempty"`
	AgentEnabled    bool              `json:"agent_enabled"`
}

// InstanceOrder is the paid order behind a new instance.
type InstanceOrder struct {
	ID          string  `json:"id"`
	InstanceID  string  `json:"instance_id"`
	Status      string  `json:"status"`
	OperationID *string `json:"operation_id"`
	FailureCode *string `json:"failure_code"`
	AmountMinor int64   `json:"amount_minor"`
	Currency    string  `json:"currency"`
}

// Instance order statuses.
const (
	OrderProvisioned   = "provisioned"
	OrderPaymentFailed = "payment_failed"
	OrderFailed        = "failed"
)

// CreateInstance orders an instance.
func (c *Client) CreateInstance(ctx context.Context, idemKey string, r *CreateInstanceRequest) (*InstanceOrder, error) {
	// The 202 body is the order, with its id named "order_id".
	var resp struct {
		InstanceOrder
		OrderID string `json:"order_id"`
	}
	err := c.do(ctx, request{method: http.MethodPost, path: "/instances", idempotencyKey: idemKey, body: r}, &resp)
	o := resp.InstanceOrder
	if o.ID == "" {
		o.ID = resp.OrderID
	}
	return &o, err
}

// GetInstanceOrder reads an instance order.
func (c *Client) GetInstanceOrder(ctx context.Context, id string) (*InstanceOrder, error) {
	var o InstanceOrder
	err := c.do(ctx, request{method: http.MethodGet, path: "/instance-orders/" + url.PathEscape(id)}, &o)
	return &o, err
}

// Instance is a server.
type Instance struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	PlanSlug        *string           `json:"plan_slug"`
	ImageID         string            `json:"image_id"`
	ImageSlug       *string           `json:"image_slug"`
	OSFamily        string            `json:"os_family"`
	Region          *string           `json:"region"`
	Zone            *string           `json:"zone"`
	NetworkID       *string           `json:"network_id"`
	SubnetID        *string           `json:"subnet_id"`
	SecurityGroupID *string           `json:"security_group_id"`
	PublicIPv4      *string           `json:"public_ipv4"`
	PrivateIPv4     *string           `json:"private_ipv4"`
	DesiredState    string            `json:"desired_state"`
	ObservedState   string            `json:"observed_state"`
	Tags            map[string]string `json:"tags"`
	Failure         *Failure          `json:"failure"`
	CustomImageID   *string           `json:"custom_image_id"`
}

// GetInstance reads an instance.
func (c *Client) GetInstance(ctx context.Context, id string) (*Instance, error) {
	var i Instance
	err := c.do(ctx, request{method: http.MethodGet, path: "/instances/" + url.PathEscape(id)}, &i)
	return &i, err
}

// StopInstance shuts an instance down.
func (c *Client) StopInstance(ctx context.Context, idemKey, id string) (*Accepted, error) {
	var a Accepted
	err := c.do(ctx, request{method: http.MethodPost, path: "/instances/" + url.PathEscape(id) + "/stop", idempotencyKey: idemKey}, &a)
	return &a, err
}

// DeleteInstance deletes an instance and its root disk.
func (c *Client) DeleteInstance(ctx context.Context, idemKey, id string) (*Accepted, error) {
	var a Accepted
	err := c.do(ctx, request{method: http.MethodDelete, path: "/instances/" + url.PathEscape(id), idempotencyKey: idemKey}, &a)
	return &a, err
}

// PublicIP is a VPC public IPv4 address.
type PublicIP struct {
	ID            string  `json:"id"`
	NetworkID     string  `json:"network_id"`
	Purpose       string  `json:"purpose"`
	Address       *string `json:"address"`
	InstanceID    *string `json:"instance_id"`
	ObservedState string  `json:"observed_state"`
	InSync        bool    `json:"in_sync"`
}

// AllocatePublicIP allocates a static NAT address for an instance.
func (c *Client) AllocatePublicIP(ctx context.Context, idemKey, networkID, instanceID string) (*Accepted, error) {
	var a Accepted
	err := c.do(ctx, request{
		method: http.MethodPost, path: "/public-ips", idempotencyKey: idemKey,
		body: map[string]string{"network_id": networkID, "purpose": "static_nat", "instance_id": instanceID},
	}, &a)
	return &a, err
}

// GetPublicIP reads a public IP.
func (c *Client) GetPublicIP(ctx context.Context, id string) (*PublicIP, error) {
	var p PublicIP
	err := c.do(ctx, request{method: http.MethodGet, path: "/public-ips/" + url.PathEscape(id)}, &p)
	return &p, err
}

// ReleasePublicIP releases a public IP.
func (c *Client) ReleasePublicIP(ctx context.Context, idemKey, id string) (*Accepted, error) {
	var a Accepted
	err := c.do(ctx, request{method: http.MethodDelete, path: "/public-ips/" + url.PathEscape(id), idempotencyKey: idemKey}, &a)
	return &a, err
}

// Image is a catalogue image or one of the organization's custom images.
type Image struct {
	ID               string   `json:"id"`
	Slug             string   `json:"slug"`
	Name             string   `json:"name"`
	Version          string   `json:"version"`
	Zones            []string `json:"zones"`
	OSFamily         string   `json:"os_family"`
	Visibility       string   `json:"visibility"`
	Owner            *string  `json:"owner"`
	Status           *string  `json:"status"`
	SizeBytes        *int64   `json:"size_bytes"`
	MinDiskGB        *int64   `json:"min_disk_gb"`
	SourceInstanceID *string  `json:"source_instance_id"`
	SourceSnapshotID *string  `json:"source_snapshot_id"`
	SourceImageID    *string  `json:"source_image_id"`
	CreatedAt        *string  `json:"created_at"`
}

// Custom image statuses.
const (
	ImageCreating  = "creating"
	ImageAvailable = "available"
	ImageFailed    = "failed"
)

// ImageSource is where a custom image is made from.
type ImageSource struct {
	InstanceID string `json:"instance_id,omitempty"`
	SnapshotID string `json:"snapshot_id,omitempty"`
}

// CreateImage makes a custom image.
func (c *Client) CreateImage(ctx context.Context, idemKey, name string, src ImageSource) (*Accepted, error) {
	var a Accepted
	err := c.do(ctx, request{
		method: http.MethodPost, path: "/images", idempotencyKey: idemKey,
		body: map[string]any{"name": name, "source": src},
	}, &a)
	return &a, err
}

// GetImage reads an image.
func (c *Client) GetImage(ctx context.Context, id string) (*Image, error) {
	var i Image
	err := c.do(ctx, request{method: http.MethodGet, path: "/images/" + url.PathEscape(id)}, &i)
	return &i, err
}

// ListImages lists images. visibility is all, public or private.
func (c *Client) ListImages(ctx context.Context, visibility string) ([]Image, error) {
	var all []Image
	cursor := ""
	for page := 0; page < 100; page++ {
		q := url.Values{}
		if visibility != "" {
			q.Set("visibility", visibility)
		}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var resp struct {
			Data       []Image `json:"data"`
			NextCursor *string `json:"next_cursor"`
		}
		if err := c.do(ctx, request{method: http.MethodGet, path: "/images", query: q}, &resp); err != nil {
			return nil, err
		}
		all = append(all, resp.Data...)
		if resp.NextCursor == nil || *resp.NextCursor == "" {
			break
		}
		cursor = *resp.NextCursor
	}
	return all, nil
}

// DeleteImage deletes a custom image.
func (c *Client) DeleteImage(ctx context.Context, idemKey, id string) (*Accepted, error) {
	var a Accepted
	err := c.do(ctx, request{method: http.MethodDelete, path: "/images/" + url.PathEscape(id), idempotencyKey: idemKey}, &a)
	return &a, err
}
