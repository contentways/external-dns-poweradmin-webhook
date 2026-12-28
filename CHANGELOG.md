# Changelog

## [v1.2.1](https://github.com/contentways/external-dns-poweradmin-webhook/releases/tag/v1.2.1)

### Bug Fixes

- **deps**: release poweradmin-go v5.0.0 and guard runtime dependency updates (#12)

## [v1.2.0](https://github.com/contentways/external-dns-poweradmin-webhook/releases/tag/v1.2.0)

### Features

- package ExternalDNS and the Poweradmin sidecar as a Helm chart

## [v1.1.0](https://github.com/contentways/external-dns-poweradmin-webhook/releases/tag/v1.1.0)

### Features

- guard DNS writes, expose metrics and update Poweradmin SDK and CI

## [v1.0.0](https://github.com/contentways/external-dns-poweradmin-webhook/releases/tag/v1.0.0)

### Features

- **BREAKING**: enable dry-run by default and reduce default TTL to 60 seconds
- add the Poweradmin webhook provider for ExternalDNS

### Bug Fixes

- **ci**: use the built-in GitHub token and dispatch tagged image builds
- **ci**: explicitly disable dry-run for kind integration tests
- manage the parent zone of a subdomain filter
