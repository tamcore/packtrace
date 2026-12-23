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

`go test ./internal/battery -run xxx -fuzz FuzzNative -fuzztime 1m -fuzzminimizetime 10x` tests the decoder for `.brc` files with random input. The tests build such files with `internal/brctest`. Never commit a recording.

See [AGENTS.md](../AGENTS.md) for conventions and the [issue tracker](https://github.com/tamcore/packtrace/issues) for planned work. Tags matching `v*` rerun CI before publishing Linux and macOS binaries, checksums, a multi-architecture GHCR image and then the Helm chart. Snapshots and pull requests publish nothing. Keep the GHCR package private. Dependency notices are assembled during the build.
