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

1. Create an API key in Poweradmin with access to the zones ExternalDNS should manage, and
   store it in the namespace of ExternalDNS:

   ```sh
   kubectl create namespace external-dns
   kubectl -n external-dns create secret generic poweradmin-api-key --from-literal=api-key=...
   ```

2. Install ExternalDNS (chart 1.23 or later) with [`deploy/external-dns-values.yaml`](deploy/external-dns-values.yaml)
   as a starting point; set the Poweradmin URL, the zones and `txtOwnerId`:

   ```sh
   helm install external-dns external-dns --repo https://kubernetes-sigs.github.io/external-dns/ \
     --namespace external-dns -f external-dns-values.yaml
   ```

3. The example starts with `DRY_RUN=true` and `policy: upsert-only`. Check the webhook log
   (`kubectl -n external-dns logs deploy/external-dns -c webhook`), then set `DRY_RUN` to
   `false` and, once ExternalDNS should also delete records, `policy: sync`.

4. Annotate a Service or Ingress. ExternalDNS 0.23 reads the `external-dns.kubernetes.io/`
   prefix; the old `external-dns.alpha.kubernetes.io/` only with `--enable-legacy-annotation-prefix`.

   ```yaml
   metadata:
     annotations:
       external-dns.kubernetes.io/hostname: app.example.com
   ```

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
| `DEFAULT_TTL`                     | `300`            | TTL of records whose source sets none                                       |
| `ZONE_CACHE_TTL`                  | `5m`             | How long the list of zones is reused; new zones show up after this time     |
| `DRY_RUN`                         | `false`          | Log the changes instead of applying them                                    |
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

MIT, see [LICENSE.md](LICENSE.md).
