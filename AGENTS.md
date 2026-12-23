# Working on Packtrace

Keep main packages thin. Put domain logic under internal/battery, SQLite and forward-only migrations in internal/store, routes in internal/server, templates and CSS in internal/ui, and A4 rendering in internal/report. Use the standard library unless a dependency clearly earns its place. The two direct modules provide pure-Go SQLite and offline PDF generation.

- Plan nontrivial changes. Start with a failing test, implement the behavior, and refactor. Use conventional commits. Keep files under 400 lines, functions under 50 lines and cyclomatic complexity at most 15.
- Run pre-commit install. Before pushing run gofmt, go fix -diff ./..., go mod tidy -diff, go vet ./..., golangci-lint run and go test -race ./.... Run actionlint and goreleaser check for delivery changes.
- Use only synthetic fixtures. Never commit real exports, VINs, coordinates, measurements from an owner, generated databases or secrets. Do not log request bodies, raw file names, vehicle keys, credentials or session tokens. Serve same-origin assets.
- Isolate every history query and report load by vehicle. Store source bytes exactly once per upload in the same transaction as the original result. Recalculation must not overwrite those artifacts. Test access across VINs sharing a suffix.
- Keep measured output, estimates and vehicle-reported values separate. Invalid data must never silently become zero. Explain limits in both PDF and HTML and update the README with behavior changes.
- Open a focused PR linked to the issue. Describe test evidence and migration or deployment impacts.
