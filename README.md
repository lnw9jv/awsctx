# awsctx

[![CI](https://github.com/lnw9jv/awsctx/actions/workflows/test.yml/badge.svg?branch=main)](https://github.com/lnw9jv/awsctx/actions/workflows/test.yml)
[![Release](https://img.shields.io/github/v/release/lnw9jv/awsctx)](https://github.com/lnw9jv/awsctx/releases/latest)
[![Downloads](https://img.shields.io/github/downloads/lnw9jv/awsctx/total)](https://github.com/lnw9jv/awsctx/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Switch AWS profiles and regions in Bash, Zsh, or Fish. Pick a profile with the built-in fuzzy finder or switch by name. Inspired by [kubectx](https://github.com/ahmetb/kubectx).

![awsctx lists three example profiles, switches to staging in ap-southeast-1, then returns to dev while keeping the region](docs/demo.gif)

[Installation](#install) · [Usage](#usage) · [Changelog](CHANGELOG.md) · [Security](SECURITY.md)

```
awsctx                        # interactive picker
awsctx dev                    # switch to profile "dev"
awsctx -p dev                 # switch to profile "dev" (flag form)
awsctx -                      # switch to previous profile
awsctx -c                     # show current profile
awsctx -u                     # unset AWS_PROFILE and AWS_DEFAULT_REGION
awsctx -r us-east-1           # set AWS_DEFAULT_REGION
awsctx -p dev -r ap-southeast-1  # switch profile and set region
awsctx list-profile           # list all profiles with account IDs
awsctx ls                     # same as list-profile
awsctx doctor                 # check the local setup
```

## Install

### Homebrew

Install on macOS or Linux (ARM64 or x86-64):

```bash
brew install lnw9jv/tap/awsctx
```

Homebrew installs the [completion scripts](#shell-completion) for Bash, Zsh and Fish.
Complete the [shell integration](#shell-integration-required) below to enable profile switching.
Use `brew upgrade awsctx` for updates and `brew uninstall awsctx` to remove it.

### Download a release

Download the archive for your platform and `checksums.txt` from [GitHub Releases](https://github.com/lnw9jv/awsctx/releases).
Choose `darwin` for macOS or `linux` for Linux, and `arm64` for Apple Silicon or ARM64, or `amd64` for x86-64.

For example, on Apple Silicon, replace the example version with the downloaded version and run in the download directory:

```bash
bash -ec '
archive=awsctx_1.2.3_darwin_arm64.tar.gz
grep -F "  $archive" checksums.txt | shasum -a 256 -c -
tmpdir=$(mktemp -d)
cleanup() { rm -rf "$tmpdir"; }
trap cleanup EXIT
tar -xzf "$archive" -C "$tmpdir" awsctx
sudo install -m 755 "$tmpdir/awsctx" /usr/local/bin/awsctx
'
```

Continue with shell integration below.

### Build from source

```bash
git clone https://github.com/lnw9jv/awsctx
cd awsctx
make build
sudo make install   # copies binary to /usr/local/bin
```

### Shell integration (required)

Without the shell wrapper, `awsctx` prints the export statement but cannot set the variable in your shell.

**zsh / bash** — add to `~/.zshrc` or `~/.bashrc`:

```bash
eval "$(awsctx shell-init zsh)"   # or bash
```

**fish** — add to `~/.config/fish/config.fish`:

```fish
awsctx shell-init fish | source
```

### Agent skill (optional)

The [awsctx skill](skills/awsctx/SKILL.md) helps coding agents select
AWS profiles and regions. Install the CLI separately. A switch in an agent's
shell cannot change your terminal's environment.

#### Install from the binary (offline)

Run one of these commands as your normal user. The skill matches the installed
CLI version and requires no Node.js or network access.

```bash
awsctx skills install                     # Codex, ~/.agents/skills/awsctx/
awsctx skills install --agent claude-code # Claude Code, ~/.claude/skills/awsctx/
```

Use the same agent ID for `awsctx skills install --agent` and `npx skills add -a`.
Agents sharing a directory need only one installation. The offline installer
uses these default locations under your home directory.

| Agent ID | Skills directory |
|---|---|
| `codex` (default), `cline`, `cursor`, `gemini-cli`, `github-copilot`, `kiro-cli`, `opencode`, `roo`, `windsurf` | `~/.agents/skills` |
| `claude-code` | `~/.claude/skills` |
| `antigravity` | `~/.gemini/config/skills` |
| `continue` | `~/.continue/skills` |

Running the command again leaves an identical file alone. If you have an AWS
profile named `skills` or `doctor`, select it with `-p`, e.g. `awsctx -p skills`.

#### Update the skill

Upgrading the binary does not change installed skills. Compare and update them with:

```bash
awsctx skills status --all              # Not installed, Up to date, Outdated or Modified
awsctx skills update                    # Codex, or choose with --agent <id>
awsctx skills update --all              # every installed skill
awsctx skills update --auto --all       # also update them automatically from now on
awsctx skills update --auto=false --all # stop automatic updates
```

`Modified` means that you edited the file or that it comes from a version this
binary does not know, such as a newer one. `update` leaves it alone and fails.
Add `--force` to overwrite it.

Automatic updates are off by default. When enabled, the next successful switch
(`awsctx`, `awsctx <profile>`, `-`, `-u` or `-r`) after an upgrade updates
outdated skills. It needs no network access, never overwrites a modified skill
or reinstalls a removed one, and only prints a warning if it fails. Restart
shells that were opened with awsctx 0.1.0, or they will not run it. Agents that
share a directory share the setting. It is saved in
`$XDG_CONFIG_HOME/awsctx/config.json`, or `~/.config/awsctx/config.json`.

#### Install with the Skills CLI

With Node.js and npm installed, choose the agent you use. These commands
install a user-wide copy from the repository's default branch, which may
differ from your CLI release.

```bash
npx skills add lnw9jv/awsctx --skill awsctx -g -a codex --copy
npx skills add lnw9jv/awsctx --skill awsctx -g -a claude-code --copy
```

From the repository root, replace `lnw9jv/awsctx` with `.` to install from the
local checkout. After installation, start a new session and ask the agent to
list your AWS profiles with awsctx.

#### Install from a release archive

Download `awsctx_1.2.3_skills.tar.gz` and `checksums.txt` from the same
[release](https://github.com/lnw9jv/awsctx/releases). Replace the example
version below and set `dest` to the skills directory from the table above.
This replaces any existing awsctx skill at that destination.

```bash
bash -ec '
archive=awsctx_1.2.3_skills.tar.gz
dest="$HOME/.agents/skills"
grep -F "  $archive" checksums.txt | shasum -a 256 -c -
mkdir -p "$dest"
tar -xzf "$archive" -C "$dest" awsctx/SKILL.md
'
```

From a source checkout, copy the `skills/awsctx` directory into
your agent’s skills directory instead. Start a new agent session
and ask it to list your AWS profiles with awsctx.

## Usage

| Command | Description |
|---|---|
| `awsctx` | Open interactive fuzzy picker (fzf, bundled in the binary) |
| `awsctx <profile>` | Switch to named profile |
| `awsctx -p <profile>` / `awsctx --profile <profile>` | Switch to named profile (flag form; tab-completes profiles) |
| `awsctx -` | Switch to the previous profile of this shell |
| `awsctx -c` | Print current profile |
| `awsctx -u` | Unset `AWS_PROFILE` and `AWS_DEFAULT_REGION` |
| `awsctx -r <region>` | Set `AWS_DEFAULT_REGION` (tab-completes all AWS regions). Up to 63 letters, digits, and inner hyphens, not all digits, as the AWS CLI accepts, e.g. `us-east-1` |
| `awsctx -p <profile> -r <region>` | Switch profile and set region in one command |
| `awsctx list-profile` / `awsctx ls` | List all profiles with account IDs |
| `awsctx shell-init zsh\|bash\|fish` | Print shell integration snippet |
| `awsctx doctor` | Check shell integration, AWS files, environment variables, state and agent skills. Changes nothing, does not contact AWS, and returns 1 if it finds an error |
| `awsctx skills install [--agent <id>]` | Install the bundled agent skill |
| `awsctx skills status [--agent <id> \| --all]` | Compare installed skills with the bundled one |
| `awsctx skills update [--agent <id> \| --all] [--force] [--auto]` | Update installed skills. `--auto` [keeps them updated](#update-the-skill), `--auto=false` stops that |
| `awsctx completion zsh\|bash\|fish` | Print completion script |
| `awsctx --version` | Print version |

If a profile name matches a subcommand such as `ls` or `help`, use `-p` even when other flags come first. For example, `awsctx -r us-east-1 -p ls` selects the `ls` profile and sets the region.

### Shell completion

#### Homebrew installation

Homebrew installs the scripts automatically. Skip the manual steps below.
For Bash, enable `bash-completion` if it isn't already loaded. With Homebrew
Bash 5.2+, run `brew install bash-completion@2` once and add this to `~/.bashrc`:

```bash
source "$(brew --prefix)/etc/profile.d/bash_completion.sh"
```

For Zsh, load Homebrew’s shell environment before initializing completion so
Zsh can find the installed scripts. If your configuration or framework (such as
Oh My Zsh) already runs `compinit`, skip this step. Otherwise, add these lines
to `~/.zshrc`:

```zsh
autoload -Uz compinit
compinit
```

#### Manual installation

Add the line for your shell to its startup file. These commands load completions
for the current binary without writing to system directories.

**Bash** — in `~/.bashrc`, after loading `bash-completion`:

```bash
source <(awsctx completion bash)
```

**Zsh** — in `~/.zshrc`, after `compinit`:

```zsh
source <(awsctx completion zsh)
```

**Fish** — in `~/.config/fish/config.fish`:

```fish
awsctx completion fish | source
```

Restart your shell and type `awsctx -p ` followed by Tab to see matching profiles.

## How it works

`awsctx` reads profiles from `~/.aws/config` (or `$AWS_CONFIG_FILE`) and `~/.aws/credentials` (or `$AWS_SHARED_CREDENTIALS_FILE`). Only one of the files has to exist. In both variables, references of the form `$VAR` and `${VAR}` expand when the variable is set, and unset references stay in the path. A standalone `~` or a leading `~/` expands when your home directory is an absolute path. Forms such as `~user` stay literal.

When you switch, `awsctx` prints allowlisted `export`/`unset` operations to stdout. The shell wrapper parses those operations without evaluating their values as shell code, then applies them to the current shell.

Each shell remembers its own previous profile in `AWSCTX_PREVIOUS`. A shell that has not switched yet uses the last one saved by any shell in `~/.cache/awsctx/previous`. After the first switch, `awsctx -` never uses a profile from another shell.

Some variables take priority over the ones `awsctx` sets. It never changes them, but reports them on stderr:

- `AWS_ACCESS_KEY_ID` overrides `AWS_PROFILE`.
- `AWS_DEFAULT_PROFILE` overrides `AWS_PROFILE` in some SDKs, such as the one for Python.
- `AWS_REGION` overrides `AWS_DEFAULT_REGION`.
- A region that is already set stays in effect when you switch profiles without `-r`. Run `awsctx -u` first to clear `AWS_DEFAULT_REGION`.

`awsctx -u` also reports the first three when they are still set.

In fish, `awsctx` does not modify local variables (`set -l` / `set -lx`) that shadow the AWS variables, and `awsctx -u` does not erase universal variables (`set -Ux`), because they are permanent and shared by all shells. When a local variable blocks a change, or an exported local or universal variable is still in effect after `-u`, it prints a warning and returns 1.

## Requirements

- macOS or Linux. Windows is not supported, and the source does not build there.
- Go 1.26.12 or newer to build (the version in `go.mod`).
- `~/.aws/config` with `[profile <name>]` sections, or `~/.aws/credentials` with `[<name>]` sections. In `~/.aws/config`, quote names that contain spaces, as the AWS CLI requires: `[profile "my team"]`

The fuzzy picker uses [fzf](https://github.com/junegunn/fzf), embedded as a Go library and compiled into the binary — no separate `fzf` install is required.

The picker ignores `FZF_DEFAULT_OPTS` and `FZF_DEFAULT_OPTS_FILE` so global settings cannot select a profile automatically or change its output.

Integration tests use Python 3's standard-library PTY support to exercise selection, cancellation, and clean stdout in a real terminal. Install Python 3 alongside bash, zsh, and fish to run all shell and picker checks with `make test-integration`.

## Verifying release provenance

For releases with GitHub build provenance, verify the downloaded archive
with `gh attestation verify "$archive" --repo lnw9jv/awsctx` before installation.

For releases with a software bill of materials (SBOM), each binary archive
has a matching `.spdx.json` file generated by Syft from the packaged Go binary.
Download it alongside the archive and `checksums.txt`. With `archive` set to
the archive filename, check the SBOM's checksum and provenance, then verify
the archive's SBOM attestation:

```sh
sbom="${archive%.tar.gz}.spdx.json"
grep -F "  $sbom" checksums.txt | shasum -a 256 -c -
gh attestation verify "$sbom" --repo lnw9jv/awsctx
gh attestation verify "$archive" --repo lnw9jv/awsctx --predicate-type https://spdx.dev/Document/v2.3
```

## Maintaining the Homebrew tap

Restrict the `homebrew` environment to the `main` branch and `v*` tags.
Set `HOMEBREW_TAP_TOKEN` as a secret of that environment in
`lnw9jv/awsctx` to a fine-grained token with **Contents: Read and write**
on `lnw9jv/homebrew-tap` only. The release workflow creates or updates
`Formula/awsctx.rb` on the tap's `main` branch from the published checksums.
If this job fails, fix the cause and re-run only the failed job.

The **Check Homebrew tap token** workflow runs Mondays at 02:17 UTC and can
also be run manually on `main`. It fails if the token expires within 14 days
or GitHub cannot confirm its expiration. Enable GitHub Actions failure
notifications to receive reminders. After rotating the token, update the
secret and run the check again.

Dependabot checks Go modules and GitHub Actions weekly. Release notes use
[the Markdown template](.github/release-notes.md) followed by GitHub's
automatically generated notes.
