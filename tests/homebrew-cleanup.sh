#!/usr/bin/env bash
set -eu
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
export TMPDIR="$root/work"
mkdir -p "$TMPDIR" "$root/etc/bash_completion.d" "$root/share/zsh/site-functions" "$root/share/fish/vendor_completions.d"
echo bash > "$root/etc/bash_completion.d/awsctx"
echo zsh > "$root/share/zsh/site-functions/_awsctx"
echo fish > "$root/share/fish/vendor_completions.d/awsctx.fish"

# Exercise the real EXIT trap without touching the machine's Homebrew installation.
brew() {
  case "$1" in
    --repository|--prefix) echo "$root" ;;
    list) [[ -f "$root/installed" ]] ;;
    install) touch "$root/installed" ;;
    test) return "$test_status" ;;
    uninstall) return 42 ;;
    *) return 1 ;;
  esac
}
go() { touch "${work:?}/awsctx"; }

for test_status in 17 0; do
  rm -f "$root/installed"
  expected=$test_status
  if [[ $expected == 0 ]]; then expected=42; fi
  set +e
  (source tests/homebrew-install.sh)
  status=$?
  set -e
  [[ $status == "$expected" ]]
  [[ ! -e "$root/Library/Taps/awsctx-ci/homebrew-local" ]]
  [[ -z $(ls -A "$TMPDIR") ]]
done
