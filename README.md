# agent-usage-check

A config-first CLI and status bar tool for monitoring AI agent rate limits.

It fetches usage from **OpenAI (ChatGPT / Codex)**, **Antigravity (`agy`)** and
**OpenCode Go**, then prints either structured JSON, a `{"text","alt"}` pair for
status bars, or a plain fixed-width line.

Configuration is a YAML file. The command line only selects a config file, a
provider, an output format and the detail report.

## Features

- **Three providers** behind one interface: HTTP JSON and a shelled-out CLI.
- **Config-first**: 14 YAML keys, 5 flags, 4 environment variables.
- **No hidden guessing**: credentials come from an explicit `file://` or
  `text://` reference, or from one documented environment variable per provider.
- **Strict validation**: unknown YAML keys, relative paths, `..` segments,
  non-HTTPS endpoints and bad template verbs all fail at startup with a message
  naming the key.
- **Honest failures**: `stdout` always carries valid output; the reason goes to
  `stderr`; the exit code is non-zero.
- **First-class Nix**: flake package, overlay and a home-manager module.

## Install

### Nix flake

```bash
nix run github:ChiaYuChang/agent-usage-check -- --provider agy
nix profile install github:ChiaYuChang/agent-usage-check
```

As an overlay, so `pkgs.agent-usage-check` resolves:

```nix
{
  inputs.agent-usage-check.url = "github:ChiaYuChang/agent-usage-check";
  # ...
  nixpkgs.overlays = [ agent-usage-check.overlays.default ];
}
```

### Home-manager

```nix
{
  inputs.agent-usage-check.url = "github:ChiaYuChang/agent-usage-check";

  outputs = { home-manager, agent-usage-check, ... }: {
    homeConfigurations."user" = home-manager.lib.homeManagerConfiguration {
      modules = [
        agent-usage-check.homeManagerModules.default
        {
          programs.agent-usage-check = {
            enable = true;
            settings = {
              default_provider = "opencode-go";
              format = "json";
              display.mode = "remaining";
              providers = {
                opencode-go.auth = "file:///run/secrets/opencode-go";
                agy.exec = "agy";
              };
            };
          };
        }
      ];
    };
  };
}
```

`settings` is written verbatim to
`$XDG_CONFIG_HOME/agent-usage-check/config.yaml`. It is deliberately untyped: the
binary validates the schema with `KnownFields`, so a typo fails at startup with a
line number, and the schema only lives in one place.

The generated file is in the Nix store and therefore world-readable. A credential
written into `settings` is exposed to every local user — prefer
`auth = "file:///run/secrets/..."` or the provider's environment variable.

The module does **not** install a timer. Without a cache, running the tool on a
schedule has no effect; the status bar's own interval is the schedule.

### From source

```bash
go build -o agent-usage-check ./cmd
./agent-usage-check --provider agy
```

`go.mod` requires Go 1.27.

## Configuration

Default location: `$XDG_CONFIG_HOME/agent-usage-check/config.yaml`, falling back
to `~/.config/agent-usage-check/config.yaml`. `--config` overrides it.

Every key is optional. Unknown keys are rejected.

```yaml
default_provider: opencode-go     # empty = the only enabled provider

format: json                      # json | ashell | text

display:
  mode: remaining                 # remaining | used
  chars:
    remaining: "■"
    used: "□"
  format: "%2s  5hr: %s 1w: %s"   # verbs: (icon, 5hr, 1w)
  time: "2006-01-02 15:04"        # Go layout, local time zone

providers:
  openai:
    enabled: true                 # absent = enabled when the block exists
    icon: ""
    auth: file:///home/USER/.codex/auth.json

  agy:
    enabled: false
    icon: ""
    exec: agy                     # contains "/" -> must be absolute, else PATH
    group: ""

  opencode-go:
    enabled: true
    icon: ""
    auth: ""                      # empty -> $OPENCODE_API_KEY
    endpoint: https://opencode.ai/inference/go/v1/usage
```

| Key | Type | Default |
| --- | --- | --- |
| `default_provider` | string | derived from the enabled providers |
| `format` | enum | `json` |
| `display.mode` | enum | `remaining` |
| `display.chars.remaining` / `.used` | string | `■` / `□` |
| `display.format` | string | `%2s  5hr: %s 1w: %s` |
| `display.time` | string | `2006-01-02 15:04` |
| `providers.*.enabled` | bool | `true` when the block exists |
| `providers.*.icon` | string | `""` |
| `providers.*.auth` | ref | `""` |
| `providers.agy.exec` | string | `agy` |
| `providers.agy.group` | string | `""` |
| `providers.opencode-go.endpoint` | URL | the public OpenCode Go endpoint |

### Paths

Every path in the file must be **absolute**. `~` is not expanded and `.` or `..`
segments are rejected; the check runs on the raw string, before any path
cleaning could hide a traversal.

### Endpoints

`providers.opencode-go.endpoint` must use `https`. Plain `http` is accepted only
for loopback hosts (`localhost`, `127.0.0.1`, `::1`), and a URL must not embed
credentials.

## Credentials

A provider resolves its credential in this order:

1. `providers.<name>.auth` — an explicit reference:
   - `file://<absolute path>` — read a bounded regular file (64 KiB cap).
     Symlinks are followed; FIFOs, directories and devices are refused.
   - `text://<token>` — use the payload verbatim. Convenient, but the token is
     then stored in the config file; prefer `file://` or the environment.
2. The provider's conventional environment variable.
3. An error listing both, together with what kind of credential is expected.

| Provider | Environment variable | Credential |
| --- | --- | --- |
| `opencode-go` | `OPENCODE_API_KEY` | OpenCode Zen / Go API key |
| `openai` | `OPENAI_ACCESS_TOKEN` | ChatGPT/Codex OAuth access token (`tokens.access_token`), **not** an `sk-` API key |
| `agy` | *(none)* | The binary carries its own session |

Both JSON credential documents and bare tokens are accepted: an
`opencode auth.json` or Codex `auth.json` is parsed, and anything that is not
JSON is used as a token.

Environment variable names are compile-time constants and cannot be configured.
`env://` is intentionally not a supported scheme.

## Output

### `format: json` (default)

`display.mode` decides which single array appears. The other key is absent, and
both are absent when the fetch fails — `status.code` tells you which case it is.

```jsonc
// display.mode: remaining
{"provider":"opencode-go","icon":"󴃓","remaining":[{"5h":97,"1w":99,"monthly":100}],"status":{"code":"OK"}}

// display.mode: used
{"provider":"opencode-go","icon":"󴃓","usage":[{"5h":3,"1w":1,"monthly":0}],"status":{"code":"OK"}}

// agy reports several groups, so each element carries a "group" label
{"provider":"agy","icon":"󰫣","remaining":[{"group":"Gemini Models","5h":100,"1w":1},{"group":"Claude and GPT models","5h":100,"1w":50}],"status":{"code":"OK"}}

// failure: no arrays, reason carried in status
{"provider":"opencode-go","icon":"󴃓","status":{"code":"RATE_LIMITED","details":"HTTP 429, retry after 42s"}}
```

`status.code` is one of `OK`, `UNAUTHORIZED`, `FORBIDDEN`, `RATE_LIMITED`,
`NOT_FOUND`, `UPSTREAM_ERROR`, `NETWORK_ERROR`, `EXEC_FAILED`, `PARSE_FAILED`,
`CONFIG_ERROR`, `INTERNAL`. `status.details` is omitted when empty and otherwise
carries the HTTP status plus, when the upstream explains itself, a bounded hint
(for example `api_key_expired: This API key has expired...`).

A quota that is fully used is a successful fetch: the window reports `0` and the
status stays `OK`.

### `format: ashell`

```json
{"text":"    5hr: 100% 1w:   1%","alt":"available"}
```

`alt` is `available`, `exhausted` or `error`. It is Ashell's state field; Waybar
reads `text` from the same payload and styles through its own `class`, which this
tool does not emit.

### `format: text`

```
    5hr: 100% 1w:   1%
```

Fixed width: the icon takes 2 cells, each value 4. Missing windows render as
`N/A `. `display.format` replaces the layout; it must contain exactly three `%s`
verbs for (icon, 5hr, 1w), which is checked at startup.

### `--details`

A multi-line report with progress bars, reset countdowns and, for `openai`,
reload-token expiry. Reload tokens live behind a second endpoint, so `--details`
on `openai` performs one extra request; a failure there only omits the token
section.

## CLI

| Flag | Overrides |
| --- | --- |
| `--config <absolute path>` | the configuration file location |
| `--provider <name>` | `default_provider` |
| `--format <json\|ashell\|text>` | `format` |
| `--details` | print the detailed report instead |
| `--version` | print the version and exit |

## Contract

| Guarantee | Detail |
| --- | --- |
| One run, one upstream call | There is no cache, so each invocation performs one fetch. A status bar calling this every 5 seconds will perform 17 280 fetches a day: set the bar's interval to 60 s or more, ideally 900 s. The only extra request is `--details` on `openai`, which fetches reload tokens from a second endpoint; if that request fails the quota report is still printed and the token section is left out rather than reported as empty.

Redirects are refused, not followed. A credential travels in an `Authorization` header and Go preserves that header on a same-host redirect, so validating only the configured endpoint cannot cover where a server sends us next. A redirect therefore surfaces as `NETWORK_ERROR`. |
| `stdout` carries a document once the configuration is valid | A credential, construction or fetch failure still produces parseable output in the selected format, so a consumer can always parse stdout. Failures *before* that point — an unparsable configuration file, a rejected setting, a `default_provider` that names a missing block — exit 1 with an empty stdout and the reason on stderr, because the requested format itself may be what is invalid. `--details` on a fetch failure writes nothing to stdout. |
| `stderr` carries the reason | Written exactly once per failure. |
| Exit code | `0` on success, `1` on a fetch or configuration failure, `2` on a usage error. |

## Environment variables

| Variable | Purpose |
| --- | --- |
| `OPENCODE_API_KEY` | `opencode-go` credential |
| `OPENAI_ACCESS_TOKEN` | `openai` credential |
| `XDG_CONFIG_HOME` | configuration base (falls back to `$HOME/.config`) |
| `HOME` | fallback for the above |

All times are rendered in the local time zone.

## Status bar examples

Waybar polls the command, so no `--watch` flag is needed. Use `--format ashell`:
the default `json` mode has no `text` field, so Waybar would render nothing.

```jsonc
"custom/usage": {
  "exec": "agent-usage-check --format ashell",
  "interval": 900,          // >= 60, 900 recommended
  "return-type": "json",
  "format": "{}",
  "tooltip": false
}
```

Ashell consumes the same payload through its state field.

## Development

```bash
nix develop          # Go 1.27 + gopls
go test ./...
nix build .#default
```

> `default.nix` uses `src = ./.`, so a Nix build only sees files tracked by git.
> Commit a new file before expecting `nix build` to compile it.

## Breaking changes in the config-first release

The schema changed without a migration path:

- the config file is now the only place for provider, display and output
  settings; 17 flags were removed;
- `display: remaining` became `display.mode: remaining`, and the duplicated
  `snake_case`/`kebab-case` keys are gone;
- `auth_path`, `opencode_auth_path`, `opencode_api_key`, `cache_path` and
  `watch` no longer exist — use `auth`, `format`, the environment or nothing;
- the on-disk cache was removed, so the previous `cache.json` can be deleted;
- `--watch`, `--once` and `--output` were removed: use the bar's interval or pipe
  the output;
- JSON output gained `provider`, `usage`/`remaining` and `status`, and lost
  `name`, `alt` and `groups`;
- failures now exit non-zero and print the reason to `stderr`.

## Acknowledgements

Inspired by [doggy8088/codex-reset-checker](https://github.com/doggy8088/codex-reset-checker).

This repository is developed in collaboration with AI.

## License

MIT — see [LICENSE](./LICENSE).
