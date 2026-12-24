# Backups and upgrades

## Where the data is

| In the data folder | |
|---|---|
| `dailyrill.db`, and `-wal`, `-shm` beside it | The database. The three belong together |
| `backups/` | Checked copies |
| `server.lock` | Stops two servers from using the same folder |

Do not copy `dailyrill.db` while the server runs: the newest changes may be in the `-wal` file. Use a backup instead.

## Backups

DailyRill makes a backup every day, checks it for damage, and keeps the last 7. A failed backup shows up in the log and under Settings.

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

## Upgrades

Replace the binary or image and restart. If the database needs changes, DailyRill first saves a copy named `before-upgrade-from-v….db`. To go back to an older version, restore that copy: older versions refuse a newer database.

## Locked out

```sh
dailyrill reset-password <username>           # new password, account turned on again
dailyrill reset-password -admin <username>    # also makes it an admin
```

If password login is off, set `DAILYRILL_PASSWORD_LOGIN=true` and restart.

## Health

`GET /healthz` answers 200 when the database can be read. `dailyrill healthcheck` does the same from the command line; the container uses it.
