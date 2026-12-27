package cmd

import (
	"fmt"
	"slices"

	"github.com/spf13/cobra"
)

var shellInitCmd = &cobra.Command{
	Use:       "shell-init [zsh|bash|fish]",
	Short:     "Print shell integration snippet",
	Args:      validateShellArg,
	ValidArgs: []string{"zsh", "bash", "fish"},
	RunE: func(cmd *cobra.Command, args []string) error {
		switch args[0] {
		case "zsh", "bash":
			return writeOutput(cmd.OutOrStdout(), ShellWrapperPosix)
		case "fish":
			return writeOutput(cmd.OutOrStdout(), ShellWrapperFish)
		default:
			return unsupportedShellError(args[0])
		}
	},
}

func validateShellArg(cmd *cobra.Command, args []string) error {
	if err := cobra.ExactArgs(1)(cmd, args); err != nil {
		return err
	}
	if !slices.Contains(cmd.ValidArgs, args[0]) {
		return unsupportedShellError(args[0])
	}
	return nil
}

func unsupportedShellError(shell string) error {
	return fmt.Errorf("unsupported shell %q — use zsh, bash, or fish", shell)
}

// The binary exits with exitExported when stdout holds operations to apply, so the
// wrappers never parse arguments. Any other status prints stdout and is returned.
const ShellWrapperPosix = `
# awsctx shell integration
awsctx() {
  local out line val prev="" msgs="" rc=0
  out="$(AWSCTX_SHELL=1 command awsctx "$@")" || rc="$?"
  if [ "$rc" -ne 10 ]; then
    [ -z "$out" ] || printf '%s\n' "$out"
    return "$rc"
  fi
  # Check that every target variable can be changed before applying anything,
  # so a readonly variable never leaves earlier changes behind.
  while IFS= read -r line; do
    # Exact comparisons also work when bash nocasematch is enabled.
    if [ "${line#export AWS_PROFILE=}" != "$line" ]; then
      ( export AWS_PROFILE= ) || return 1
    elif [ "${line#export AWS_DEFAULT_REGION=}" != "$line" ]; then
      ( export AWS_DEFAULT_REGION= ) || return 1
    elif [ "${line#export AWSCTX_PREVIOUS=}" != "$line" ]; then
      ( export AWSCTX_PREVIOUS= ) || return 1
    elif [ "$line" = 'unset AWS_PROFILE' ]; then
      ( unset AWS_PROFILE ) || return 1
    elif [ "$line" = 'unset AWS_DEFAULT_REGION' ]; then
      ( unset AWS_DEFAULT_REGION ) || return 1
    fi
  done <<< "$out"
  while IFS= read -r line; do
    if [ "${line#export AWS_PROFILE=}" != "$line" ]; then
      export AWS_PROFILE="${line#export AWS_PROFILE=}" || return 1
    elif [ "${line#export AWS_DEFAULT_REGION=}" != "$line" ]; then
      export AWS_DEFAULT_REGION="${line#export AWS_DEFAULT_REGION=}" || return 1
    elif [ "${line#export AWSCTX_PREVIOUS=}" != "$line" ]; then
      val="${line#export AWSCTX_PREVIOUS=}"
      export AWSCTX_PREVIOUS="$val" || return 1
      prev="$val"
    elif [ "$line" = 'unset AWS_PROFILE' ]; then
      unset AWS_PROFILE || return 1
    elif [ "$line" = 'unset AWS_DEFAULT_REGION' ]; then
      unset AWS_DEFAULT_REGION || return 1
    elif [ "${line#status }" != "$line" ]; then
      msgs="${msgs}${line#status }
"
    else
      printf '%s\n' "$line"
    fi
  done <<< "$out"
  # Status is best-effort: a closed stderr must not stop a script that uses set -e.
  [ -z "$msgs" ] || printf '%s' "$msgs" >&2 || :
  if [ -n "$prev" ]; then
    command awsctx __save-previous -- "$prev"
  fi
  # Best-effort: the switch has already succeeded.
  command awsctx skills __update || :
}
`

const ShellWrapperFish = `
# awsctx shell integration
function awsctx --no-scope-shadowing
  # Run the body in a block so its locals never overwrite or leak into the caller's scope,
  # while --no-scope-shadowing lets it detect caller locals that shadow AWS variables.
  begin
    # A local export also works before fish 3.1, which lacks VAR=value prefixes.
    set -lx AWSCTX_SHELL 1
    set -l out (command awsctx $argv)
    set -l rc $status
    if test $rc -ne 10
      test (count $out) -eq 0
      or printf '%s\n' $out
      return $rc
    end
    set -l line
    set -l kv
    set -l blocked 0
    # Check all exports and unsets before changing any variable, so a failure
    # never leaves earlier variables or AWSCTX_PREVIOUS partially updated.
    for line in $out
      switch $line
        case 'export AWS_PROFILE=*' 'export AWS_DEFAULT_REGION=*' 'export AWSCTX_PREVIOUS=*'
          set kv (string split -m 1 '=' -- (string replace 'export ' '' -- $line))
          if set -ql $kv[1]
            echo "warning: $kv[1] is shadowed by a fish local variable. It was not changed." >&2
            set blocked 1
          end
        case 'unset AWS_PROFILE' 'unset AWS_DEFAULT_REGION'
          set -l name (string replace 'unset ' '' -- $line)
          if set -qlx $name
            echo "warning: $name=$$name is still set by a fish local variable." >&2
            set blocked 1
          else if set -qUx $name
            # Universal variables are permanent and shared by all shells, so never erase them.
            # fish cannot hide an exported one from commands, so report that it is still in effect.
            if set -qg $name; or set -ql $name
              echo "warning: $name is set by a fish universal variable. To remove it from all shells: set -eU $name" >&2
            else
              echo "warning: $name=$$name is still set by a fish universal variable. To remove it from all shells: set -eU $name" >&2
            end
            set blocked 1
          end
      end
    end
    if test $blocked -ne 0
      return 1
    end
    set -l prev ""
    set -l msgs
    for line in $out
      switch $line
        case 'export AWS_PROFILE=*' 'export AWS_DEFAULT_REGION=*'
          set kv (string split -m 1 '=' -- (string replace 'export ' '' -- $line))
          set -gx -- $kv[1] $kv[2]
        case 'export AWSCTX_PREVIOUS=*'
          set kv (string split -m 1 '=' -- (string replace 'export ' '' -- $line))
          set -gx -- $kv[1] $kv[2]
          set -- prev $kv[2]
        case 'unset AWS_PROFILE' 'unset AWS_DEFAULT_REGION'
          set -eg (string replace 'unset ' '' -- $line)
        case 'status *'
          set -a -- msgs (string replace 'status ' '' -- $line)
        case '*'
          printf '%s\n' "$line"
      end
    end
    test (count $msgs) -eq 0
    or printf '%s\n' $msgs >&2
    if test -n "$prev"
      command awsctx __save-previous -- "$prev"
    end
    # Best-effort: the switch has already succeeded.
    command awsctx skills __update
    or true
  end
end
`

func init() {
	rootCmd.AddCommand(shellInitCmd)
}
