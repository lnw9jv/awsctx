# awsctx

Switch AWS profiles inspired by [kubectx](https://github.com/ahmetb/kubectx) — fast, fuzzy, minimal dependencies.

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
```

## Install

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

## Usage

| Command | Description |
|---|---|
| `awsctx` | Open interactive fuzzy picker (fzf, bundled in the binary) |
| `awsctx <profile>` | Switch to named profile |
| `awsctx -p <profile>` / `awsctx --profile <profile>` | Switch to named profile (flag form; tab-completes profiles) |
| `awsctx -` | Switch to previous profile |
| `awsctx -c` | Print current profile |
| `awsctx -u` | Unset `AWS_PROFILE` and `AWS_DEFAULT_REGION` |
| `awsctx -r <region>` | Set `AWS_DEFAULT_REGION` (tab-completes all AWS regions). Up to 63 letters, digits, and inner hyphens, not all digits, as the AWS CLI accepts, e.g. `us-east-1` |
| `awsctx -p <profile> -r <region>` | Switch profile and set region in one command |
| `awsctx list-profile` / `awsctx ls` | List all profiles with account IDs |
| `awsctx shell-init zsh\|bash\|fish` | Print shell integration snippet |
| `awsctx completion zsh\|bash\|fish` | Print completion script |
| `awsctx --version` | Print version |

If a profile name matches a subcommand such as `ls` or `help`, use `-p` even when other flags come first. For example, `awsctx -r us-east-1 -p ls` selects the `ls` profile and sets the region.

### Shell completion

```bash
# zsh
awsctx completion zsh > "${fpath[1]}/_awsctx"

# bash
awsctx completion bash > /etc/bash_completion.d/awsctx

# fish
awsctx completion fish > ~/.config/fish/completions/awsctx.fish
```

## How it works

`awsctx` reads profiles from `~/.aws/config` (or `$AWS_CONFIG_FILE`). In `AWS_CONFIG_FILE`, references of the form `$VAR` and `${VAR}` expand when the variable is set, and unset references stay in the path. A standalone `~` or a leading `~/` expands when your home directory is an absolute path. Forms such as `~user` stay literal.

When you switch, `awsctx` prints allowlisted `export`/`unset` operations to stdout. The shell wrapper parses those operations without evaluating their values as shell code, then applies them to the current shell. The previous profile is saved to `~/.cache/awsctx/previous`.

## Requirements

- Go 1.26.12 or newer to build (the version in `go.mod`).
- `~/.aws/config` with `[profile <name>]` sections

The fuzzy picker uses [fzf](https://github.com/junegunn/fzf), embedded as a Go library and compiled into the binary — no separate `fzf` install is required.

The picker ignores `FZF_DEFAULT_OPTS` and `FZF_DEFAULT_OPTS_FILE` so global settings cannot select a profile automatically or change its output.

Integration tests use Python 3's standard-library PTY support to exercise selection, cancellation, and clean stdout in a real terminal. Install Python 3 alongside bash, zsh, and fish to run all shell and picker checks with `make test-integration`.
