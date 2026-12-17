# Contributing to Agent Overseer

## Propose a change

1. Create a branch from `main` and open a pull request targeting `main`. If
   you lack write access, work from a fork.
2. Keep the pull request focused. Describe the behavior you changed, how you
   verified it, and any effect on configuration or supported platforms.
3. Add a regression test for behavior changes when existing tests do not cover
   them. Update `README.md` and `config.example.toml` when their examples need
   to reflect the change.
4. Address review feedback and resolve failing CI checks before merging.

## Verify locally

Use the Go version in `go.mod` or newer. The race detector needs a supported
platform and a C compiler. Install the golangci-lint version pinned in
`.github/workflows/ci.yml` to reproduce the lint check.

```sh
make fmt
make lint
make vet
make race
go mod verify
go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
```

Use synthetic transcripts and databases in tests. Keep credentials, logs, and
private configuration out of commits, issues, and pull requests. Report
suspected vulnerabilities privately to a maintainer.

## Publish a release

Maintainers publish from `main` using the **Release** workflow in GitHub
Actions. Choose `patch` for fixes, `minor` for backward-compatible features,
or `major` for breaking changes. The workflow runs CI, builds the six platform
archives, and publishes them with a checksum file and generated notes.
