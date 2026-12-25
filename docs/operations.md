# Backups and upgrades

## Where the data is

| In the data folder | |
|---|---|
| `dailyrill.db`, and `-wal`, `-shm` beside it | The database. The three belong together |
| `backups/` | Checked copies |
| `server.lock` | Stops two servers from using the same folder |

Do not copy `dailyrill.db` while the server runs: the newest changes may be in the `-wal` file. Use a backup instead.

## Backups

DailyRill makes a backup every day, checks it for damage, and keeps the last 7. A failed backup is tried again an hour later, and shows up in the log and under Settings.

Change this with [`DAILYRILL_BACKUP_EVERY` and `DAILYRILL_BACKUP_KEEP`](configuration.md#general). Each backup is a full copy, so plan disk space for all of them. A backup made by hand counts too: the next automatic one comes a full interval after it.

If other software backs up your server, `DAILYRILL_BACKUP_EVERY=off` stops the automatic ones. It must take a snapshot of the whole data folder at one moment, or copy a file made with `dailyrill backup`. Before an upgrade changes the database, DailyRill always makes a copy, and keeps the last 3 of those.

A backup on the same disk does not survive the loss of that disk. **Copy `backups/` to another machine**, for example with a nightly `rsync` or your usual backup tool.

```sh
dailyrill backup            # make one now; the server can keep running
dailyrill restore <file>    # stop the server first
```

Restoring checks the file first and keeps the previous database as `before-restore-….db`. Delete that file once you are happy with the result.

With Docker Compose:

```sh
docker compose exec dailyrill dailyrill backup
docker compose stop
docker compose run --rm dailyrill restore /data/backups/<file>
docker compose up -d
```

## Moving to another server or database

A backup moves a whole SQLite server: copy it over and use `dailyrill restore`. In all other cases, such as from SQLite to Postgres, each person brings their own data:

1. On the old server, under **Settings > Import & export**, export everything.
2. On the new server, create the account and import the file in the same place.

Importing only adds, so it does not matter if the new account already has something in it. If it is interrupted, import the file again. [The export file](export-format.md) describes what is in it.

Uploads can be up to 2 GB. **Proxies often allow far less.** With nginx, set `client_max_body_size 2g;`. With the nginx Ingress on Kubernetes, add the annotation `nginx.ingress.kubernetes.io/proxy-body-size: 2g`. Or import the file on the server, where there is no limit:

```sh
dailyrill import <username> <file>    # the server can keep running
```

With Docker Compose:

```sh
docker compose cp dailyrill-export-2026-12-25.zip dailyrill:/data/
docker compose exec dailyrill dailyrill import <username> /data/dailyrill-export-2026-12-25.zip
```

During an upload, the file is in the data folder, or with Postgres in the system's folder for temporary files (`TMPDIR`).

## Moving from FreshRSS

Your feeds, categories, articles, stars and read marks come along:

1. In FreshRSS, open **Import/export** and choose **Download user database as SQLite**. If that is not offered, whoever runs the server can make the file with `./cli/export-sqlite-for-user.php --user <name> --filename <file>`. The ZIP file from the same page is not enough, because it has only part of the articles.
2. In DailyRill, open **Settings > Import & export** and import that file. Limits of proxies apply here too, and `dailyrill import <username> <file>` works around them.

DailyRill then tells you what it could not take over:

- **Labels.** DailyRill has none.
- **Muted feeds** are fetched again.
- **Feeds that FreshRSS makes from web pages** keep their articles, but get no new ones.

Filters and other options of feeds are not in DailyRill either. Passwords of private feeds become part of the feed's address.

FreshRSS changes the ids of some articles. DailyRill works out the original ones, so that articles do not come back as new. In rare cases, when a feed uses unusual ids, a few recent articles can appear twice.

## Postgres

With Postgres, `backup`, `restore` and automatic backups are not available, because Postgres has better tools. Use the automatic backups of your provider, or run this every day and copy the file to another machine:

```sh
docker compose -f compose.postgres.yaml exec -T db pg_dump -U dailyrill -Fc dailyrill > dailyrill.dump
```

To restore, stop DailyRill and load the file into the database:

```sh
docker compose -f compose.postgres.yaml stop dailyrill
docker compose -f compose.postgres.yaml exec -T db pg_restore -U dailyrill -d dailyrill --clean --if-exists < dailyrill.dump
docker compose -f compose.postgres.yaml start dailyrill
```

**Make such a copy before every upgrade.** DailyRill does so only for SQLite.

## Upgrades

Read the [changelog](../CHANGELOG.md) first. If you have to do something, it says so at the top of the version. Then replace the binary or image and restart. If a SQLite database needs changes, DailyRill first saves a copy named `before-upgrade-from-v….db`. To go back to an older version, restore that copy: older versions refuse a newer database.

## Locked out

```sh
dailyrill reset-password <username>           # new password, account turned on again
dailyrill reset-password -admin <username>    # also makes it an admin
```

If password login is off, set `DAILYRILL_PASSWORD_LOGIN=true` and restart.

## Health

`GET /readyz` answers 200 when the database can be read, and `GET /livez` whenever the program runs. `GET /healthz` is the same as `/readyz`. `dailyrill healthcheck` does the same from the command line; the container uses it.
