# Changelog

All notable changes to this plugin are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the plugin uses
[semantic versioning](https://semver.org/).

## 0.1.0 (unreleased)

### Added

- `pantech` builder: makes a custom image from a temporary server started from a catalogue image (`image_slug`) or
  another image (`image_id`), with optional cloud-init `user_data`, tags, a VPC subnet and the Pantech agent. It
  registers a temporary SSH key, allows SSH only from Packer's address (a temporary security group, or a temporary
  subnet firewall rule and public IP), runs provisioners over SSH, stops the server, saves the image and deletes
  every temporary resource, also when a build fails or is cancelled.
- Artifacts carry the image id, generated data for post-processors and HCP Packer registry metadata.
- `pantech-image` data source: looks up an image by id, name or slug.
- `temporary_security_group_allow_any` (default `false`): a standard server's build now refuses to start when
  neither `temporary_security_group_source_cidrs` nor `source_ip_lookup_url` is set (or the ranges list
  `0.0.0.0/0`), instead of opening SSH to the whole internet with a warning. The error says how to fix it. Set
  `temporary_security_group_allow_any = true` to allow SSH from anywhere anyway (not recommended).
- API client: retries on rate limits and server errors (honouring `Retry-After`), sends an `Idempotency-Key` on every
  write, never follows redirects, requires HTTPS and TLS 1.2+, and never logs the API key or user data.
