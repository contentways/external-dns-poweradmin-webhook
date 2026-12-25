# Changelog

## [v1.0.0](https://github.com/contentways/external-dns-poweradmin-webhook/releases/tag/v1.0.0)

### Features

- **BREAKING**: enable dry-run by default and reduce default TTL to 60 seconds
- add the Poweradmin webhook provider for ExternalDNS

### Bug Fixes

- **ci**: use the built-in GitHub token and dispatch tagged image builds
- **ci**: explicitly disable dry-run for kind integration tests
- manage the parent zone of a subdomain filter
