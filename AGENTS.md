# AGENTS.md

Guidance for coding agents. `CLAUDE.md` imports this file — edit here only.

## Commands

```bash
make build                                       # ./awsctx; version from git describe via -ldflags "-X main.version=…"
make test                                        # go test ./...
make test-integration                            # go test -count=1 -tags integration ./...; the cache misses code changes, keep -count=1
go test ./cmd/ -run TestSwitchProfileWithRegion  # single test
go vet ./...                                     # no lint target
```

`make install` copies the built binary to /usr/local/bin — only when asked. It does not build, so `sudo make install` never runs Go as root. Go: the version in `go.mod` or newer.

**Test tools.** Shell tests skip if `bash`, `zsh`, or `fish` is unavailable. The picker test skips if `python3` is missing or its initial PTY check fails. CI (`.github/workflows/test.yml`) runs on Linux and macOS. Run `AWSCTX_REQUIRE_TOOLS=1 make test-integration` before committing: it makes missing tools or an unavailable PTY fail the tests instead of skipping them. Use `go test -v` to see skips.

## How it works

A child process can't change its parent shell's env, so `awsctx` prints lines on stdout and the wrapper from `awsctx shell-init zsh|bash|fish` (`cmd/shell_init.go`) applies them. The wrapper does **not** eval and never looks at the arguments. It runs the binary with `AWSCTX_SHELL=1` and checks the exit code:

- **10** (`exitExported`): stdout holds operations. The wrapper reads it line by line, applies the lines below, prints any other line, and returns 0. Before applying anything, the POSIX wrapper checks every target variable in a subshell so a readonly variable fails without leaving partial changes. The fish wrapper runs with `--no-scope-shadowing` and wraps its body in `begin...end` so it sees caller locals without overwriting or leaking its own: before applying anything it checks every `export` (shadowed by a local variable) and `unset` (exported local or universal variable still in effect), warns, and returns 1 if any is blocked. When all operations succeed with a non-empty `AWSCTX_PREVIOUS`, both wrappers persist the fallback previous profile afterward via the hidden `__save-previous -- <profile>` subcommand so failed switches never overwrite it. They then run the hidden `skills __update`, whose failure never changes the return code.
- **Anything else**: the wrapper prints stdout unchanged and returns the code.

The operations are `export AWS_PROFILE=…` · `export AWS_DEFAULT_REGION=…` · `export AWSCTX_PREVIOUS=…` · `unset AWS_PROFILE` · `unset AWS_DEFAULT_REGION` · `status …` (printed to stderr only after all env changes succeed).

Without `AWSCTX_SHELL=1` the binary exits 0 after a switch and does not print `AWSCTX_PREVIOUS`. Wrappers loaded from older versions rely on this.

### stdout contract (critical)

- On switch paths stdout carries only the operations above. Write them with `writeExports`, which makes `Execute` exit with 10. Errors go to stderr; when `AWSCTX_SHELL=1`, status messages and warnings are emitted via `formatStatusLines` (which strips control characters) as `status …` lines so the wrapper prints them to stderr only after all env changes succeed. Use `writeStatus` for direct (unwrapped) calls.
- Values land verbatim in the env. `validateExportValue` (`cmd/output.go`) rejects control characters — a newline would smuggle in a second line. Every new exported value must pass through it. `profileExport` and `regionExport` validate their values before building export lines.
- A new variable means updating both wrappers (POSIX and fish) and their tests.
- The POSIX wrapper must hold under zsh `globsubst` and bash `nocasematch`: quote every expansion, including assignments, and compare with `[ ]`, not `case`. The wrapper tests run under both options.

### Layout

- `main.go` — `version` var (default `"dev"`) → `cmd.Execute(version)`.
- `cmd/root.go` — `validateRootArgs`, then dispatch: unset, current, `-` (previous), region-only, direct switch, picker.
- `cmd/switch.go` — `switchProfile` checks the profile, writes the exports, saves the previous profile, and reports the switch on stderr.
- `cmd/output.go` — `writeOutput` (errors on short write), `writeExports`, `environmentNotes` (variables that override the selection), `remainingNote` (variables still in effect after `-u`), `writeStatus` (best-effort stderr), `statusMessage`, `validateExportValue`.
- `cmd/list-profile.go` — `list-profile` (alias `ls`): profiles + account IDs, current marked `*`, unknown account `-`.
- `cmd/skills.go` — `skills install|status|update` and `autoUpdateSkills`, which runs only after a successful switch, never for `-c` or other subcommands: from the root command's `PostRun` without a wrapper, or from the hidden `skills __update`, which the wrapper calls after applying the switch. Wrappers from 0.1.0 do not call it. Its warnings go to stderr and never change the exit code.
- `cmd/doctor.go` — read-only checks. Must not write files, contact AWS, or print parse errors, which quote the AWS files. Exits 1 only on `[FAIL]`.
- `internal/skills` — agent paths, inspection, install, atomic update (`skills.go`) and the auto-update setting in `$XDG_CONFIG_HOME/awsctx/config.json`, default `~/.config` (`config.go`). Agents sharing a path share one location ID, e.g. `codex` for `.agents`. All skill access goes through `os.Root` on the home directory. An invalid config is never overwritten.
- `cmd/shell_init.go` — wrapper snippets as string constants. `cmd/completion.go` — Cobra completion.
- `internal/aws` — parses `$AWS_CONFIG_FILE` or `~/.aws/config`, then `$AWS_SHARED_CREDENTIALS_FILE` or `~/.aws/credentials`, with a `bufio.Scanner` (no INI library). One of the files may be missing. Credentials profiles are added after the config profiles. When a profile is in both files, credentials keys override config keys, as in the AWS CLI. It expands `$VAR` and `${VAR}` for set variables in both overrides and preserves unset references. It expands `~` or a leading `~/` only when the current user's home directory is an absolute path. Forms such as `~user` stay literal. In the config file, `[default]`, `[profile foo]` and `[profile "foo"]` are profiles; other sections (`[sso-session …]`) are ignored, and so are `[ default ]`, `[ profile foo ]` and `[profile foo bar]`, as in the AWS CLI. When two sections give the same name, the last one replaces the first, but repeating the same header, or a key inside one section, is an error, as in the AWS CLI. Keys in `[DEFAULT]` apply to every section of the same file that does not set them. Names follow shell quoting: `[profile "foo bar"]` or `[profile foo\ bar]`. In the credentials file, every section except `[DEFAULT]` is a profile and spaces inside the brackets belong to the name. A header ends at the last `]` on the line and the rest is ignored, as in the AWS CLI. So `[profile dev] # see [wiki]` is not a profile. Account ID: account segment of `role_arn` → `sso_account_id` → `aws_account_id` → `account_id` (AWS tools assume the role first). Keys use `=` or `:`. A line indented deeper than the key above it belongs to that key (`s3 =` blocks) and is skipped. Only full-line `#`/`;` comments are skipped; inline comments stay in the value.
- `internal/state` — fallback previous profile, shared by all shells (only used while `AWSCTX_PREVIOUS` is unset; set but empty means this shell has no previous profile), at `$AWSCTX_STATE_DIR/previous` (default `~/.cache/awsctx/previous`), written atomically (temp file + rename, dir 0700). Resolving the directory requires `AWSCTX_STATE_DIR` or an absolute home directory. A relative `AWSCTX_STATE_DIR` is used as given (relative to the current directory) on purpose: the user set it explicitly.
- `internal/picker` — fzf compiled in (`github.com/junegunn/fzf/src`; no external fzf). `guardStdout()` points `os.Stdout` at `/dev/tty` (fallback stderr) during `fzf.Run` so fzf never writes to protocol stdout. Exit 130 → "cancelled", 1 → "no profile selected".

### Flag rules (`validateRootArgs`)

- Profile via positional arg or `-p` (only `-p` gets completion, without the name `-` and names that Cobra would alter: outer spaces or control characters) — not both, neither empty.
- `-r <region>` alone sets only `AWS_DEFAULT_REGION`; with a profile it is exported after `AWS_PROFILE`. The region must pass `regionPattern`/`allDigits`, which match botocore's `validate_region_name`. Flag conflicts are reported before empty or invalid values.
- `-u` unsets both vars, saves the previous profile, and conflicts with a positional profile, `-p`, or `-r`.
- `-c` prints `$AWS_PROFILE` (or `none`) and conflicts with a positional profile, `-p`, `-r`, or an enabled `-u`.
- Explicit `false` values disable `-c` and `-u` for argument validation.
- `-` switches to the previous profile and re-checks that it still exists.

### Changing SKILL.md

Append the new SHA-256 to `published` in `internal/skills/skills.go` (a test fails until you do). Keep every entry that has been merged or released. Without it, users of that version see `Modified` and get no updates. Replace only a last entry that was never merged.

## Testing

- Unit tests sit beside the code as `*_test.go`, named `TestBehavior`. Every behavior change gets a regression test.
- Integration tests live in `integration_test.go` under the `integration` build tag. `TestMain` builds the binary once for the suite. `TestMain` here and in `cmd/` clears the AWS variables and points `AWS_CONFIG_FILE`, `AWS_SHARED_CREDENTIALS_FILE`, `AWSCTX_STATE_DIR` and `XDG_CONFIG_HOME` at temporary paths. Never read or write the real ones.

## Style

`gofmt` every changed file. Wrap errors with `%w`. Cobra commands live in `cmd/`. No new dependency for what the stdlib does.

## Branches, commits & PRs

Before the first edit of a task, create a branch for it from an up-to-date `main` (`git switch -c <short-task-name>`). Never work on `main` directly. If you are already on the branch for that task, stay on it.

Imperative subjects (`Add …`, `Fix …`); explain non-obvious tradeoffs in the body. PRs: user-visible change, tests run, before/after terminal output when shell output changes. Never commit AWS credentials, real account config, or state files.

## graphify (local, optional)

`graphify-out/` is gitignored and may not exist. When `graphify-out/graph.json` exists: run `graphify query "<q>"` / `path` / `explain` before broad grep or file reading, and `graphify update .` after code changes.
