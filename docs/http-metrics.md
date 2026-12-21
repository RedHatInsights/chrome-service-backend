# Chrome Service HTTP metrics

The existing `/metrics` listener exports `chrome_service_http_request_duration_seconds`, a Prometheus histogram measured inside the Chrome Service HTTP router. It includes identity middleware and the handler. It does not measure the gateway, CDN, SSO, or browser. Health probes, scrapes, and WebSocket connections are outside its `/api/chrome-service/v1` scope.

Labels are `method`, `route` (the Chi template, or `unmatched`), and `status_class`. `OTHER` groups nonstandard HTTP methods. URLs, query strings and identity/request IDs are never labels. Requests must reach the backend to appear in this data; for example, CDN cache hits that bypass the backend are not counted.

## Verify in Grafana Explore after deployment

Use the AppSRE Prometheus datasource for the target cluster. The existing Chrome Service ServiceMonitor scrapes `/metrics` on the `metrics` port. Exercise an authenticated `GET /api/chrome-service/v1/user` and another API route in stage; verify both series, then repeat a read-only check on each intended production datasource after rollout.

```promql
sum by (method, route) (rate(chrome_service_http_request_duration_seconds_count[5m]))
```

```promql
histogram_quantile(0.95, sum by (le, method, route) (
  rate(chrome_service_http_request_duration_seconds_bucket[5m])
))
```

For an endpoint selector, use the `route` label on the `_count` series. Treat missing samples separately from zero errors. If the series is present on the workload's `/metrics` endpoint but not in Grafana, check the cluster datasource, scrape target, and ServiceMonitor before adding another monitor.
