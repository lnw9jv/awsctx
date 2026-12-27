# Changelog

## [0.2.0](https://github.com/lnw9jv/awsctx/releases/tag/v0.2.0) — 2026-12-27

### Breaking changes

- `awsctx doctor` now runs diagnostics and leaves the current profile selected. Use `awsctx -p doctor` to switch to a profile named `doctor`, especially in scripts.

### Added

- Check your local setup offline with `awsctx doctor`.
- Compare installed skills with the bundled skill using `awsctx skills status`.
- Update installed skills with `awsctx skills update`.
- Enable automatic skill updates after successful profile or region switches with `awsctx skills update --auto`. This is off by default. Restart shells opened with 0.1.0 to load the new wrapper.

## [0.1.0](https://github.com/lnw9jv/awsctx/releases/tag/v0.1.0) — 2026-12-26

Initial release for macOS and Linux on ARM64 and x86-64.

- List profiles and account IDs from AWS config and credentials files with `awsctx ls`.
- Choose a profile by name or with the built-in fuzzy picker. Use `awsctx -` to return to the previous profile.
- Set a default region with `-r`, check the selected profile with `-c`, or clear both variables with `-u`.
- Integrate with Bash, Zsh and Fish, including shell completion.
- Install via Homebrew or download release archives with SHA-256 checksums.
- Install the bundled agent skill offline for 12 supported agents.
