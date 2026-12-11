# API docs refresh

The Clowder-managed `fetch-specs` CronJob fetches the production
`api-specs-generated.json` index in every environment. Relative spec URLs are
resolved against the final index URL after redirects; the original URL and bundle
labels are retained. Malformed individual entries are skipped.
Successful downloads replace a single snapshot in the existing service database.
All API replicas read that snapshot, including after a restart. Failed index
requests and refreshes with no successful downloads leave it unchanged. A partial
refresh publishes the successfully downloaded specs; individual failures are
logged. Before the first successful refresh, `/api-docs` returns `{}`.
Overlapping jobs obtain monotonically increasing refresh IDs from the shared
database. An older job cannot overwrite a newer successfully published snapshot;
a newer failed job does not prevent an older successful job from publishing.
A superseded job exits successfully without retrying or changing the snapshot.
The index is limited to 1 MiB and the combined accepted spec bodies to 4 MiB.
Any response exceeding the remaining budget fails the refresh and preserves the
previous snapshot, even if that response would have failed validation. These
conservative limits leave room for validation and JSON serialization in the
256 MiB job; verify production document sizes and peak memory in stage.

Only `https://console.redhat.com` (including port 443) is approved for the
index, specs, and every redirect hop. Specs must pass the bundled OpenAPI
Initiative schema for their declared Swagger 2.0 or OpenAPI 3.0, 3.1, or 3.2
version. The 3.1/3.2 schemas validate document structure but do not validate
embedded Schema Objects or resolve document references. Unsupported versions and
invalid or non-UTF-8 documents are skipped. Download failures include `http_status` when a
response has a non-2xx status; validate stage job logs for rejected production
documents and stale registrations before rollout.
Unfiltered requests return the stored JSON directly; only bundle-filtered
requests decode it. Publication validates and serializes the stored snapshot.

The job uses Clowder's existing database configuration, not a shared filesystem
or a new storage service. On rollout, remove the former standalone
`chrome-fetch-specs` CronJob; Clowder creates the replacement job. Verify that
the job can reach the production index and listed URLs, has database access,
and completes successfully. Then verify authenticated `/api-docs` and its
`?bundle=` filter in stage after restarting an API pod. The default schedule is
daily; an initial manual invocation can avoid waiting for the next schedule.
Set `E2E_EXPECT_API_DOCS=true` when running the E2E suite against a refreshed
environment to require a nonempty snapshot.

The API docs table is created on first startup. If a previous draft deployment
already created the earlier two-column table, migrate it to include BaseModel
timestamps and refresh ID columns before deploying this revision; startup's
table creation does not alter existing tables.
