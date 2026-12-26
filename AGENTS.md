# Working on Packtrace

Keep main packages thin. Put domain logic under internal/battery, SQLite, PostgreSQL and forward-only migrations for both in internal/store, routes in internal/server, templates and CSS in internal/ui, and A4 rendering in internal/report. Use the standard library unless a dependency clearly earns its place. The direct modules provide pure-Go SQLite, the pure-Go PostgreSQL driver, Argon2id, the check of passkeys (WebAuthn) and offline PDF generation.

- Plan nontrivial changes. Start with a failing test, implement the behavior, and refactor. Use conventional commits. Keep files under 400 lines, functions under 50 lines and cyclomatic complexity at most 15.
- Run pre-commit install. Before pushing run gofmt, go fix -diff ./..., go mod tidy -diff, go vet ./..., golangci-lint run and go test -race ./.... Run actionlint and goreleaser check for delivery changes.
- Use only synthetic fixtures. Never commit real exports, VINs, coordinates, measurements from an owner, generated databases or secrets. Do not log request bodies, raw file names, credentials or session tokens. Serve same-origin assets.
- Isolate every history query and report load by vehicle. Store source bytes exactly once per upload in the same transaction as the original result. Recalculation must not overwrite those artifacts. Test access across VINs sharing a suffix.
- Keep measured output, estimates and vehicle-reported values separate. Invalid data must never silently become zero. Explain limits in both PDF and HTML and document behavior changes in the matching page under docs/. Keep README.md to the overview, quick start and links.
- Open a focused PR linked to the issue. Describe test evidence and migration or deployment impacts.

## Mandatory AI attribution

End every AI-assisted GitHub comment and pull request description with a dedicated `Co-authored-by:` line naming the tool, the actual model and its attribution email. This includes issue comments, PR conversations, reviews, inline comments and replies. Leave a blank line before the credits and keep them last after edits. Use one line per contributing AI. Credit only contributors to that text.

Examples for the named models (use the actual model for each contribution):

```text
Co-authored-by: Codex (GPT-6) <noreply@openai.com>
Co-authored-by: Claude Opus 5.6 <noreply@anthropic.com>
```

A tool name alone or a generic “Generated with” footer is insufficient. Verify the model before posting and never guess a version.

Every AI-assisted commit must credit each contributing AI with a separate Git `Co-authored-by:` trailer. This includes documentation, fixes, amendments and squash merges. Use the applicable identities below or the contributing tool's own model-specific attribution.

```text
Co-authored-by: Codex <noreply@openai.com>
Co-authored-by: Claude <noreply@anthropic.com>
```

Leave a blank line before the final trailer block. Preserve existing co-authors and avoid duplicates. When squashing, explicitly include the contributors from the source commits and the agent creating the squash in the final commit message. Verify the trailers before committing or merging. Stop if the tool cannot include them.
