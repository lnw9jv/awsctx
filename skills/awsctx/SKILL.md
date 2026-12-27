---
name: awsctx
description: Use awsctx to list AWS profiles, inspect or switch the selected profile, or change the default region. Use for local profile selection, not credential setup or AWS resource management.
---

# awsctx

Run `command -v awsctx` to check availability. Use `awsctx ls` to find the
requested profile. Account IDs in this list come from local configuration.
`awsctx -c` reports AWS_PROFILE or `none`, not the effective AWS identity.

For a single AWS CLI command, pass the requested `--profile` and, if specified,
`--region` directly. For a persistent switch, run the following in the user's
target shell with the awsctx wrapper loaded. A child shell cannot change its
parent. If you only have isolated shell calls, give the user the command to run.

- Switch to a listed profile with `awsctx -p "dev"`. Add `-r ap-southeast-1` to set both.
- Set only AWS_DEFAULT_REGION with `awsctx -r ap-southeast-1`.
- Return to the previous profile with `awsctx -`.
- Clear AWS_PROFILE and AWS_DEFAULT_REGION with `awsctx -u`.

Avoid the interactive picker in automation. For dependent commands in a fresh
Bash script, pass the profile as a single argument (e.g. `bash switch.sh 'team dev'`).
Keep dependent commands in that script after the checks. Never evaluate switch output.

```bash
profile="${1:?Pass the AWS profile as the first argument}"
wrapper=$(awsctx shell-init bash) || exit 1
[ -n "$wrapper" ] || exit 1
eval "$wrapper" || exit 1
declare -F awsctx >/dev/null || exit 1
awsctx -p "$profile" || exit 1
[ "${AWS_PROFILE-}" = "$profile" ] || exit 1
```

If a switch does not take effect, run `awsctx doctor`. It checks shell
integration, AWS files, overriding variables and this skill without changing
anything or contacting AWS. Report what it finds before fixing it.
Its shell integration result only covers the shell that runs it. In an isolated
shell call, "Shell wrapper not detected" says nothing about the user's terminal.
`awsctx skills status` shows whether this skill matches the installed CLI, and
`awsctx skills update` updates it. Only use `--force`, which discards local
edits, or `--auto` when the user asks for it.

Check warnings about overriding credentials or regions. Before an authorized
AWS write, verify the intended account and role with `aws sts get-caller-identity`
using the same environment and profile flags as the write. Stop on a mismatch.
Never print credential files, access keys or session tokens.
