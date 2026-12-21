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

## Chrome Service Operations dashboard

The separate [Operations dashboard definition](../dashboards/grafana-dashboard-consoledot-chrome-service-operations.configmap.yml) leaves the existing Chrome Service dashboard unchanged. Select the AppSRE Prometheus datasource for the cluster under investigation. The dashboard starts on CRC production; switch to stage or HCC explicitly when verifying those deployments.

- **Backend API routes:** the route picker discovers normalized paths from the histogram count metric. The table compares the last five minutes by method and route: request count, p95, and 5xx share. A route needs traffic to create a series. Use **Observed method/route pairs** to distinguish a datasource without backend samples from an idle endpoint that still has samples.
- **Startup drilldown:** the `GET /user` charts ignore the route picker. They show backend p50/p95/p99, status-class volume, and 5xx share. The Entitlements p95 chart is a separate backend comparison, not Chrome duration or end-to-end sign-in latency.
- **Gateway overview:** CRC uses 3scale and HCC uses Gateway API/Envoy. Legend labels distinguish them; the queries do not merge the two systems or fill missing data with zeros. These charts cover the entire Chrome Service, not `/user` alone.

After deploying the instrumented backend and provisioning this dashboard in stage, generate a controlled `/user` request and a request to a second route. Verify that each shows up in the table and in the route picker, and that selecting the second route does not change the pinned `/user` charts. Confirm the gateway prefix matches the selected cluster. Recheck the current App-interface dashboard pin before promoting, and verify the live dashboard and scrape coverage on the intended production datasources after rollout.

For a route-level incident drilldown, filter the Chrome Service request logs for `request completed` and the exact `method` and `path`; compare `elapsed_ms` and `status` around the attempt time. This backend timing does not include browser startup, CDN, or SSO.
