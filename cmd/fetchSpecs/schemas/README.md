# OpenAPI document schemas

OpenAPI Initiative schemas from https://github.com/OAI/spec.openapis.org,
licensed under Apache-2.0 (see LICENSE):

- `swagger-2.0.json`: `oas/2.0/schema/2017-08-27`
- `openapi-3.0.json`: `oas/3.0/schema/2024-10-18`
- `openapi-3.1.json`: `oas/3.1/schema/2026-11-05`
- `openapi-3.2.json`: `oas/3.2/schema/2026-11-12`

The 3.1 and 3.2 schemas do not validate embedded Schema Objects. The fetcher
does not resolve external document references during validation.
Local adaptations: the 3.0 Schema Object pattern remains a string without a
Go regex format assertion (OpenAPI patterns use ECMA-262); 3.1/3.2 Link
parameters accept any JSON value. OAuth scope descriptions remain strings.
