# Contributing

Thanks for helping improve the Pantech Packer plugin.

## Requirements

- Go (the version in `go.mod`)
- Packer 1.10 or later, to try the plugin
- `golangci-lint` and `govulncheck` for the checks below

## Build and install a development copy

```sh
make dev        # builds packer-plugin-pantech and installs it with `packer plugins install --path`
```

## Checks to run before opening a pull request

```sh
make test       # unit tests against an in-memory fake of the Pantech API (no account needed)
make lint
make vulncheck
make generate   # regenerates the HCL2 specs and docs; commit the result
make plugin-check
make validate-example
```

## Code and docs

- Configuration structs are documented in their Go comments. `make generate` turns those comments into
  `docs-partials/` and the integration docs in `.web-docs/`. Edit the comments and `docs/`, never the generated files.
- Every step that creates something must delete it in its `Cleanup`, which also runs when a build fails or is
  cancelled. Add a test that injects a failure after the new step and checks nothing is left behind.
- Never log or print the API key, user data or private keys. Add new sensitive settings to Packer's log filter.
- Keep new dependencies to a minimum and explain any new one in the pull request.

## Acceptance tests

Acceptance tests create real, billed resources. Run them only with a key for a test organization:

```sh
PANTECH_API_KEY=PAN_... make testacc
```

## Releases

Maintainers release by pushing a `vX.Y.Z` tag. The release workflow builds the binaries in the layout `packer init`
expects, signs the checksums and publishes a draft release for review.
