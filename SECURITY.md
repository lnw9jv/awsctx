# Security

## Reporting a vulnerability

[Report a vulnerability privately on GitHub](https://github.com/lnw9jv/awsctx/security/advisories/new).
Please keep vulnerability details out of public issues and pull requests.

Include the awsctx version, operating system, shell, installation method,
steps to reproduce, and the expected and actual behavior. Describe the impact
and whether you used the shell wrapper.

Use fictitious profiles and account IDs. Do not attach real AWS configuration,
credentials, session tokens, or environment dumps.

## Checking your AWS identity

`awsctx -c` shows the selected profile. Other environment variables can override
the credentials or region used by AWS tools. Before making changes, check
`aws sts get-caller-identity` in the same shell with the same profile flags.
