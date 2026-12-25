# DailyRill

A fast, self-hosted feed reader. One small program, one data folder, and your own calm stream of things to read.

![The article list and reader](docs/images/reader.png)

- **Simple to run.** A single binary or container with SQLite inside. No other services. Postgres is supported if you prefer it.
- **Made for reading.** List and grid views, dark and light themes with your choice of accent color, adjustable article text, keyboard shortcuts, and full-text search.
- **Easy to move to.** Follows RSS, Atom and JSON feeds, finds the feed of a website for you, and imports and exports OPML with nested folders. From FreshRSS, it [brings along](docs/operations.md#moving-from-freshrss) your articles, stars and read marks too.
- **Your data is yours.** Export everything as one file in a [simple, documented format](docs/export-format.md), and import it into any other DailyRill.
- **Careful with your data.** Crash-safe writes and a checked backup every day.
- **For one person or several.** Log in with a password, a passkey or single sign-on (OIDC), and add two-factor login if you like. Everyone has their own feeds.

> [!WARNING]
> DailyRill is under active development and has not had a stable release yet.

## Run it

With Docker, from a copy of this repository:

```sh
docker compose up -d --build
```

Or build the program yourself with Go 1.27 and Node 22.17 or newer:

```sh
make
./bin/dailyrill
```

Then open <http://localhost:8080> and create your account. The first account is the admin, so do this before putting the server on the internet.

## Documentation

| For | Read |
|---|---|
| Running a server | [Configuration](docs/configuration.md), [Backups and upgrades](docs/operations.md), [Changelog](CHANGELOG.md), [Kubernetes](docs/kubernetes.md) |
| Working on the code | [Development](DEVELOPMENT.md), [Architecture](docs/architecture.md), [Data model](docs/data-model.md), [Performance](docs/performance.md) |
| Understanding choices | [Design decisions](docs/decisions.md), [Security](docs/security.md), [Visual design](docs/visual-design.md) |
| Building a client | [API description](api/openapi.yaml) (OpenAPI 3.1), [The export file](docs/export-format.md) |

## Help and contributing

Something does not work, a feed looks wrong, or you have an idea? [Open an issue](https://github.com/Kavinraja-G/DailyRill/issues/new/choose). To change something yourself, start with [CONTRIBUTING.md](CONTRIBUTING.md). Please report security problems [in private](SECURITY.md).

## Licence

[Apache 2.0](LICENSE)
