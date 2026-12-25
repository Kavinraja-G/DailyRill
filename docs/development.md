# Development

You need Go 1.27, and Node 22.17 or newer. Docker is only needed for the image.

## Everyday commands

| Command | What it does |
|---|---|
| `make` | Builds everything into `bin/dailyrill` |
| `make test` | Go tests with the race detector, then web unit tests |
| `make test-postgres` | The database and API tests again, on Postgres. Needs Docker |
| `make test-kubernetes` | The manifests on a throwaway cluster. Needs Docker, kubectl and [kind](https://kind.sigs.k8s.io) |
| `make check` | Formatting, `go vet`, and web type checks |
| `make e2e` | Browser tests against the built program. Once: `cd web && npx playwright install chromium` |
| `make bench` | Performance against the targets; see [bench/README.md](../bench/README.md) |
| `make help` | Everything else |

For live reload, run these in two terminals and open the address Vite prints:

```sh
go run ./cmd/dailyrill
cd web && npm ci && npm run dev
```

To follow a feed on your own machine while testing, set `DAILYRILL_ALLOW_PRIVATE_NETWORKS=127.0.0.0/8`.

## Changing the API

1. Edit `api/openapi.yaml`.
2. Add the route in `internal/api/server.go`. A test fails if the two differ.
3. Run `npm run api` in `web/` to update the types, then add the call to `web/src/lib/api.ts`.

If the route takes the id of something, add it to the isolation test in `internal/api`, which calls it as the wrong user.

## Tests

| What | Where | Notes |
|---|---|---|
| Crash safety | `internal/store` | Kills a writing process again and again, then checks nothing acknowledged was lost |
| Syncing | `internal/store` | Random changes; a simulated client must match the server |
| Hostile feeds | `internal/feed` | Also has fuzz tests: `go test -fuzz FuzzSanitise ./internal/feed` |
| Several servers | `cmd/dailyrill` | Three real processes on one Postgres; the one that fetches is killed. Runs with `make test-postgres` |
| Permissions | `internal/api` | Every route without a login, as a non-admin, and as the wrong user |
| OIDC | `internal/auth`, `internal/api` | Uses a small provider inside the test |
| Whole app | `web/e2e` | Each test starts its own server and its own site to follow |

Tests that use a database run on SQLite, or on Postgres if `DAILYRILL_TEST_POSTGRES` is set. If you change a query, run both. Write `?` for values and stay within what both databases understand; `internal/store/db.go` explains the rest.

## Style

- Comments explain why, not what.
- Text that users see is short and plain, and says what to do next. An action keeps its name everywhere: "Follow" leads to "Unfollow", not "Unsubscribe".