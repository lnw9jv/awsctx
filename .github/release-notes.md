## Install or upgrade

On macOS or Linux, run `brew install lnw9jv/tap/awsctx` or upgrade with `brew update && brew upgrade awsctx` once the tap has updated.

Upgrading from 0.1.0: `awsctx doctor` is now a command. If you have an AWS profile named `doctor`, switch to it with `awsctx -p doctor`, especially in scripts.

For a manual installation, download the archive for your platform and verify it against `checksums.txt`. Follow the [shell setup instructions](https://github.com/lnw9jv/awsctx#shell-integration-required) to enable profile switching.

The optional agent skill is bundled with the CLI. Run `awsctx skills install --help` for supported agents.
