# AGENTS.md

Working notes for automated agents. Keep this file short, and never put a secret
or any user-specific detail in it (account name, home path, hostname, email,
token).

## Topology

Go 1.27, jj. `cmd` (main, registry) → `config`, `resolver`, `provider`,
`formatter`, `xdg`, `pathx`, `secret`; `formatter` → `provider`; `provider/*` →
`provider`, `config`, `secret`; `config` → `pathx`, `resolver`; `resolver` →
`secret`, `pathx`; `e2e` drives the built binary. No vendor directory: `go.mod`
plus `vendorHash`.

`plan.md`, `.review/` and `.baseline/` are gitignored working documents.

## Invariants

Do not change these without an explicit request.

- One run uses one provider and makes one upstream request. The only extra request
  is `format: human` on `openai`, which fetches reload credits.
- No cache, no `--watch`, no `--once`, no `--output`: the status bar polls and
  output is piped.
- A credential comes from `providers.<name>.auth` (`file://` or `text://`), from the
  provider's compile-time environment variable, or — for `openai` only — from
  `$HOME/.codex/auth.json` when it exists. There is no `env://` scheme and env names
  are not configurable.
- User-supplied paths must be absolute. `~` is never expanded, and `.`/`..`
  segments are rejected before any path cleaning.
- Formats: `json`, `simple`, `text`, `human` (default). `simple` is the
  `{"text","alt"}` pair and names a payload, not a bar. `human` has no
  machine-readable form, so it writes nothing to stdout on failure.
- JSON: `display.mode` selects exactly one of `usage`/`remaining`; arrays are never
  `null`; each element carries `reset` for the windows it knows, as a duration when
  `display.reset` is `relative` (default) or as RFC3339 UTC when it is `absolute`;
  a window that counts from first use (`5h` rolling, `1w` weekly — the same
  mechanism) has no reset at 0% used, while a calendar window (opencode's `1m`,
  tied to the billing date) always keeps one;
  `group` appears only when there are several groups; `status` is always present.
  A redirect is an error and transport diagnostics never echo the URL.
- The config schema lives only in Go (`KnownFields`). The Nix module passes `settings`
  through untyped on purpose.
- The version lives only in `cmd/VERSION`: it is embedded, read by `default.nix`,
  and compared with the release tag. Bumping it is its own commit, pushed before the
  tag, so CI runs on the commit that will be published.

## Credentials

- No credential in the repository, a commit, a fixture, a log or a command line.
- Do not copy a real credential into a temporary file to prove that something
  works. Use an `httptest` server with a fake token and assert the wire format;
  that is what the tests do.
- If a real credential has to be exercised, ask the user first, and read it
  through the documented path (`file://` or the environment variable) inside one
  process — never through a file you created.
- Run both before committing:
  `gitleaks dir . --config .gitleaks.toml --redact` and
  `gitleaks git --log-opts=--all --config .gitleaks.toml --redact`.
  The project config adds a JWT rule; the default rules do not flag the OAuth
  access token this project reads.

## Build

- Every fix ships with a test that fails without it. Prove it by reverting the fix
  and watching the named test go red, instead of asserting that the test is
  adequate; a throwaway script that applies each mutation in turn is enough.
- Before committing: `task gate` (or `task check` without Nix). It runs
  `gofmt -l cmd internal e2e`, `go mod tidy`, `go vet ./...`, `go test ./...`,
  `go test -race ./...`, both gitleaks scans, and `nix build .#default`.
- `nix build .#default` runs every package's tests, but its source only contains
  files tracked by git: commit a new file before expecting it to compile.
- Conventional commits; `!` marks a breaking change.

## Review

Check the contract and the invariants above. Stay in scope. Stop on drift from an
invariant rather than working around it.
