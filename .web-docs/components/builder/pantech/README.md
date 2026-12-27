# Pantech Builder

Type: `pantech`
Artifact BuilderId: `pantech.builder`

The `pantech` builder makes a [Pantech](https://pantechdynamics.com) custom image. It:

1. registers a temporary SSH key (or uses `ssh_key_id`);
2. creates a temporary security group that allows SSH only from Packer's address (standard servers), or a temporary
   subnet firewall rule and a temporary public IP (servers in a VPC subnet);
3. orders a temporary server from `image_slug` or `image_id`, with optional cloud-init `user_data`, and waits for it
   to run;
4. connects over SSH and runs your provisioners;
5. stops the server and saves its disk as a custom image named `image_name`, and waits for it to be available;
6. deletes the temporary server, public IP, firewall rule, security group and SSH key. Clean-up also runs when the
   build fails or is cancelled; a partially made image is deleted too.

The artifact is the image's id (`cimg_...`). Launch servers from it with `image_id`, in the region it was made in.

~> **Note:** Pantech custom images are Linux only, so the builder supports the `ssh` communicator (and `none`).
A build places a paid order for the temporary server; it is billed like any other server until the build deletes it.
Custom images must be enabled for your organization.

## Configuration Reference

### Required

<!-- Code generated from the comments of the AccessConfig struct in common/access_config.go; DO NOT EDIT MANUALLY -->

- `api_key` (string) - A Pantech API key (`PAN_...`). Defaults to the `PANTECH_API_KEY`
  environment variable, which keeps the key out of templates. Treat it as
  sensitive: declare the variable that holds it with `sensitive = true`.
  The key is never written to logs. Building an image needs a key with
  the **Read and write** scope; the data source needs only **Read only**.

<!-- End of code generated from the comments of the AccessConfig struct in common/access_config.go; -->


<!-- Code generated from the comments of the Config struct in builder/pantech/config.go; DO NOT EDIT MANUALLY -->

- `plan_slug` (string) - The plan (size) of the temporary build server, such as `starter`.
  List plans with `GET /public/v1/plans`. The plan's disk must hold the
  image you build: servers launched from the image need a plan at least
  as large.

<!-- End of code generated from the comments of the Config struct in builder/pantech/config.go; -->


One of `image_slug` or `image_id` is also required, and `ssh_username` (for example `ubuntu` on Ubuntu images).

### Optional

<!-- Code generated from the comments of the AccessConfig struct in common/access_config.go; DO NOT EDIT MANUALLY -->

- `api_url` (string) - The public API's base URL. Defaults to the `PANTECH_API_URL`
  environment variable, then to `https://api.pantechdynamics.com/public/v1`.
  It must use `https`; `http` is accepted only for `localhost`.

<!-- End of code generated from the comments of the AccessConfig struct in common/access_config.go; -->


<!-- Code generated from the comments of the Config struct in builder/pantech/config.go; DO NOT EDIT MANUALLY -->

- `image_slug` (string) - The catalogue image to start from, such as `ubuntu-24-04`. Set either
  `image_slug` or `image_id`.

- `image_id` (string) - An image id to start from instead of `image_slug`: a catalogue image's
  `img_...` id or one of your custom images (`cimg_...`), for example to
  layer a build on top of an earlier one. A custom image builds only in
  the region it was made in.

- `region` (string) - The region to build in, such as `af-abj`. Defaults to the platform's
  region. The custom image is made in the region the build server ran in.

- `subnet_id` (string) - Build inside one of your VPC subnets instead of on a standard server
  with its own public address. The server then has a private address
  only, so the builder attaches a temporary public IP to reach it over
  SSH (see `use_private_ip`).

- `network_id` (string) - The subnet's VPC. Optional with `subnet_id`; looked up when not set.

- `use_private_ip` (bool) - Connect to the build server's private address instead of attaching a
  temporary public IP. Only with `subnet_id`, and only when Packer runs
  somewhere that can reach the subnet (for example through
  `ssh_bastion_host`, or from a server in the same VPC).

- `security_group_id` (string) - An existing security group to attach to a standard build server. When
  not set, the builder creates a temporary group that allows SSH only
  from `temporary_security_group_source_cidrs`, and deletes it at the end.

- `temporary_security_group_source_cidrs` ([]string) - IPv4 ranges allowed to reach the build server's SSH port, such as
  `["203.0.113.10/32"]`. Used for the temporary security group and the
  temporary subnet firewall rule. Set this to the address Packer connects
  from: on a CI runner, its public egress address or range. For a
  standard server, set this or `source_ip_lookup_url`: with neither, the
  build refuses to start rather than open SSH to the whole internet
  (see `temporary_security_group_allow_any`). In a subnet, without it no
  temporary firewall rule is made.

- `source_ip_lookup_url` (string) - An HTTPS address that answers with the caller's public IPv4 address as
  plain text. When set (and `temporary_security_group_source_cidrs` is
  not), the builder asks it for Packer's public address and allows SSH
  from that address only. Redirects are not followed and the answer must
  be a single public IPv4 address.

- `temporary_security_group_allow_any` (bool) - Let the temporary security group allow SSH from any address
  (`0.0.0.0/0`) for the length of the build. Not recommended: a server
  with SSH open to the internet is found by automated scanners within
  minutes and gets password and exploit attempts for as long as it is
  up. Needed only when neither `temporary_security_group_source_cidrs`
  nor `source_ip_lookup_url` can be used, or to list `0.0.0.0/0` in
  `temporary_security_group_source_cidrs`. Defaults to `false`: without
  a source range the build refuses to start.

- `skip_temporary_security_group` (bool) - Do not create a temporary security group. The build server then uses
  `security_group_id`, or your organization's default group, which must
  allow SSH from Packer.

- `skip_temporary_firewall_rule` (bool) - Do not add a temporary rule to the subnet's firewall when building in
  a subnet. The subnet's firewall must then already allow SSH from Packer.

- `instance_name` (string) - The build server's name. Defaults to `packer-<timestamp>-<random>`.
  Lowercase letters, digits and hyphens, starting and ending with a
  letter or digit.

- `user_data` (string) - cloud-init user data for the build server's first boot: the text
  itself (not base64), at most 10 KiB, starting with `#cloud-config`,
  `#!`, `#cloud-boothook`, `## template: jinja` or
  `Content-Type: multipart/mixed`. Treated as sensitive: never logged.

- `user_data_file` (string) - A file to read `user_data` from. Not with `user_data`.

- `instance_tags` (map[string]string) - Tags (string keys and values) for the build server. The builder adds
  `managed-by = "packer"` unless you set that key.

- `agent_enabled` (bool) - Install the Pantech agent on the build server. Defaults to `false`.
  Servers launched from the image enrol their own agent identity.

- `ssh_key_id` (string) - Use an SSH key already registered in your organization instead of a
  temporary one. Needs `ssh_private_key_file` (or `ssh_agent_auth`)
  with the matching private key. Without it, the builder registers a
  temporary key for the build and removes it at the end.

- `image_name` (string) - The custom image's name, 1 to 64 characters. Defaults to
  `packer-{{timestamp}}`. Template functions are allowed.

- `skip_create_image` (bool) - Run the build and the provisioners but do not make an image. Useful to
  test a template. No artifact is produced.

- `create_timeout` (duration string | ex: "1h5m2s") - How long to wait for the build server's order to be provisioned and the
  server to be running. Defaults to `20m`.

- `stop_timeout` (duration string | ex: "1h5m2s") - How long to wait for the server to stop. Defaults to `15m` (a new
  server cannot be stopped during its first 5 minutes).

- `image_timeout` (duration string | ex: "1h5m2s") - How long to wait for the image to become available. Defaults to `60m`.

- `cleanup_timeout` (duration string | ex: "1h5m2s") - How long to keep trying to delete each temporary resource at the end
  of the build. Defaults to `15m`.

<!-- End of code generated from the comments of the Config struct in builder/pantech/config.go; -->


### Communicator

The builder connects over SSH. A temporary `ed25519` key is made for each build unless you set
`ssh_private_key_file` (its public key is registered for the build) or `ssh_key_id` with the matching private key.
Pantech images accept SSH keys only, so `ssh_password` is ignored. To remove the build key from the image, set
`ssh_clear_authorized_keys = true`.

<!-- Code generated from the comments of the SSH struct in communicator/config.go; DO NOT EDIT MANUALLY -->

- `ssh_host` (string) - The address to SSH to. This usually is automatically configured by the
  builder.

- `ssh_port` (int) - The port to connect to SSH. This defaults to `22`.

- `ssh_username` (string) - The username to connect to SSH with. Required if using SSH.

- `ssh_password` (string) - A plaintext password to use to authenticate with SSH.

- `ssh_ciphers` ([]string) - This overrides the value of ciphers supported by default by Golang.
  The default value is [
    "aes128-gcm@openssh.com",
    "chacha20-poly1305@openssh.com",
    "aes128-ctr", "aes192-ctr", "aes256-ctr",
  ]
  
  Valid options for ciphers include:
  "aes128-ctr", "aes192-ctr", "aes256-ctr", "aes128-gcm@openssh.com",
  "chacha20-poly1305@openssh.com",
  "arcfour256", "arcfour128", "arcfour", "aes128-cbc", "3des-cbc",

- `ssh_clear_authorized_keys` (bool) - If true, Packer will attempt to remove its temporary key from
  `~/.ssh/authorized_keys` and `/root/.ssh/authorized_keys`. This is a
  mostly cosmetic option, since Packer will delete the temporary private
  key from the host system regardless of whether this is set to true
  (unless the user has set the `-debug` flag). Defaults to "false";
  currently only works on guests with `sed` installed.

- `ssh_key_exchange_algorithms` ([]string) - If set, Packer will override the value of key exchange (kex) algorithms
  supported by default by Golang. Acceptable values include:
  "curve25519-sha256@libssh.org", "ecdh-sha2-nistp256",
  "ecdh-sha2-nistp384", "ecdh-sha2-nistp521",
  "diffie-hellman-group14-sha1", and "diffie-hellman-group1-sha1".

- `ssh_certificate_file` (string) - Path to user certificate used to authenticate with SSH.
  The `~` can be used in path and will be expanded to the
  home directory of current user.

- `ssh_pty` (bool) - If `true`, a PTY will be requested for the SSH connection. This defaults
  to `false`.

- `ssh_timeout` (duration string | ex: "1h5m2s") - The time to wait for SSH to become available. Packer uses this to
  determine when the machine has booted so this is usually quite long.
  Example value: `10m`.
  This defaults to `5m`, unless `ssh_handshake_attempts` is set.

- `ssh_disable_agent_forwarding` (bool) - If true, SSH agent forwarding will be disabled. Defaults to `false`.

- `ssh_handshake_attempts` (int) - The number of handshakes to attempt with SSH once it can connect.
  This defaults to `10`, unless a `ssh_timeout` is set.

- `ssh_bastion_host` (string) - A bastion host to use for the actual SSH connection.

- `ssh_bastion_port` (int) - The port of the bastion host. Defaults to `22`.

- `ssh_bastion_agent_auth` (bool) - If `true`, the local SSH agent will be used to authenticate with the
  bastion host. Defaults to `false`.

- `ssh_bastion_username` (string) - The username to connect to the bastion host.

- `ssh_bastion_password` (string) - The password to use to authenticate with the bastion host.

- `ssh_bastion_interactive` (bool) - If `true`, the keyboard-interactive used to authenticate with bastion host.

- `ssh_bastion_private_key_file` (string) - Path to a PEM encoded private key file to use to authenticate with the
  bastion host. The `~` can be used in path and will be expanded to the
  home directory of current user.

- `ssh_bastion_certificate_file` (string) - Path to user certificate used to authenticate with bastion host.
  The `~` can be used in path and will be expanded to the
  home directory of current user.

- `ssh_file_transfer_method` (string) - `scp` or `sftp` - How to transfer files, Secure copy (default) or SSH
  File Transfer Protocol.
  
  **NOTE**: Guests using Windows with Win32-OpenSSH v9.1.0.0p1-Beta, scp
  (the default protocol for copying data) returns a a non-zero error code since the MOTW
  cannot be set, which cause any file transfer to fail. As a workaround you can override the transfer protocol
  with SFTP instead `ssh_file_transfer_method = "sftp"`.

- `ssh_proxy_host` (string) - A SOCKS proxy host to use for SSH connection

- `ssh_proxy_port` (int) - A port of the SOCKS proxy. Defaults to `1080`.

- `ssh_proxy_username` (string) - The optional username to authenticate with the proxy server.

- `ssh_proxy_password` (string) - The optional password to use to authenticate with the proxy server.

- `ssh_keep_alive_interval` (duration string | ex: "1h5m2s") - How often to send "keep alive" messages to the server. Set to a negative
  value (`-1s`) to disable. Example value: `10s`. Defaults to `5s`.

- `ssh_read_write_timeout` (duration string | ex: "1h5m2s") - The amount of time to wait for a remote command to end. This might be
  useful if, for example, packer hangs on a connection after a reboot.
  Example: `5m`. Disabled by default.

- `ssh_remote_tunnels` ([]string) - Remote tunnels forward a port from your local machine to the instance.
  Format: ["REMOTE_PORT:LOCAL_HOST:LOCAL_PORT"]
  Example: "9090:localhost:80" forwards localhost:9090 on your machine to port 80 on the instance.

- `ssh_local_tunnels` ([]string) - Local tunnels forward a port from the instance to your local machine.
  Format: ["LOCAL_PORT:REMOTE_HOST:REMOTE_PORT"]
  Example: "8080:localhost:3000" allows the instance to access your local machine’s port 3000 via localhost:8080.

<!-- End of code generated from the comments of the SSH struct in communicator/config.go; -->


## Network access during the build

Packer must reach the build server's SSH port while it runs your provisioners.

### Why the builder refuses SSH open to everyone

A server whose SSH port is open to the whole internet (`0.0.0.0/0`) is found by automated scanners within minutes of
starting, and from then on it receives a steady stream of login and exploit attempts for as long as it is up. The
build key is unique to the build and password login is off, but an image build can take a long time, and whatever is
installed on the server while it builds ends up in your image. The safe default is to let only the machine that runs
Packer connect.

So for a **standard server** (no `subnet_id`), the builder creates a temporary security group that allows SSH only from
the addresses you name, and deletes it when the build ends. If you name none, the build **refuses to start**, before
anything is created or charged, with this error:

```text
refusing to open SSH on the build server to the whole internet: neither temporary_security_group_source_cidrs nor
source_ip_lookup_url is set. Fix it with one of these, safest first: ...
```

The same refusal applies if `temporary_security_group_source_cidrs` lists `0.0.0.0/0`. Nothing is refused when the
builder opens nothing itself: with `security_group_id` (your own group), `skip_temporary_security_group`, or
`communicator = "none"`, the group you use must already allow SSH from Packer.

### How to fix it (safest first)

**1. Name the address Packer connects from (recommended).** Use your public IPv4 address as a `/32`:

```hcl
variable "my_ip" {
  type        = string
  description = "The public IPv4 address Packer connects from."
}

source "pantech" "web" {
  # ...
  temporary_security_group_source_cidrs = ["${var.my_ip}/32"]
}
```

```sh
$ packer build -var "my_ip=203.0.113.10" .
```

On a CI runner, use the runner's public egress address or range. Hosted runners usually publish theirs; self-hosted
runners behind a NAT gateway leave from the gateway's address. Pass it in from the pipeline so it is never hard-coded:

```hcl
variable "runner_cidrs" {
  type        = list(string)
  description = "Public IPv4 ranges the CI runner connects from, such as [\"198.51.100.0/28\"]."
}

source "pantech" "web" {
  # ...
  temporary_security_group_source_cidrs = var.runner_cidrs
}
```

```sh
$ packer build -var 'runner_cidrs=["198.51.100.0/28"]' .
```

Up to 10 IPv4 ranges are accepted. Ranges must not have host bits set (`203.0.113.0/24`, not `203.0.113.10/24`).

**2. Let the builder look up your address.** Set `source_ip_lookup_url` to any HTTPS endpoint you trust that answers
a `GET` with your public IPv4 address as plain text (for example, a small endpoint on your own infrastructure). At the
start of the build the builder asks it for Packer's address and allows SSH from that one address (`/32`) only:

```hcl
source "pantech" "web" {
  # ...
  source_ip_lookup_url = "https://ip.example.com/"
}
```

The answer must be a single public IPv4 address; private, loopback, link-local and IPv6 answers, redirects and non-HTTPS URLs are
refused, and the lookup times out after 15 seconds. Use this only where Packer's outbound address is the one the
build server will see (it is not, for example, behind a proxy that sends requests out from several addresses).

**3. Allow SSH from anywhere (not recommended).** Only if neither of the above is possible, opt in explicitly:

```hcl
source "pantech" "web" {
  # ...
  # Not recommended: the build server can be reached, and attacked, from any address while it builds.
  temporary_security_group_allow_any = true
}
```

Packer then prints a warning on every build. Prefer option 1 or 2, or bring your own group with `security_group_id`.

### Builds in a VPC subnet

With `subnet_id`, the builder adds a temporary allow rule for SSH from `temporary_security_group_source_cidrs` to the
subnet's firewall, using the lowest free rule number so it is evaluated first, and attaches a temporary public IP. It
never opens a subnet to `0.0.0.0/0`: without explicit ranges no rule is added, and the subnet's firewall must already
allow SSH from Packer. With `use_private_ip`, Packer connects to the private address (from inside the VPC, or through
`ssh_bastion_host`).

## Before you save an image

The image keeps everything on the disk. Remove secrets, shell history, SSH host keys and the machine id at the end of
the build so every server launched from the image gets its own:

```hcl
provisioner "shell" {
  inline = [
    "sudo cloud-init clean --logs --seed",
    "sudo rm -f /etc/ssh/ssh_host_*",
    "sudo truncate -s 0 /etc/machine-id",
    "rm -f ~/.bash_history",
  ]
}
```

A server launched from a custom image gets a fresh Pantech agent identity on its first boot.

## Basic example

```hcl
packer {
  required_plugins {
    pantech = {
      version = ">= 0.1.0"
      source  = "github.com/Pantech-Dynamics/pantech"
    }
  }
}

variable "my_ip" {
  type        = string
  description = "The public IPv4 address Packer connects from."
}

source "pantech" "web" {
  plan_slug    = "starter"
  image_slug   = "ubuntu-24-04"
  region       = "af-abj"
  ssh_username = "ubuntu"
  image_name   = "web-${formatdate("YYYYMMDD-hhmm", timestamp())}"

  temporary_security_group_source_cidrs = ["${var.my_ip}/32"]
  ssh_clear_authorized_keys             = true

  user_data = <<-EOT
    #cloud-config
    package_update: true
  EOT
}

build {
  sources = ["source.pantech.web"]

  provisioner "shell" {
    inline = [
      "sudo apt-get install -y nginx",
      "sudo systemctl enable nginx",
    ]
  }
}
```

Run it with your key in the environment:

```sh
$ export PANTECH_API_KEY=PAN_...
$ packer init .
$ packer build -var "my_ip=203.0.113.10" .
```

## Artifact

The artifact's id is the image id. Its `generated_data` holds `InstanceID`, `InstanceName`, `SourceImage`,
`SourceImageID`, `Region` and `Zone`, which you can use in post-processors:

```hcl
post-processor "manifest" {
  output = "manifest.json"
}
```

The artifact also carries HCP Packer registry metadata (provider `pantech`, the image id, the zone as the region,
and the source image id).
