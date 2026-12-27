# Security policy

## Reporting a vulnerability

Please report security vulnerabilities privately by email to
[info@pantechdynamics.com](mailto:info@pantechdynamics.com). **Do not open a public GitHub issue, discussion or pull
request** for a suspected vulnerability.

Include the plugin version, your Packer version, a description of the issue and its impact, and steps or a minimal
template to reproduce it. We will acknowledge your report within three business days, keep you informed while we work
on a fix, and credit you in the release notes if you would like. Please give us a reasonable amount of time to release
a fix before any public disclosure.

Never include real API keys or customer data in a report. If a key may have been exposed, revoke it in the Pantech
console straight away.

## Supported versions

Security fixes are made in the latest release.

## How the plugin handles your data

- **API key.** Read from `PANTECH_API_KEY` or `api_key`. It is sent only to the configured API over HTTPS
  (TLS 1.2 or later, certificates always verified), only in the `Authorization` header, and redirects are never
  followed. It is registered with Packer's log filter and never written to logs or error messages. Use a key made
  for Packer alone, with an expiry, so it can be revoked without affecting anything else.
- **User data.** `user_data` often holds secrets. It is sent only in the request that creates the build server and
  is never logged or printed.
- **SSH keys.** Each build makes a new `ed25519` key pair in memory. Only the public key is sent to the API; it is
  removed from your account at the end of the build. The private key is never written to disk unless you run Packer
  with `-debug`. Set `ssh_clear_authorized_keys = true` to remove the build key from the image.
- **Network exposure.** Standard build servers get a temporary security group that allows SSH from
  `temporary_security_group_source_cidrs`, or from the one address `source_ip_lookup_url` returns, only. With neither,
  the build refuses to start rather than open SSH to the whole internet; that needs an explicit
  `temporary_security_group_allow_any = true`, which is not recommended. Builds in a VPC subnet never open the subnet
  to `0.0.0.0/0`.
- **Clean-up.** Temporary servers, public IPs, firewall rules, security groups and SSH keys are deleted when the build
  ends, fails or is cancelled. If a delete fails, Packer prints the resource id so you can remove it.
- **Images.** An image keeps everything on the build server's disk. Remove secrets, SSH host keys and the machine id
  before the image is saved (see the builder documentation).

## Verifying releases

Every release publishes a `SHA256SUMS` file signed with the Pantech release key. `packer init` verifies the checksums.
