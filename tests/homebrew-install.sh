#!/usr/bin/env bash
# Run on a clean Homebrew runner, never replace an existing installation.
set -euo pipefail
export HOMEBREW_NO_AUTO_UPDATE=1 HOMEBREW_NO_INSTALL_CLEANUP=1 HOMEBREW_DEVELOPER=1
tap="$(brew --repository)/Library/Taps/awsctx-ci/homebrew-local"
if [[ -e "$tap" ]] || brew list --versions awsctx >/dev/null; then
  echo "Expected a clean Homebrew runner" >&2
  exit 1
fi
work=$(mktemp -d)
mkdir -p "$(dirname "$tap")"
mkdir "$tap"
cleanup() {
  local original=$? failure=0
  if brew list --versions awsctx >/dev/null; then
    HOMEBREW_NO_AUTOREMOVE=1 brew uninstall awsctx-ci/local/awsctx || failure=$?
  fi
  rm -rf "$tap" "$work" || failure=$?
  if (( original != 0 )); then exit "$original"; fi
  exit "$failure"
}
trap cleanup EXIT
mkdir "$tap/Formula"
for os in linux darwin; do
  for arch in amd64 arm64; do
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -buildvcs=false -ldflags '-X main.version=0.0.0' -o "$work/awsctx" .
    tar -czf "$work/awsctx_0.0.0_${os}_${arch}.tar.gz" -C "$work" awsctx -C "$PWD" LICENSE
  done
done
(cd "$work" && shasum -a 256 -- *.tar.gz > checksums.txt)
ruby scripts/homebrew.rb v0.0.0 "$work/checksums.txt" |
  sed "s|https://github.com/lnw9jv/awsctx/releases/download/v0.0.0/|file://$work/|g" > "$tap/Formula/awsctx.rb"
brew install awsctx-ci/local/awsctx
brew test awsctx-ci/local/awsctx
prefix=$(brew --prefix awsctx-ci/local/awsctx)
test -s "$prefix/etc/bash_completion.d/awsctx"
test -s "$prefix/share/zsh/site-functions/_awsctx"
test -s "$prefix/share/fish/vendor_completions.d/awsctx.fish"
