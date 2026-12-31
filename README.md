# DailyRill

A fast, self-hosted feed reader. One small program, one data folder, and your own calm stream of things to read, for one person or several.

![The article list and reader](docs/images/reader.png)

> [!NOTE]
> DailyRill is young. Until version 1.0, an update may need something from you, so look at the [changelog](CHANGELOG.md) first.

## Features

<table>
<tr>
<td><b>Reading</b></td>
<td>List and grid views, dark and light themes, your own accent color, and article text the way you like it. Full-text search, stars and keyboard shortcuts. <a href="docs/phone.md">On your phone</a>, install it like an app and swipe through your articles.</td>
</tr>
<tr>
<td><b>Feeds</b></td>
<td>RSS, Atom and JSON feeds and YouTube channels, sorted into nested folders. Paste the address of a website, and DailyRill finds its feed. Scripts and tracking pixels are removed from articles.</td>
</tr>
<tr>
<td><b>Your&nbsp;data</b></td>
<td>Move in <a href="docs/operations.md#moving-from-freshrss">from FreshRSS</a> with articles, stars and read marks, or from any reader with your list of feeds (OPML). Move out with everything, in a <a href="docs/export-format.md">simple, documented format</a>. With SQLite, there is a checked backup every day.</td>
</tr>
<tr>
<td><b>Privacy</b></td>
<td>DailyRill tells nobody what you read. Pictures in articles load from the original websites.</td>
</tr>
<tr>
<td><b>Accounts</b></td>
<td>One server for several people, each with their own feeds. Log in with a password, a passkey or single sign-on (OIDC). Two-factor login for everyone who wants it.</td>
</tr>
<tr>
<td><b>Running&nbsp;it</b></td>
<td>One program for Linux, macOS and Windows, or a small container. SQLite is inside, and Postgres works too. Files for Docker Compose and <a href="docs/kubernetes.md">Kubernetes</a>, and an <a href="api/openapi.yaml">HTTP API</a> for your own tools.</td>
</tr>
</table>

![The grid view](docs/images/grid.png)

![On a phone: the list, a swipe that marks an article read, and an open article](docs/images/phone.png)

**Not there yet:** playing podcasts, reading articles offline, apps that use the Google Reader API, and languages other than English.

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
| Reading | [On your phone](docs/phone.md) |
| Running a server | [Configuration](docs/configuration.md), [Backups and upgrades](docs/operations.md), [Changelog](CHANGELOG.md), [Kubernetes](docs/kubernetes.md) |
| Working on the code | [Development](DEVELOPMENT.md), [Architecture](docs/architecture.md), [Data model](docs/data-model.md), [Performance](docs/performance.md) |
| Understanding choices | [Design decisions](docs/decisions.md), [Security](docs/security.md), [Visual design](docs/visual-design.md) |
| Building a client | [API description](api/openapi.yaml) (OpenAPI 3.1), [The export file](docs/export-format.md) |

## Help and contributing

Something does not work, a feed looks wrong, or you have an idea? [Open an issue](https://github.com/Kavinraja-G/DailyRill/issues/new/choose). To change something yourself, start with [CONTRIBUTING.md](CONTRIBUTING.md). Please report security problems [in private](SECURITY.md).

## Licence

Copyright © 2026 Kavinraja Ganesan. DailyRill is free software under the [GNU Affero General Public License](LICENSE), version 3 only.