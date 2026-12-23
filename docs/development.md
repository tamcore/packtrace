# Development

```sh
pre-commit install
go test -race ./...
go vet ./...
golangci-lint run
goreleaser check
goreleaser release --snapshot --clean --skip=publish,docker,sign
helm lint --strict charts/packtrace
helm unittest charts/packtrace
```

See [AGENTS.md](../AGENTS.md) for conventions and the [issue tracker](https://github.com/tamcore/packtrace/issues) for planned work. Tags matching `v*` rerun CI before publishing Linux and macOS binaries, checksums, a multi-architecture GHCR image and then the Helm chart. Snapshots and pull requests publish nothing. Keep the GHCR package private. Dependency notices are assembled during the build.
