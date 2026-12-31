# Development

How to build, change and test DailyRill. If you want to send a change, read [CONTRIBUTING.md](CONTRIBUTING.md) too.

## First run

You need Git, Make, Go 1.27, and Node 22.17 or newer. Docker is only needed for the image and for tests with Postgres. `make test` also needs a C compiler such as GCC, because Go's race detector does.

```sh
git clone https://github.com/Kavinraja-G/DailyRill.git
cd DailyRill
make
DAILYRILL_DATA_DIR=$(mktemp -d) ./bin/dailyrill
```

Open <http://localhost:8080> and create an account. The data is in a temporary folder, so you can break things without harm. Without `DAILYRILL_DATA_DIR`, it goes into `data/`, which Git ignores.

## Where things are

| Folder | What is in it |
|---|---|
| `cmd/dailyrill` | The program: commands, start-up and shutdown |
| `internal` | The server, one package per job |
| `web` | The web app (Svelte), with its browser tests in `web/e2e` |
| `api/openapi.yaml` | The contract between the two |
| `deploy/kubernetes` | Manifests, and a test for them |
| `bench` | The benchmark |
| `docs` | Documentation for people who run or change DailyRill |

[Architecture](docs/architecture.md) explains how the parts work together, [Data model](docs/data-model.md) what is stored, and [Design decisions](docs/decisions.md) why it is like this.

## Everyday commands

| Command | What it does |
|---|---|
| `make` | Builds everything into `bin/dailyrill` |
| `docker compose up -d --build` | Runs it in Docker, built from your copy of the code instead of the published image |
| `make test` | Go tests with the race detector, which leaves out SQLite's own code, then web unit tests |
| `make test-postgres` | The database and API tests again, on Postgres. Needs Docker |
| `make test-kubernetes` | The manifests on a throwaway cluster. Needs Docker, kubectl and [kind](https://kind.sigs.k8s.io) |
| `make check` | Formatting, `go vet`, and web type checks |
| `make e2e` | Browser tests against the built program. Once: `cd web && npx playwright install chromium webkit` |
| `make bench` | Performance against the targets; see [bench/README.md](bench/README.md) |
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

## Changing the database

The tables are in `internal/store/migrations`, once for SQLite and once for Postgres. Change both.

Never change a file that is part of a release, such as `0001_init.sql`, because other people have databases made with it. Each change gets a file of its own; see [Changing the schema](docs/data-model.md#changing-the-schema).

## Tests

| What | Where | Notes |
|---|---|---|
| Crash safety | `internal/store` | Kills a writing process again and again, then checks nothing acknowledged was lost |
| Syncing | `internal/store` | Random changes; a simulated client must match the server |
| Hostile feeds | `internal/feed` | Also has fuzz tests: `go test -fuzz FuzzSanitise ./internal/feed` |
| Several servers | `cmd/dailyrill` | Three real processes on one Postgres; the one that fetches is killed. Runs with `make test-postgres` |
| Permissions | `internal/api` | Every route without a login, half-way through one, with an old login, as a non-admin, and as the wrong user |
| Two-factor login | `internal/api/security_test.go`, `web/e2e/security.test.ts` | Has a passkey device made of software that can also cheat. The browser tests use the one built into Chromium. `web/e2e/oidc.test.ts` has a small login provider |
| OIDC | `internal/auth`, `internal/api` | Uses a small provider inside the test |
| Whole app | `web/e2e` | Each test starts its own server and its own site to follow |
| Phones | `web/e2e/phone.test.ts` | In Chromium with real touches, and in Safari's engine with made-up ones. Only a real iPhone shows how swipes and its own gestures get along |

Tests that use a database run on SQLite, or on Postgres if `DAILYRILL_TEST_POSTGRES` is set. If you change a query, run both. Write `?` for values and stay within what both databases understand; `internal/store/db.go` explains the rest.

GitHub runs the Go, Postgres and browser tests for every push. The Kubernetes test and the build for all platforms take long, so they run only for pull requests, on `main` and for releases. If you change something there, run `make test-kubernetes` or `make release` yourself.

## Releasing

1. Choose the version. [CHANGELOG.md](CHANGELOG.md) says what the numbers mean.
2. In `CHANGELOG.md`, rename "Unreleased" to the version and date, such as `## 0.2.0 - 2027-02-10`, and add an empty "Unreleased" above it. If people have to do anything, start with **Before you update**.
3. Set the version in `deploy/kubernetes/base/deployment.yaml` and in the example in `docs/kubernetes.md`.
4. Check it. This prints the notes as they will be published, or says what is missing:

   ```sh
   make release-notes VERSION=v0.2.0
   ```
5. Commit, merge into `main`, and push the tag:

   ```sh
   git tag v0.2.0
   git push origin v0.2.0
   ```

GitHub then runs all tests, and publishes the programs for all systems, the container image, and the notes.

## Style

- Comments explain why, not what.
- Text that users see is short and plain, and says what to do next. An action keeps its name everywhere: "Follow" leads to "Unfollow", not "Unsubscribe".
