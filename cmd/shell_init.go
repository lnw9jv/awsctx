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

const ShellWrapperPosix = `
# awsctx shell integration
# Quote assignments so zsh globsubst leaves =false and =0 intact.
_awsctx_passthrough() {
  local arg head rest skip_value
  local show_current=0 show_help=0 show_version=0
  # Cobra finds the first positional before pflag expands short groups.
  skip_value=0
  for arg in "$@"; do
    if [ "$skip_value" -eq 1 ]; then
      skip_value=0
      continue
    fi
    case "$arg" in
      --) break ;;
      completion|shell-init|list-profile|ls|help|__complete|__completeNoDesc)
        return 0
        ;;
      # Cobra registers help and version only after command discovery.
      -c|-u|--current|--unset|-*=*) continue ;;
      # Literal ASCII letters and digits need no subshell or locale-dependent range.
      --*|-[abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789]) skip_value=1 ;;
      # ? matches one character. Count bytes in the C locale because Cobra
      # skips the next argument only when the short flag is exactly two bytes.
      -?)
        if [ "$(LC_ALL=C; printf '%s' "${#arg}")" = 2 ]; then
          skip_value=1
        fi
        ;;
      -*|'') continue ;;
      *) break ;;
    esac
  done

  # Parse flag values independently. Here -cp consumes the next argument.
  skip_value=0
  for arg in "$@"; do
    if [ "$skip_value" -eq 1 ]; then
      skip_value=0
      continue
    fi
    case "$arg" in
      --) break ;;
      -p|--profile|-r|--region) skip_value=1; continue ;;
      --help|--help=*) arg="-h${arg#--help}" ;;
      --version|--version=*) arg="-v${arg#--version}" ;;
      --current|--current=*) arg="-c${arg#--current}" ;;
    esac
    case "$arg" in
      -[!-]*)
        # The first p or r consumes the rest of the group or the next argument.
        head="${arg%%[=pr]*}"
        # pflag ignores the rest of a short-flag group starting at test.
        head="${head%%test.*}"
        rest="${arg#"$head"}"
        # Only the last flag in a group can take an explicit boolean value.
        case "$head" in *c*) show_current=1 ;; esac
        case "$head" in *h*) show_help=1 ;; esac
        case "$head" in *v*) show_version=1 ;; esac
        case "$rest" in
          p|r) skip_value=1 ;;
          '=false'|'=False'|'=FALSE'|'=f'|'=F'|'=0')
            case "$head" in
              *c) show_current=0 ;;
              *h) show_help=0 ;;
              *v) show_version=0 ;;
            esac
            ;;
        esac
        ;;
    esac
  done
  [ "$show_current" -eq 1 ] || [ "$show_help" -eq 1 ] || [ "$show_version" -eq 1 ]
}

awsctx() {
  local out line rc=0
  # Keep the caller's options intact even if Ctrl-C interrupts the scan.
  if [ -n "${BASH_VERSION-}" ] && shopt -q nocasematch; then
    (shopt -u nocasematch; _awsctx_passthrough "$@") || rc="$?"
  else
    _awsctx_passthrough "$@" || rc="$?"
  fi
  if [ "$rc" -eq 0 ]; then
    command awsctx "$@"
    return "$?"
  fi
  [ "$rc" -eq 1 ] || return "$rc"
  out="$(command awsctx "$@")" || return "$?"
  while IFS= read -r line; do
    # Exact comparisons also work when bash nocasematch is enabled.
    if [ "${line#export AWS_PROFILE=}" != "$line" ]; then
      export AWS_PROFILE="${line#export AWS_PROFILE=}"
    elif [ "${line#export AWS_DEFAULT_REGION=}" != "$line" ]; then
      export AWS_DEFAULT_REGION="${line#export AWS_DEFAULT_REGION=}"
    elif [ "$line" = 'unset AWS_PROFILE' ]; then
      unset AWS_PROFILE
    elif [ "$line" = 'unset AWS_DEFAULT_REGION' ]; then
      unset AWS_DEFAULT_REGION
    else
      printf '%s\n' "$line"
    fi
  done <<< "$out"
}
`

const ShellWrapperFish = `
# awsctx shell integration
function awsctx
  set -l show_current 0
  set -l show_help 0
  set -l show_version 0
  # Cobra finds the first positional before pflag expands short groups.
  set -l skip_value 0
  for arg in $argv
    if test $skip_value -eq 1
      set skip_value 0
      continue
    end
    switch "$arg"
      case --
        break
      case completion shell-init list-profile ls help __complete __completeNoDesc
        command awsctx $argv
        return $status
      # Cobra registers help and version only after command discovery.
      case -c -u --current --unset '-*=*' ''
        continue
      case '--*'
        set skip_value 1
      case '-*'
        if string match -qr -- '^-[\x01-\x7f]\z' "$arg"
          set skip_value 1
        else if test (string length -- "$arg") -eq 2
          # URL escaping emits one %XX per non-ASCII byte, even for invalid UTF-8.
          set -l encoded (string escape --style=url -- "$arg")
          if string match -qr -- '^-%[[:xdigit:]]{2}\z' "$encoded"
            set skip_value 1
          end
        end
      case '*'
        break
    end
  end

  # Parse flag values independently. Here -cp consumes the next argument.
  set skip_value 0
  for arg in $argv
    if test $skip_value -eq 1
      set skip_value 0
      continue
    end
    switch "$arg"
      case --
        break
      case -p --profile -r --region
        set skip_value 1
        continue
      case --help '--help=*'
        set arg (string replace -- --help -h "$arg")
      case --version '--version=*'
        set arg (string replace -- --version -v "$arg")
      case --current '--current=*'
        set arg (string replace -- --current -c "$arg")
      case '--*'
        continue
    end
    # Positionals such as corp are not short-flag groups.
    string match -q -- '-*' "$arg"
    or continue
    # Stop at a value, an assignment or the test. suffix ignored by pflag.
    set -l head (string replace -r -- '(?s)(?:[pr=]|test\.).*' '' "$arg")
    set -l rest (string replace -- "$head" '' "$arg")
    # Only the last flag in a group can take an explicit boolean value.
    string match -q -- '*c*' "$head"; and set show_current 1
    string match -q -- '*h*' "$head"; and set show_help 1
    string match -q -- '*v*' "$head"; and set show_version 1
    switch "$rest"
      case p r
        set skip_value 1
      case '=false' '=False' '=FALSE' '=f' '=F' '=0'
        switch "$head"
          case '*c'
            set show_current 0
          case '*h'
            set show_help 0
          case '*v'
            set show_version 0
        end
    end
  end
  if test $show_current -eq 1; or test $show_help -eq 1; or test $show_version -eq 1
    command awsctx $argv
    return $status
  end

  set -l out (command awsctx $argv)
  or return $status
  for line in $out
    switch $line
      case 'export AWS_PROFILE=*'
        set -gx AWS_PROFILE (string replace 'export AWS_PROFILE=' '' -- $line)
      case 'export AWS_DEFAULT_REGION=*'
        set -gx AWS_DEFAULT_REGION (string replace 'export AWS_DEFAULT_REGION=' '' -- $line)
      case 'unset AWS_PROFILE'
        set -e AWS_PROFILE
      case 'unset AWS_DEFAULT_REGION'
        set -e AWS_DEFAULT_REGION
      case '*'
        printf '%s\n' "$line"
    end
  end
end
`

func init() {
	rootCmd.AddCommand(shellInitCmd)
}
