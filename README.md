# agent-usage-check

A config-first CLI and status bar tool for monitoring AI agent rate limits.

It fetches usage from **OpenAI (ChatGPT / Codex)**, **Antigravity (`agy`)** and
**OpenCode Go**, then prints one of four shapes: a human report, a
`{"text","alt"}` pair for a status bar, a plain fixed-width line, or structured
JSON.

Configuration is a YAML file. The command line only selects a config file, a
provider and an output format. **The default is the human report**; a status bar
must ask for `simple` and a script for `json`.

## Features

- **Three providers** behind one interface: HTTP JSON and a shelled-out CLI.
- **Config-first**: 15 YAML keys, 4 flags, 4 environment variables.
- **No hidden guessing**: a credential comes from an explicit `file://` or
  `text://` reference, from one documented environment variable per provider, or —
  for `openai` only — from the Codex CLI's own `$HOME/.codex/auth.json` when it
  exists.
- **Strict validation**: unknown YAML keys, relative paths, `..` segments,
  non-HTTPS endpoints and bad template verbs all fail at startup with a message
  naming the key.
- **Honest failures**: the machine formats always put a document on `stdout`; the
  reason goes to `stderr` once; the exit code is non-zero.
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

The package builds from source, so it works on any system with Go 1.27 in nixpkgs rather
than only the two platforms with release archives. Its version comes from `cmd/VERSION`:
that equals a release tag only because the release refuses a tag that disagrees with the
file, so a build from an unreleased commit reports the version that commit will become.

### Home-manager

The module installs the package and writes
`$XDG_CONFIG_HOME/agent-usage-check/config.yaml` from the `settings` attribute.

#### Minimal: token from outside the store

`home.sessionVariables` writes into Home Manager's generated
`hm-session-vars.sh` **in the Nix store**, exactly like a literal in `settings`
does. Putting the key in an environment variable through Home Manager is therefore
not a way to keep it out of the world-readable store; it only moves it.

```nix
{
  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    home-manager = {
      url = "github:nix-community/home-manager";
      inputs.nixpkgs.follows = "nixpkgs";
    };
    agent-usage-check.url = "github:ChiaYuChang/agent-usage-check";
  };

  outputs = { self, nixpkgs, home-manager, agent-usage-check, ... }@inputs:
    let
      system = "x86_64-linux";
      pkgs = nixpkgs.legacyPackages.${system};
    in
    {
      homeConfigurations."user" = home-manager.lib.homeManagerConfiguration {
        inherit pkgs;
        modules = [
          agent-usage-check.homeManagerModules.default
          {
            # Required by every standalone home-manager configuration; adjust them.
            home = {
              username = "user";
              homeDirectory = "/home/user";
              stateVersion = "26.05";
            };

            programs.agent-usage-check = {
              enable = true;
              settings = {
                providers.opencode-go = { };
              };
            };

            # Do NOT put the key here: this lands in the Nix store. Export it from
            # your shell, a systemd EnvironmentFile=, or use auth = "file://…".
          }
        ];
      };
    };
}
```

#### Secrets from a file

Any literal credential reaches the Nix store, which is world-readable: in
`settings`, and equally in `home.sessionVariables`. Point `auth` at a file outside
the store instead — `sops-nix`:

```nix
{ config, ... }:
{
  programs.agent-usage-check = {
    enable = true;
    settings = {
      default_provider = "opencode-go";
      providers = {
        opencode-go.auth = "file://${config.sops.secrets.opencode-go.path}";
        agy.exec = "/run/current-system/sw/bin/agy";
        agy.timeout = "5m";   # default 2m; agy can be slow to verify
      };
    };
  };

  sops.secrets.opencode-go = { };
}
```

With `agenix`, `config.age.secrets.<name>.path` is the equivalent. An absolute path
into your home works too, but it must be spelled out — `~` is never expanded:

```nix
providers.openai.auth = "file://${config.home.homeDirectory}/.codex/auth.json";
```

#### What the module does and does not do

- Writes only `config.yaml`; it does not run the tool.
- `settings` is passed through unchanged. The binary validates it with
  `KnownFields`, so a typo fails at startup with a line number instead of being
  silently ignored, and the schema is maintained in one place only.
- Installs **no timer**. There is no cache, so a schedule would have nothing to do —
  the status bar's own interval is the schedule.
- Leaves `settings = { }` alone: with no settings, no file is generated and the
  binary uses its built-in defaults.
- Installs no provider run-time dependencies. `agy` must come from somewhere else,
  usually `home.packages`, and either be on `PATH` or be given as an absolute
  `providers.agy.exec` — see [Runtime requirements](#runtime-requirements).

After `home-manager switch`, `~/.config/agent-usage-check/config.yaml` is a symlink
into the store; `agent-usage-check config`-style inspection is not implemented, so
`cat` it or run `agent-usage-check --format human` to sanity-check.

#### Waybar through home-manager

```nix
{ ... }:
{
  programs.waybar.settings.mainBar = {
    "custom/usage" = {
      exec = "agent-usage-check --format simple";
      interval = 900;              # >= 60; one run costs one upstream request
      return-type = "json";
      format = "{}";
      tooltip = false;
    };
  };
}
```

Add `"custom/usage"` to `modules-right` (or `modules-left`) as usual.

### From source

```bash
go build -o agent-usage-check ./cmd
./agent-usage-check --provider agy
```

`go.mod` requires Go 1.27.

Release archives are published for **linux/amd64** and **darwin/arm64** only. Any other
platform builds from the same source without build tags, so cross-compiling is one
command:

```bash
GOOS=linux  GOARCH=arm64 CGO_ENABLED=0 go build -o agent-usage-check ./cmd
GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build -o agent-usage-check ./cmd
```

## Runtime requirements

The executable has no runtime dependencies of its own beyond the operating system.
The release archives are built with `CGO_ENABLED=0` and are fully static; a plain
`go build` and the Nix package are dynamically linked against the system C library,
which changes nothing about what each *provider* needs at run time.

| provider | run-time requirement |
| --- | --- |
| `opencode-go` | none — one API key over HTTPS |
| `openai` | the credential file written by the Codex CLI (`$HOME/.codex/auth.json`); the CLI itself is never executed |
| `agy` | **the `agy` binary**, executed as a subprocess |

Only the `agy` provider starts another program. Since agy 1.5.22 that is:

```bash
agy usage --json
```

Older releases print the same JSON only through print mode, `agy -p /usage
-output-format json`, and that is what `providers.agy.args` overrides. The body is
identical between the two, so nothing else changes:

```yaml
providers:
  agy:
    args: ["-p", "/usage", "-output-format", "json"]   # agy older than 1.5.22
```

`exec` defaults to `agy`, which is a `PATH` lookup. A status bar, a systemd unit or
any process started with a minimal `PATH` can therefore fail with `EXEC_FAILED`
even though the binary is installed. An absolute path removes that failure mode:

```yaml
providers:
  agy:
    exec: /run/current-system/sw/bin/agy    # NixOS
    #    ~/.nix-profile/bin/agy            # standalone home-manager
```

A run is bounded by `providers.agy.timeout` (default `2m`), which is far longer
than the 15 s HTTP timeout because `agy` performs its own verification and can
take minutes. The bound is the timeout plus a 2 s grace period used to close the
output pipe, so a grandchild process holding it cannot extend the run. Raise the
timeout if a run legitimately needs longer; the failure is then a message naming
the setting rather than a stall:

```yaml
providers:
  agy:
    timeout: 5m
```

A missing `agy` affects only that provider: one run uses one provider, so the
others keep working.

Finding the binary is only half of it. `agy` reads its own configuration, so the
process still needs a usable `HOME`; running the tool with a stripped environment
makes `agy` exit `1`, which is reported as `EXEC_FAILED` with `exit status 1`
rather than a lookup error. The two messages tell you which half is broken:

| `details` | meaning |
| --- | --- |
| `exec: "agy": executable file not found in $PATH` | the lookup failed — set an absolute `exec` or fix `PATH` |
| `exit status 1` | `agy` ran and gave up — usually its own environment or a broken login |
| `agy did not answer within 2m; raise providers.agy.timeout` | the timeout fired |

`codex` is a different story. Nothing executes it, but it is what *writes and
refreshes* `$HOME/.codex/auth.json`, and an access token expires. A machine that
never runs the Codex CLI eventually needs a fresh login; copying the token out of
that file trades the dependency for periodic re-copying.

## Configuration

Default location: `$XDG_CONFIG_HOME/agent-usage-check/config.yaml`, falling back
to `~/.config/agent-usage-check/config.yaml`. `--config` overrides it.

Every key is optional. Unknown keys are rejected.

```yaml
default_provider: opencode-go     # empty = the only enabled provider

format: human                     # json | simple | text | human

display:
  mode: remaining                 # remaining | used
  reset: relative                 # relative (countdown) | absolute (timestamp)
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
    exec: agy                     # contains "/" without args, so PATH applies
    args: ["usage", "--json"]     # agy older than 1.5.22:
                                  #   ["-p", "/usage", "-output-format", "json"]
    group: ""
    timeout: 2m                   # one run; leave generous, agy verifies slowly

  opencode-go:
    enabled: true
    icon: ""
    auth: ""                      # empty -> $OPENCODE_API_KEY
    endpoint: https://opencode.ai/inference/go/v1/usage
```

| Key | Type | Default |
| --- | --- | --- |
| `default_provider` | string | derived from the enabled providers |
| `format` | enum | `human` |
| `display.mode` | enum | `remaining` |
| `display.reset` | enum | `relative` |
| `display.chars.remaining` / `.used` | string | `■` / `□` |
| `display.format` | string | `%2s  5hr: %s 1w: %s` |
| `display.time` | string | `2006-01-02 15:04` |
| `providers.*.enabled` | bool | `true` when the block exists |
| `providers.*.icon` | string | `""` |
| `providers.*.auth` | ref | `""` |
| `providers.agy.exec` | string | `agy` |
| `providers.agy.args` | list of strings | `["usage", "--json"]` |
| `providers.agy.group` | string | `""` |
| `providers.agy.timeout` | duration | `2m` |
| `providers.opencode-go.endpoint` | URL | the public OpenCode Go endpoint |

### Example configurations

Copy one of these to `$XDG_CONFIG_HOME/agent-usage-check/config.yaml` (or
`~/.config/agent-usage-check/config.yaml`) and edit the paths.

#### A. Smallest useful config

`$OPENCODE_API_KEY` supplies the credential; everything else is a default.

```yaml
providers:
  opencode-go: { }
```

#### B. All three providers, credentials from files

```yaml
default_provider: opencode-go
format: json

providers:
  openai:
    auth: file:///home/USER/.codex/auth.json
  agy: { }
  opencode-go:
    auth: file:///home/USER/.local/share/opencode/auth.json
```

Both `auth.json` files are JSON documents, so only the token inside is used — the
rest of the file is never sent anywhere. A JSON document that does not match the
provider's schema is an error rather than being passed along, and a bare token file
works too.

Omitting a provider block removes that provider; a block with `enabled: false`
keeps the settings but disables it.

If OpenCode's stored key has expired you get `UNAUTHORIZED` with the upstream
explanation:

```json
{"provider":"opencode-go","icon":"","status":{"code":"UNAUTHORIZED","details":"HTTP 401, credential rejected: authentication_error: This API key has expired. Create a new API key in OpenCode Console…"}}
```

That key is renewed only by creating a new one in the console — running
`opencode auth login` again does not extend it.

#### C. Status bar output

`simple` for the bar, percentages shown as *used*, and one icon per provider.

```yaml
default_provider: agy
format: simple

display:
  mode: used
  chars:
    remaining: "▮"
    used: "▯"
  format: "%s %s/%s"
  time: "15:04"

providers:
  agy:
    icon: "󰫣"
  opencode-go:
    icon: "󴃓"
    auth: ""                      # empty -> $OPENCODE_API_KEY
  openai:
    enabled: false                # keep the block, do not offer the provider
    icon: "󰚩"
```

With this file `agent-usage-check` prints the used percentages, for example:

```json
{"text":"󰫣   0%/ 99%","alt":"available"}
```

`--format text` prints the same line without the JSON wrapper, which is handy in a
shell prompt. `display.time` also drives the `Query time:` line of the `human`
report.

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
3. For `openai` only: `$HOME/.codex/auth.json`, if it exists — the Codex CLI's own
   file, so the token stays current across the refreshes that CLI performs.
4. An error listing every source it tried, together with what kind of credential is
   expected.

| Provider | Environment variable | Credential |
| --- | --- | --- |
| `opencode-go` | `OPENCODE_API_KEY` | OpenCode Zen / Go API key |
| `openai` | `OPENAI_ACCESS_TOKEN` | ChatGPT/Codex OAuth access token (`tokens.access_token`), **not** an `sk-` API key. Default location `$HOME/.codex/auth.json` |
| `agy` | *(none)* | The binary carries its own session |

A credential may be written in either form, and the form is detected
automatically:

- **a JSON document** — an `opencode auth.json` or a Codex `auth.json`; only the
  token inside is used and the rest of the file is never sent anywhere. A
  document that does not match the provider's schema is an error rather than
  being passed along.
- **a bare token** — used verbatim. Surrounding whitespace is trimmed, a quoted
  value such as `"…"` is unwrapped, and a UTF-8 BOM is ignored.

#### openai: auth.json only, never an API key

The `openai` provider talks to ChatGPT's backend, which accepts **only** the Codex
OAuth access token — the long `eyJ…` string under `tokens.access_token` in
`$HOME/.codex/auth.json`. Nothing else works:

- an `sk-…` API key is refused locally, before any request, with a message naming
  the expected credential;
- console keys such as `OPENCODE_API_KEY` do not apply here either.

**Default location: `$HOME/.codex/auth.json`.** When `providers.openai.auth` and
`$OPENAI_ACCESS_TOKEN` are both unset, that file is used if it exists, and skipped
silently if it does not. With no *credential* configuration at all — the provider
block is still needed — `openai` therefore works on a machine where the Codex CLI
has signed in:

```yaml
providers:
  openai: { }
```

The file is read through the same `file://` path as an explicit reference, so the
64 KiB cap and the regular-file check still apply.

Resolution order:

1. `providers.openai.auth`
2. `$OPENAI_ACCESS_TOKEN`
3. `$HOME/.codex/auth.json`, if it exists
4. an error naming all three

Preferring the file over a copy has a practical benefit: **an access token expires,
and the Codex CLI is what refreshes it.** `auth.json` stays current; a copied token
goes stale. All of these supply the same credential, and the first is the one that
keeps working:

```yaml
providers:
  openai:
    auth: file:///home/USER/.codex/auth.json     # the Codex document
```

```yaml
providers:
  openai:
    auth: file:///run/secrets/openai-access-token   # a file holding just the token
```

```yaml
providers:
  openai:
    auth: text://eyJhbGciOiJSUzI1NiJ9…              # the token itself
```

```bash
export OPENAI_ACCESS_TOKEN='eyJhbGciOiJSUzI1NiJ9…'   # no config entry needed
```

The last two options copy the token out, which means re-copying it whenever it
expires.

Environment variable names are compile-time constants and cannot be configured.
`env://` is intentionally not a supported scheme.

## Output

### `format: json`

`display.mode` decides which single array appears. The other key is absent, and
both are absent when the fetch fails — `status.code` tells you which case it is.

```jsonc
// default (display.reset: relative) — reset is a countdown, in hours not days
{"provider":"opencode-go","icon":"󴃓","remaining":[{"5h":99,"1w":89,"1m":95,"reset":{"5h":"4h28m25s","1w":"34h2m14s","1m":"691h45m10s"}}],"status":{"code":"OK"}}

// display.reset: absolute — reset is a timestamp
{"provider":"opencode-go","icon":"󴃓","remaining":[{"5h":99,"1w":89,"1m":95,"reset":{"5h":"2026-12-12T18:26:11Z","1w":"2026-12-14T00:00:00Z","1m":"2027-01-10T09:42:56Z"}}],"status":{"code":"OK"}}

// display.mode: used — the same reset block
{"provider":"opencode-go","icon":"󴃓","usage":[{"5h":1,"1w":11,"1m":5,"reset":{…}}],"status":{"code":"OK"}}

// agy reports several groups, so each element carries a "group" label. Its 5h
// windows are unused, so they carry no reset at all.
{"provider":"agy","icon":"󰫣","remaining":[{"group":"Gemini Models","5h":100,"1w":1,"reset":{"1w":"25h38m11s"}},{"group":"Claude and GPT models","5h":100,"1w":50,"reset":{"1w":"101h39m52s"}}],"status":{"code":"OK"}}

// failure: no arrays, reason carried in status
{"provider":"opencode-go","icon":"󴃓","status":{"code":"RATE_LIMITED","details":"HTTP 429, retry after 42s"}}
```

Each array element carries the percentages and, in `reset`, when those windows
reset. `display.reset` chooses the representation:

| `display.reset` | value | example |
| --- | --- | --- |
| `relative` (default) | a Go duration counting down, exact rather than rounded | `"4h41m46s"` |
| `absolute` | RFC3339 in **UTC**, so the output does not depend on the machine's zone | `"2026-12-12T18:26:11Z"` |

A relative value is exactly what `time.ParseDuration` reads back — hours, never a
`d` unit, because Go has no day unit. The human report is where the friendlier
`28d 22h` appears. The `human` format renders the same fact as `Reset in:` or, with
`absolute`, `Reset at:` in local time.

`reset` omits a window in three cases, and disappears entirely when nothing in the
group survives:

| case | relative | absolute |
| --- | --- | --- |
| the provider reports no reset time at all | omitted | omitted |
| a *rolling* window has no usage (100% remaining) — its timer has not started | omitted | omitted |
| the window has already elapsed | omitted, so a countdown is never negative | **retained**: the historical timestamp is still truthful |

`agy` is why the unused case matters: it writes the Unix epoch for a window whose
timer has not started. Treating that as a rule rather than an `agy` quirk keeps every
provider consistent — a missing reset therefore means "nothing to count down to",
not "missing data".

The exception is a **calendar window**: `opencode-go`'s `1m` ends on the billing
date of the subscription, not on first use, so it keeps its reset even at 0% used.
`5h` (rolling) and `1w` (weekly) are the same mechanism — both count from first
use — so both can lose it; `1m` is the only one that cannot. In practice a weekly
window is rarely left completely unused, but when it is, the rule is the same.

`status.code` is one of `OK`, `UNAUTHORIZED`, `FORBIDDEN`, `RATE_LIMITED`,
`NOT_FOUND`, `UPSTREAM_ERROR`, `NETWORK_ERROR`, `EXEC_FAILED`, `PARSE_FAILED`,
`CONFIG_ERROR`, `INTERNAL`. `status.details` is omitted when empty and otherwise
carries the HTTP status plus, when the upstream explains itself, a bounded hint
(for example `api_key_expired: This API key has expired...`).

A quota that is fully used is a successful fetch: the window reports `0` and the
status stays `OK`.

| field | meaning |
| --- | --- |
| `5h`, `1w`, `1m` | the window's percentage, according to `display.mode` |
| `group` | which group, only when a provider reports several |
| `reset` | when each window resets: a duration when `display.reset` is `relative`, RFC3339 UTC when `absolute`; omitted when unknown, unused, or (relative only) elapsed |

### `format: simple`

```json
{"text":"    5hr: 100% 1w:   1%","alt":"available"}
```

`alt` is `available`, `exhausted` or `error`: Ashell's state field. Waybar reads
`text` from the same payload and styles through its own `class`, which this tool
does not emit. The name describes the payload, not one particular bar.

### format values

| value | output | for |
| --- | --- | --- |
| `human` | the multi-line report above | a person reading a terminal (default) |
| `simple` | the `{"text","alt"}` pair | a status bar |
| `text` | the `text` value alone | a shell prompt or a script that wants one line |
| `json` | the structured document | a script that wants the numbers |

### `format: text`

```
    5hr: 100% 1w:   1%
```

Fixed width: the icon takes 2 cells, each value 4. Missing windows render as
`N/A `. `display.format` replaces the layout; it must contain exactly three `%s`
verbs for (icon, 5hr, 1w), which is checked at startup.

### `format: human` (default)

A multi-line report with progress bars, the reset of each window and, for `openai`,
reload-token expiry. `display.reset` decides whether that line reads
`Reset in: 4h 53m` (default) or `Reset at: 2026-12-12 18:26`, the latter formatted
with `display.time` in local time:

```
OpenCode Go Usage
Query time: 2026-12-12 21:04

5h: 97% remaining, 3% used
[■■■■■■■■■■■■■■■■■■■■■■■■■■■□]

1w: 90% remaining, 10% used
[■■■■■■■■■■■■■■■■■■■■■■■■□□□□]
Reset in: 1d 11h 27m
```

Reload tokens live behind a second endpoint, so this format performs one extra
request on `openai`; a failure there only omits the token section. `display.mode`
does not apply — the report always shows both remaining and used.

## CLI

| Flag | Overrides |
| --- | --- |
| `--config <absolute path>` | the configuration file location |
| `--provider <name>` | `default_provider` |
| `--format <json\|simple\|text\|human>` | `format` |
| `--version` | print the version and exit |

## Contract

| Guarantee | Detail |
| --- | --- |
| One run, one upstream call | There is no cache, so each invocation performs one fetch. A status bar calling this every 5 seconds will perform 17 280 fetches a day: set the bar's interval to 60 s or more, ideally 900 s. The only extra request is `format: human` on `openai`, which fetches reload tokens from a second endpoint; if that request fails the report is still printed and the token section is left out rather than reported as empty. Redirects are refused, not followed — see below. |
| `stdout` carries a document once the configuration is valid | A credential, construction or fetch failure still produces parseable output in the selected format, so a consumer can always parse stdout. Failures *before* that point — an unparsable configuration file, a rejected setting, a `default_provider` that names a missing block — exit 1 with an empty stdout and the reason on stderr, because the requested format itself may be what is invalid. The `human` format writes nothing to stdout on failure, since it has no machine-readable form. |
| `stderr` carries the reason | Written exactly once per failure. |
| Exit code | `0` on success, `1` on a fetch or configuration failure, `2` on a usage error. |
| Redirects are refused | A credential travels in an `Authorization` header and Go preserves that header on a same-host redirect, so validating only the configured endpoint cannot cover where a server sends us next. A redirect surfaces as `NETWORK_ERROR`. |

## Environment variables

| Variable | Purpose |
| --- | --- |
| `OPENCODE_API_KEY` | `opencode-go` credential |
| `OPENAI_ACCESS_TOKEN` | `openai` credential |
| `XDG_CONFIG_HOME` | configuration base (falls back to `$HOME/.config`) |
| `HOME` | fallback for the above |

All times are rendered in the local time zone.

## Status bar examples

Waybar polls the command, so no `--watch` flag is needed. Use `--format simple`:
the default `json` mode has no `text` field, so Waybar would render nothing.

```jsonc
"custom/usage": {
  "exec": "agent-usage-check --format simple",
  "interval": 900,          // >= 60, 900 recommended
  "return-type": "json",
  "format": "{}",
  "tooltip": false
}
```

Ashell consumes the same payload through its state field.

## Development

```bash
nix develop                      # Go 1.27 + gopls
go test ./... && go vet ./...

nix build .#default              # package, and its checkPhase runs every Go test
./result/bin/agent-usage-check --version

nix flake check                  # evaluates outputs; see the note about --all-systems
```

### Releasing

The tag is the only way to publish: `release.yml` has no `workflow_dispatch`, because a
dispatch would check out the selected ref while the tag name came from an input, so the
two could disagree. To retry, re-run the failed job of the tag's own run.

`main` must **be** the commit being released, not merely contain it — a tag runs the
workflow file of the commit it points at, so a tag on an older commit would execute an
older `release.yml`.

```bash
task release:bump VERSION=2.0.0     # writes cmd/VERSION, then runs the gate
jj commit -m 'release!: 2.0.0'
jj bookmark set main -r @-          # main must BE the released commit
task release                        # push, wait for CI, tag, push the tag
```

`task release` is those last steps in order; each is also runnable alone
(`release:preflight`, `release:push-main`, `release:wait-ci`, `release:tag`,
`release:push-tag`), and `task release:status` says where the commit stands. The CI wait
is not optional: `release.yml` re-runs only the Go checks, so the full CI run — secret
scanning and the Nix build included — is what proves the commit being published.

`release.yml` then runs `verify` (the same `checks.yml` every commit gets: formatting,
tidy, tests, race, vet) → `build` (two targets) → `publish`.

Never reuse a version number: if a release is wrong, cut `2.0.1` instead of retagging,
because the old archive may already have been downloaded.

### Version

The version lives in exactly one file, `cmd/VERSION`:

- the binary embeds it (`//go:embed`), so `go build ./cmd` reports the real
  number without any flags;
- `default.nix` derives the package version from it;
- the release workflow refuses a tag that disagrees with it.

To cut a release, bump `cmd/VERSION` in a commit, then tag that commit `vX.Y.Z`
with the same value. `-ldflags "-X main.version=…"` still overrides the embedded
value for ad-hoc builds.

### Tasks

`Taskfile.yml` wraps the commands above; `task --list` shows all of them.

| | |
| --- | --- |
| `task check` | everything CI runs, locally, without Nix or Docker |
| `task gate` | `check` plus `nix build` — the pre-commit gate |
| `task test` / `race` / `vet` / `fmt` / `secrets` | one check each |
| `task act:test` / `act:nix` / `act:release` | the workflows, in the GitHub container |
| `task release:bump` / `release:tag` | the release steps; neither pushes |

### Verifying the workflows locally

`act` runs the workflows in the same container image GitHub uses. Three jobs work,
including the shared checks that `checks.yml` provides for both workflows:

```bash
task act:test                                      # the Go checks, via checks.yml
task act:nix                                       # nix build; see the note below
task act:release                                   # verify then the two archives
```

`--container-options --privileged` is needed for the Nix job: a container cannot
create the namespaces Nix sandboxes builds with, and without them Nix refuses to
build. `--artifact-server-path` satisfies `upload-artifact`, which otherwise fails
with `Unable to get the ACTIONS_RUNTIME_TOKEN`.

To exercise the release job, give `act` a tag event:

```json
{"ref": "refs/tags/v2.0.0",
 "repository": {"name": "agent-usage-check", "owner": {"login": "ChiaYuChang"},
                "default_branch": "main", "full_name": "ChiaYuChang/agent-usage-check"}}
```

The version guard is worth trying both ways: `v2.0.0` passes and a mismatched tag
fails with `cmd/VERSION says '2.0.0' but the tag is …`.

Two jobs cannot be reproduced locally: `secrets`, because the gitleaks action reads a
full push payload, and `publish`, because it would act on the real repository.

Always name the job with `-j`: `act` does not evaluate `branches` or `tags-ignore`
filters, so without it every job in both workflows is planned regardless of the event.

### Tests

| Layer | Where | What it covers |
| --- | --- | --- |
| Unit | `internal/*` | resolvers, path and format validation, masking, status mapping, JSON projection |
| Integration | `cmd/` | `run()` end to end in-process: config → credential → provider → formatter, against `httptest` servers |
| End to end | `e2e/` (`package e2e`) | the compiled binary as a child process |

`e2e` builds the binary once in `TestMain` (`go build agent-usage-check/cmd`) and
then asserts the process-level contract that in-process tests cannot reach: exit
codes `0`/`1`/`2`, `--version`, the stdout/stderr split, and that a reason is
printed exactly once.

```bash
go test ./e2e/ -v                # only the binary-level contract
```

Credentials never belong in the repository. Before committing:

```bash
gitleaks dir . --config .gitleaks.toml --redact
gitleaks git --log-opts=--all --config .gitleaks.toml --redact
```

`.gitleaks.toml` extends the default rules with a JWT rule, because the defaults do
not flag a JWT-shaped OAuth access token — which is exactly the credential this
project reads.

It needs a Go toolchain in `PATH`, which `nix develop`, CI and the Nix
`checkPhase` all provide.

Checking the home-manager module by hand, without switching — this builds the
generated YAML and prints its store path:

```bash
nix build --impure --no-link --print-out-paths --expr '
  let
    flake = builtins.getFlake (toString ./.);
    pkgs = flake.inputs.nixpkgs.legacyPackages.x86_64-linux;
    lib = pkgs.lib;
  in
  (lib.evalModules {
    specialArgs = { inherit pkgs; };
    modules = [
      flake.homeManagerModules.default
      ({ lib, ... }: {
        options.home.packages = lib.mkOption { type = lib.types.listOf lib.types.package; default = [ ]; };
        options.xdg.configFile = lib.mkOption {
          type = lib.types.attrsOf (lib.types.submodule { options.source = lib.mkOption { type = lib.types.path; }; });
          default = { };
        };
        config.programs.agent-usage-check = {
          enable = true;
          settings.providers.agy = { };
        };
      })
    ];
  }).config.xdg.configFile."agent-usage-check/config.yaml".source'
```

Pipe that path into the binary to confirm the generated YAML is accepted before
committing a settings change:

```bash
cfg=$(nix build --impure --no-link --print-out-paths --expr '…' 2>/dev/null)
./result/bin/agent-usage-check --config "$cfg"
```

> `default.nix` uses `src = ./.`, so a Nix build only sees files tracked by git.
> Commit a new file — or `jj`-track it — before expecting `nix build` to compile it.
> This is the most common "undefined: …" surprise after adding a package.

After changing **any** dependency, refresh the vendor hash:

```bash
nix build .#default 2>&1 | grep 'got:'
```

`nix flake check` passes, with two expected notes: it warns that the
`homeManagerModule` alias is not a flake output it knows how to check, and it only
checks the current system unless you pass `--all-systems`. The package itself is
checked by `nix build`, whose `checkPhase` runs every Go test — that is also why
adding a package without committing it fails: the flake source only contains
tracked files.

## Upgrading to 2.0.0

2.0.0 is a breaking release: the configuration schema changed and there is no
migration path. The changes, in the order you will notice them:

- the config file is now the only place for provider, display and output
  settings; 17 flags were removed;
- `display: remaining` became `display.mode: remaining`, and the duplicated
  `snake_case`/`kebab-case` keys are gone;
- `auth_path`, `opencode_auth_path`, `opencode_api_key`, `cache_path` and
  `watch` no longer exist — use `auth`, `format`, the environment or nothing;
- the on-disk cache was removed, so the previous `cache.json` can be deleted;
- `--watch`, `--once` and `--output` were removed: use the bar's interval or pipe
  the output;
- `format` values are `json`, `simple`, `text` and `human`. `ashell` became
  `simple` (the payload is not specific to one bar) and `--details` became
  `--format human`;
- the default format is `human`, so a bare run prints the report. A status bar or a
  script names its format explicitly;
- `--details` is gone: four flags remain (`--config`, `--provider`, `--format`,
  `--version`);
- the monthly window is keyed `1m`, so `5h`, `1w` and `1m` follow one rule;
- `display.reset` is new: `relative` (default) counts down, `absolute` gives a
  timestamp;
- JSON output gained `provider`, `usage`/`remaining`, `reset` and `status`, and lost
  `name`, `alt` and `groups`;
- failures now exit non-zero and print the reason to `stderr`.

## Acknowledgements

Inspired by [doggy8088/codex-reset-checker](https://github.com/doggy8088/codex-reset-checker).

This repository is developed in collaboration with AI.

## License

MIT — see [LICENSE](./LICENSE).
