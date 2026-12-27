# Packer plugin for Pantech

Build [Pantech](https://pantechdynamics.com) custom images with [Packer](https://www.packer.io). The plugin starts a
temporary server from a catalogue image (or one of your own images), runs your provisioners over SSH, saves the
server's disk as a private image and deletes everything temporary. Launch as many servers as you like from the image
with `image_id`.

- `pantech` builder: makes a custom image.
- `pantech-image` data source: looks up an image by id, name or slug.

Documentation: [docs/](docs) (also published at docs.pantechdynamics.com/packer).

## Requirements

- Packer 1.10 or later.
- A Pantech API key with the **Read and write** scope, and custom images enabled for your organization.
- Linux images. Builds connect over SSH; Windows images are not supported.

## Install

```hcl
packer {
  required_plugins {
    pantech = {
      version = ">= 0.1.0"
      source  = "github.com/Pantech-Dynamics/pantech"
    }
  }
}
```

```sh
packer init .
```

## Quick start

```hcl
source "pantech" "web" {
  plan_slug    = "starter"
  image_slug   = "ubuntu-24-04"
  ssh_username = "ubuntu"
  image_name   = "web-${formatdate("YYYYMMDD-hhmm", timestamp())}"

  # Allow SSH to the build server from your address only. Required: without
  # it (or source_ip_lookup_url) the build refuses to open SSH to everyone.
  temporary_security_group_source_cidrs = ["203.0.113.10/32"]
}

build {
  sources = ["source.pantech.web"]

  provisioner "shell" {
    inline = ["sudo apt-get update", "sudo apt-get install -y nginx"]
  }
}
```

```sh
export PANTECH_API_KEY=PAN_...
packer build .
```

A complete template is in [example/](example).

## What a build does

1. Registers a temporary `ed25519` SSH key (or uses `ssh_key_id`).
2. Creates a temporary security group allowing SSH from your address only (or, in a VPC subnet, a temporary firewall
   rule and a temporary public IP).
3. Orders the build server, with optional cloud-init `user_data`, and waits for it to run.
4. Runs your provisioners over SSH.
5. Stops the server and saves the custom image.
6. Deletes the server, public IP, firewall rule, security group and SSH key, also when the build fails or is
   cancelled. A partially made image is deleted too.

A build places a paid order for the temporary server, billed like any other server until the build deletes it. Images
are billed per GiB-month of stored size.

## Security

The API key and user data are never logged. Requests use HTTPS with TLS 1.2 or later, never follow redirects, and
send an `Idempotency-Key` on every write so a retried request never creates a second server. See
[SECURITY.md](SECURITY.md) for details and how to report a vulnerability.

## Development

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[Mozilla Public License 2.0](LICENSE).
