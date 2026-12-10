# API docs refresh

The Clowder-managed `fetch-specs` CronJob fetches the production
`api-specs-generated.json` index in every environment. Relative spec URLs are
resolved against that index; the original URL and bundle labels are retained.
Successful downloads replace a single snapshot in the existing service database.
All API replicas read that snapshot, including after a restart. Failed index
requests and refreshes with no successful downloads leave it unchanged. A partial
refresh publishes the successfully downloaded specs; individual failures are
logged. Before the first successful refresh, `/api-docs` returns `{}`.

The job uses Clowder's existing database configuration, not a shared filesystem
or a new storage service. On rollout, remove the former standalone
`chrome-fetch-specs` CronJob; Clowder creates the replacement job. Verify that
the job can reach the production index and listed URLs, has database access,
and completes successfully. Then verify authenticated `/api-docs` and its
`?bundle=` filter in stage after restarting an API pod. The default schedule is
daily; an initial manual invocation can avoid waiting for the next schedule.
Set `E2E_EXPECT_API_DOCS=true` when running the E2E suite against a refreshed
environment to require a nonempty snapshot.
