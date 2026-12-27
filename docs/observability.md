---
title: Observability
description: The shipped Prometheus metrics and Grafana dashboard, and how to import them.
kind: reference
reader: operator
---

# Observability

## Metrics

`GET /github/metrics` (see [Reference: API](reference/api.md#get-githubmetrics)) serves
Prometheus exposition-format text and is unauthenticated on the OpenBao path — point a Prometheus
scrape job at it directly. Metric names carry the `vault_github_token_` prefix (retained from
upstream for scrape-config compatibility).

| Metric | Type | Labels | Description |
|---|---|---|---|
| `vault_github_token_request_duration_seconds` | summary | `success`, `installation_id`, `org_name`, `permissions`, `repository_ids`, `repositories` | Duration of `github/token` and `github/token/:permissionset` requests. Every label value is a boolean (`true`/`false`) indicating whether that parameter or constraint was present on the request, never raw installation IDs, organization names, or constraint contents, keeping metric cardinality bounded and preventing identifier leakage on the unauthenticated `/metrics` endpoint. |
| `vault_github_token_installations_duration_seconds` | summary | `success` | Duration of `github/installations` requests. |
| `vault_github_token_revocation_request_duration_seconds` | summary | `success` | Duration of token revocation calls to GitHub. |
| `vault_github_token_upstream_errors_total` | counter | `operation`, `reason` | Final failed GitHub HTTP responses by `operation` (`token`, `installations`, `revoke`) and `reason` (`auth` for HTTP 401, `rate_limited` for HTTP 429 or HTTP 403 with `X-RateLimit-Remaining: 0` or `Retry-After`, `forbidden` for other HTTP 403, `not_found` for HTTP 404, `invalid` for HTTP 422, `server_error` for HTTP 5xx, and `other`). Token revocation treats HTTP 401 as already revoked and does not increment this counter. Labels carry no request IDs, organisations, installations or repositories. |
| `vault_github_token_build_info` | gauge (constant `1`) | `version`, and other standard build-info labels | Identifies the running plugin build. |

Standard Go runtime metrics are also registered globally (`go_*`, `process_*`) alongside the
metrics above.

The duration metrics include time spent on [GitHub request retries](reference/api.md#github-request-retries).
The upstream error counter excludes discarded responses from attempts that are retried and transport
errors without an HTTP response.

## Grafana dashboard

[`dashboard.json`](https://github.com/rknightion/openbao-plugin-secrets-github/blob/main/dashboard.json)
is a ready-to-import Grafana dashboard built against these metrics. It declares Grafana `13.4.1` and
uses Stat and Time series panels. If your Grafana instance cannot render these panel types, upgrade
Grafana before importing the dashboard. It shows:

- **Token creation successes over period** — count of successful `github/token` requests in the
  selected time range.
- **Token creation failures over period** — count of failed requests, surfaced only when non-zero.
- **Plugin version** — the currently reporting `vault_github_token_build_info` version label.
- **Token creation latency** — request-duration quantiles over time.

Both count panels sum rounded per-series increases across all matching labels and scrape targets
in the selected time range.

### Importing it

1. In Grafana, go to **Dashboards → New → Import**.
2. Upload `dashboard.json` from the repository (or paste its contents).
3. When prompted, map the `DS_PROMETHEUS` input to the Prometheus datasource that scrapes
   `github/metrics`.

The dashboard expects the metrics above to already be present under their `vault_github_token_*`
names, so point Prometheus at the OpenBao path first and let at least one scrape interval pass
before checking the import.
