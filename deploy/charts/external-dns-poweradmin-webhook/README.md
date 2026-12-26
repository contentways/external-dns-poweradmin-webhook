# ExternalDNS with Poweradmin

Install the controller and sidecar together using the [installation guide](https://github.com/contentways/external-dns-poweradmin-webhook#installation).
The chart bundles the [upstream chart](https://github.com/kubernetes-sigs/external-dns/tree/master/charts/external-dns)
and the local Contentways common library. Pass upstream options under `external-dns`.
Helm replaces arrays. Supply the entire webhook environment list when overriding it.
Keep the API key in a Secret in the release namespace. Start with `DRY_RUN=true`.

## Parameters

### ExternalDNS and Poweradmin

| Name                                            | Description                                                      | Value                   |
| ----------------------------------------------- | ---------------------------------------------------------------- | ----------------------- |
| `external-dns.provider.name`                    | Provider used by ExternalDNS                                     | `webhook`               |
| `external-dns.provider.webhook.image`           | Sidecar repository and tag matching the chart release            | `{}`                    |
| `external-dns.provider.webhook.env`             | Complete environment list including the API key Secret reference | `[]`                    |
| `external-dns.provider.webhook.securityContext` | Sidecar container security settings                              | `{}`                    |
| `external-dns.provider.webhook.resources`       | Sidecar requests and limits                                      | `{}`                    |
| `external-dns.provider.webhook.readinessProbe`  | Poweradmin connectivity check                                    | `{}`                    |
| `external-dns.domainFilters`                    | DNS zones managed by ExternalDNS                                 | `["example.com"]`       |
| `external-dns.sources`                          | Kubernetes sources watched by ExternalDNS                        | `["service","ingress"]` |
| `external-dns.registry`                         | Ownership registry                                               | `txt`                   |
| `external-dns.txtOwnerId`                       | Stable, unique owner of the DNS records                          | `my-cluster`            |
| `external-dns.policy`                           | Reconciliation policy                                            | `upsert-only`           |

## License

The chart and webhook are licensed under the [Apache License 2.0](LICENSE).
