# DailyRill

A fast, self-hosted feed reader. One small program, one data folder, and your own calm stream of things to read.

![The article list and reader](docs/images/reader.png)

- **Simple to run.** A single binary or container with SQLite inside. No other services. Postgres is supported if you prefer it.
- **Made for reading.** List and grid views, dark and light themes with your choice of accent color, adjustable article text, keyboard shortcuts, and full-text search.
- **Easy to move to.** Follows RSS, Atom and JSON feeds, finds the feed of a website for you, and imports and exports OPML with nested folders. From FreshRSS, it [brings along](docs/operations.md#moving-from-freshrss) your articles, stars and read marks too.
- **Your data is yours.** Export everything as one file in a [simple, documented format](docs/export-format.md), and import it into any other DailyRill.
- **Careful with your data.** Crash-safe writes and a checked backup every day.
- **For one person or several.** Log in with a password, a passkey or single sign-on (OIDC), and add two-factor login if you like. Everyone has their own feeds.

> [!NOTE]
> DailyRill is young. Until version 1.0, an update may need something from you, so look at the [changelog](CHANGELOG.md) first.

## Run it

### With Docker

```sh
docker run -d --name dailyrill --restart unless-stopped \
  -p 127.0.0.1:8080:8080 -v dailyrill:/data \
  ghcr.io/kavinraja-g/dailyrill:latest
```

Or with Docker Compose:

```sh
curl -fLO https://raw.githubusercontent.com/Kavinraja-G/DailyRill/main/compose.yaml
docker compose up -d
```

The image is for x86 and ARM with 64 bits. `latest` is the newest release. With `0.1` instead, you get only fixes until you choose a newer version yourself.

### Without Docker

The [releases](https://github.com/Kavinraja-G/DailyRill/releases/latest) have one program each for Linux, macOS and Windows. For example, on a Linux server:

```sh
curl -fL -o dailyrill https://github.com/Kavinraja-G/DailyRill/releases/latest/download/dailyrill-linux-amd64
chmod +x dailyrill
./dailyrill
```

It keeps everything in a folder named `data` beside it. On a Mac, download it with `curl` too (`dailyrill-darwin-arm64`), because macOS blocks unsigned programs that come from a browser.

### Then

Open <http://localhost:8080> and create your account. **The first account is the admin,** so do this before others can reach the server.

To use it from other devices, put a proxy with HTTPS in front and set [`DAILYRILL_BASE_URL`](docs/configuration.md#general) to its address. There are also files for [Kubernetes](docs/kubernetes.md) and [Postgres](docs/configuration.md#postgres). To build it yourself, see [Development](DEVELOPMENT.md).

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
