# AGENTS.md

Guidance for coding agents. `CLAUDE.md` imports this file — edit here only.

## Commands

```bash
make build                                       # ./awsctx; version from git describe via -ldflags "-X main.version=…"
make test                                        # go test ./...
make test-integration                            # go test -tags integration ./...
go test ./cmd/ -run TestSwitchProfileWithRegion  # single test
go vet ./...                                     # no lint target
```

`make install` moves the binary to /usr/local/bin — only when asked. Go: the version in `go.mod` or newer.

**Test tools.** Locally, shell tests skip if `bash`, `zsh`, or `fish` is unavailable. The picker test skips if `python3` is missing or its initial PTY check fails. CI uses Bash from the Ubuntu runner and installs `zsh`, `fish`, and `python3`. CI sets `AWSCTX_REQUIRE_TOOLS=1` so missing tools or an unavailable PTY fail the tests. Use `AWSCTX_REQUIRE_TOOLS=1 make test-integration` to run with the same requirement locally, or `go test -v` to see skips.

## How it works

A child process can't change its parent shell's env, so `awsctx` prints lines on stdout and the wrapper from `awsctx shell-init zsh|bash|fish` (`cmd/shell_init.go`) applies them. The wrapper does **not** eval: it reads line by line and acts only on

- `export AWS_PROFILE=…` · `export AWS_DEFAULT_REGION=…` · `unset AWS_PROFILE` · `unset AWS_DEFAULT_REGION`

Any other line is printed back to the user. Passthrough (output not parsed): `completion`, `shell-init`, `list-profile`/`ls`, `help`, `__complete`/`__completeNoDesc` (Cobra's completion entry points), `-c`, `-h`, `-v`. The wrappers skip the value after `-p`/`--profile`/`-r`/`--region`, so `awsctx -p -h` switches to profile `-h` instead of passing through.

### stdout contract (critical)

- On switch paths stdout carries only the four lines above. Errors and best-effort status messages go to stderr. Use `writeStatus` for status messages and warnings after writing exports.
- Values land verbatim in the env. `validateExportValue` (`cmd/output.go`) rejects control characters — a newline would smuggle in a second line. Every new exported value must pass through it. `profileExport` and `regionExport` validate their values before building export lines.
- A new variable means updating both wrappers (POSIX and fish) and their tests.

### Layout

- `main.go` — `version` var (default `"dev"`) → `cmd.Execute(version)`.
- `cmd/root.go` — `validateRootArgs`, then dispatch: unset, current, `-` (previous), region-only, direct switch, picker.
- `cmd/switch.go` — `switchProfile` checks the profile, writes the exports, saves the previous profile, and reports the switch on stderr.
- `cmd/output.go` — `writeOutput` (errors on short write), `writeStatus` (best-effort stderr), `statusMessage`, `validateExportValue`.
- `cmd/list-profile.go` — `list-profile` (alias `ls`): profiles + account IDs, current marked `*`, unknown account `-`.
- `cmd/shell_init.go` — wrapper snippets as string constants. `cmd/completion.go` — Cobra completion.
- `internal/aws` — parses `$AWS_CONFIG_FILE` or `~/.aws/config` in one `bufio.Scanner` pass (no INI library). It expands `$VAR` and `${VAR}` for set variables in `AWS_CONFIG_FILE` and preserves unset references. It expands `~` or a leading `~/` only when the current user's home directory is an absolute path. Forms such as `~user` stay literal. `[default]` and `[profile foo]` are profiles; other sections (`[sso-session …]`) are ignored. Account ID: `sso_account_id` → `account_id` → account segment of `role_arn`. Only full-line `#`/`;` comments are skipped; inline comments stay in the value.
- `internal/state` — previous profile at `$AWSCTX_STATE_DIR/previous` (default `~/.cache/awsctx/previous`), written atomically (temp file + rename, dir 0700). Resolving the directory requires `AWSCTX_STATE_DIR` or an absolute home directory. A relative `AWSCTX_STATE_DIR` is used as given (relative to the current directory) on purpose: the user set it explicitly.
- `internal/picker` — fzf compiled in (`github.com/junegunn/fzf/src`; no external fzf). `guardStdout()` points `os.Stdout` at `/dev/tty` (fallback stderr) during `fzf.Run` so fzf never writes to protocol stdout. Exit 130 → "cancelled", 1 → "no profile selected".

### Flag rules (`validateRootArgs`)

- Profile via positional arg or `-p` (only `-p` gets completion) — not both, neither empty.
- `-r <region>` alone sets only `AWS_DEFAULT_REGION`; with a profile it is exported after `AWS_PROFILE`. The region must pass `regionPattern`/`allDigits`, which match botocore's `validate_region_name`. Flag conflicts are reported before empty or invalid values.
- `-u` unsets both vars and conflicts with a positional profile, `-p`, or `-r`.
- `-c` prints `$AWS_PROFILE` (or `none`) and conflicts with a positional profile, `-p`, `-r`, or an enabled `-u`.
- Explicit `false` values disable `-c` and `-u` for argument validation.
- `-` switches to the previous profile and re-checks that it still exists.

## Testing

- Unit tests sit beside the code as `*_test.go`, named `TestBehavior`. Every behavior change gets a regression test.
- Integration tests live in `integration_test.go` under the `integration` build tag. `TestMain` builds the binary once for the suite. Set **both** `AWS_CONFIG_FILE` and `AWSCTX_STATE_DIR` to temporary paths when running it from a test.

## Style

`gofmt` every changed file. Wrap errors with `%w`. Cobra commands live in `cmd/`. No new dependency for what the stdlib does.

## Commits & PRs

Imperative subjects (`Add …`, `Fix …`); explain non-obvious tradeoffs in the body. PRs: user-visible change, tests run, before/after terminal output when shell output changes. Never commit AWS credentials, real account config, or state files.

## graphify (local, optional)

`graphify-out/` is gitignored and may not exist. When `graphify-out/graph.json` exists: run `graphify query "<q>"` / `path` / `explain` before broad grep or file reading, and `graphify update .` after code changes.
