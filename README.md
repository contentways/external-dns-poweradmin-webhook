# external-dns-poweradmin-webhook

[ExternalDNS](https://github.com/kubernetes-sigs/external-dns) webhook provider for
[Poweradmin](https://www.poweradmin.org). It keeps DNS records in Poweradmin in sync with
Services, Ingresses, Gateway routes and the other ExternalDNS sources.

The webhook talks to the Poweradmin API v2 (Poweradmin 4.3 or later, tested with 4.5) through
[poweradmin-go](https://github.com/contentways/poweradmin-go). It reads and writes records as
RRsets, addressed by name and type, so multi-value records change in one request.

## How it works

ExternalDNS runs with `--provider=webhook` and the webhook runs as a sidecar in the same pod;
the ExternalDNS Helm chart sets this up with `provider.name: webhook`.

| Address                 | Purpose                                                       |
|-------------------------|---------------------------------------------------------------|
| `127.0.0.1:8888`        | ExternalDNS webhook API, only reachable inside the pod        |
| `:8080/healthz`         | Liveness: the process runs                                    |
| `:8080/readyz`          | Readiness: Poweradmin answers and accepts the API key         |

ExternalDNS keeps track of the records it owns with TXT records (`registry: txt`); the webhook
stores them like any other record. Records without such an ownership record are never changed.

## Installation

The [Poweradmin chart](deploy/charts/external-dns-poweradmin-webhook) bundles the official ExternalDNS
chart and runs the webhook as its sidecar. Use one release per controller.
The OCI package and the GitHub release archive are available starting with
the first release containing this chart. To test from source, run
`make chart-lint` and use `./deploy/charts/external-dns-poweradmin-webhook` as the chart path.

For an existing upstream installation, keep the same release name, namespace,
TXT owner ID and registry settings. Nest your existing overrides under
`external-dns` and review the rendered resources before upgrading. The
[standalone values](deploy/external-dns-values.yaml) still target the upstream chart.

1. For a new installation, create the namespace and store a Poweradmin API key with access
   to the managed zones. Use a file containing only the key, without a trailing newline.

   ```sh
   kubectl create namespace external-dns
   kubectl -n external-dns create secret generic poweradmin-api-key \
     --from-file=api-key=/path/to/poweradmin-api-key
   ```

2. Export the packaged defaults and edit the file before installing.

   ```sh
   chart=oci://ghcr.io/contentways/charts/external-dns-poweradmin-webhook
   helm show values "$chart" > external-dns-values.yaml
   ```

   Under `external-dns`, set `provider.webhook.env` with your `POWERADMIN_URL`
   without `/api`, match `DOMAIN_FILTER` to `domainFilters`, and choose a unique
   `txtOwnerId`. Keep `DRY_RUN` set to `"true"`. Remove the exported
   `provider.webhook.image` block to follow the bundled image on future upgrades.
   Helm replaces the entire environment list, including the Secret reference.

3. Install ExternalDNS with the Poweradmin webhook and verify both containers.

   ```sh
   helm upgrade --install external-dns "$chart" --namespace external-dns -f external-dns-values.yaml --wait
   kubectl -n external-dns get deployment external-dns \
     -o 'custom-columns=CONTAINERS:.spec.template.spec.containers[*].name,IMAGES:.spec.template.spec.containers[*].image'
   ```

   Expect `external-dns` and `webhook`. The latter runs
   `ghcr.io/contentways/external-dns-poweradmin-webhook`.

4. Annotate a Service or Ingress with a hostname in your zone.

   ```yaml
   metadata:
     annotations:
       external-dns.kubernetes.io/hostname: app.example.com
   ```

5. Check the planned changes before enabling DNS writes.

   ```sh
   kubectl -n external-dns logs deploy/external-dns -c external-dns
   kubectl -n external-dns logs deploy/external-dns -c webhook
   ```

   Set the webhook's `DRY_RUN` to `"false"` in the values file and repeat the Helm command
   from step 3. Keep `policy: upsert-only` for creates and updates. Switch to `sync` only
   if ExternalDNS should also delete owned records when their source disappears.

## Configuration

All settings are environment variables of the webhook container.

| Variable                          | Default          | Description                                                                 |
|-----------------------------------|------------------|-----------------------------------------------------------------------------|
| `POWERADMIN_URL`                  | required         | Poweradmin URL without `/api`, e.g. `https://dns.example.com`               |
| `POWERADMIN_API_KEY`              | required         | API key                                                                     |
| `POWERADMIN_CA_BUNDLE_FILE`       |                  | PEM file of CAs to trust for Poweradmin, for an internal CA                 |
| `POWERADMIN_INSECURE_SKIP_VERIFY` | `false`          | Skip TLS verification; for testing only                                     |
| `POWERADMIN_TIMEOUT`              | `30s`            | Timeout of a single Poweradmin request                                      |
| `DOMAIN_FILTER`                   | all zones        | Comma-separated zones to manage; keep in sync with ExternalDNS' `domainFilters` |
| `EXCLUDE_DOMAIN_FILTER`           |                  | Comma-separated zones or subdomains that are never touched                  |
| `DEFAULT_TTL`                     | `60`             | TTL for new records without an explicit TTL                                       |
| `ZONE_CACHE_TTL`                  | `5m`             | How long the list of zones is reused; new zones show up after this time     |
| `DRY_RUN`                         | `true`           | Log the changes instead of applying them                                    |
| `WEBHOOK_ADDRESS`                 | `127.0.0.1:8888` | Listen address of the webhook API                                           |
| `HEALTH_ADDRESS`                  | `:8080`          | Listen address of `/healthz` and `/readyz`                                  |
| `LOG_LEVEL`                       | `info`           | `debug`, `info`, `warn` or `error`                                          |
| `LOG_FORMAT`                      | `text`           | `text` or `json`                                                            |

Without `DOMAIN_FILTER` the webhook manages every zone the API key may access and hands that
list to ExternalDNS as its domain filter. Giving the key access to the managed zones only is the
safer way to limit what ExternalDNS can change.

## Records

| Type                    | Notes                                                                                   |
|-------------------------|-----------------------------------------------------------------------------------------|
| `A`, `AAAA`             |                                                                                         |
| `CNAME`, `NS`, `PTR`    | Host names are stored without the trailing dot                                          |
| `TXT`                   | Sent to Poweradmin without quotes; ExternalDNS sees them in the quoted form it writes   |
| `MX`, `SRV`             | The priority of the ExternalDNS target goes to Poweradmin's separate priority field     |

ExternalDNS manages `A`, `AAAA` and `CNAME` by default; add others with `managedRecordTypes`.
Records of other types (SOA, CAA, DNSSEC, ...) are invisible to ExternalDNS.

- Disabled records in Poweradmin are hidden from ExternalDNS and kept when it changes or
  deletes the RRset.
- Set identifiers (routing policies) are not supported; such endpoints fail with an error.
- A failed change does not stop the others; ExternalDNS retries it in its next run.

## Development

```sh
make test       # unit tests, including the ExternalDNS webhook client against the server
make lint       # golangci-lint
make test-e2e   # against Poweradmin and PowerDNS started by hack/e2e/up.sh
make image      # container image ghcr.io/contentways/external-dns-poweradmin-webhook:dev
```

`make test-e2e` needs git, php (pdo_sqlite, intl, mbstring, xml), python3, openssl, dig and
pdns-server with pdns-backend-sqlite3. `hack/e2e/kind.sh` additionally installs ExternalDNS with
the webhook into a kind cluster and checks that a Service's hostname appears in PowerDNS and
disappears again; CI runs both.

## Releases

Commits follow [Conventional Commits](https://www.conventionalcommits.org).
[releaser-pleaser](https://github.com/apricote/releaser-pleaser) keeps a release PR up to date;
merging it tags the release, and the release workflow pushes the image for `linux/amd64` and
`linux/arm64` to `ghcr.io/contentways/external-dns-poweradmin-webhook`.

## License

[Apache License 2.0](LICENSE.md)

## Monitoring

Scrape `/metrics` on the health listener.
`poweradmin_external_dns_operations_total` counts actions by result.
`poweradmin_external_dns_api_request_duration_seconds` measures HTTP response latency by method and status code.

## Concurrent changes

The webhook serializes writes within one process and checks deletes and updates
with an UpdateOld endpoint against live targets and explicit TTLs. Conflicting
creates fail. These checks cannot prevent a write between GET and PUT. Use one
writer per RRset and separate ownership TXT records from ACME challenges.

## Dependency releases

Use `fix(deps): upgrade <module> to <version>` for runtime updates and
squash with the PR title as the commit subject. This triggers a patch
release proposal. Use `feat:` or a breaking change when appropriate.
For test-only or tooling updates, use `chore(deps-dev):`.

The PR title workflow checks new and updated Go module versions used by
the webhook binary. It excludes dependencies used only by tests or tools.
