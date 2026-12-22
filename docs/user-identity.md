# User routes

Store user specific information such as active workspace, favorited pages, visited bundles, UI preview enablement, and more

# Active Workspace
TODO

## Visited bundle reads

`GET /api/chrome-service/v1/user` and `GET /api/chrome-service/v1/user/visited-bundles` read `visited_bundles` directly from the identity row. This adds one primary-key lookup per request to those two endpoints but keeps other cached identity fields and routes unchanged. A bundle POST committed on one replica is therefore visible on the next read through another replica, even if that replica still holds an older identity snapshot. This does not invalidate caches across replicas for other fields or coordinate concurrent database writes.
