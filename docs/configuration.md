# Configuration

DailyRill is set up with environment variables. All are optional.

## General

| Variable | Default | Meaning |
|---|---|---|
| `DAILYRILL_LISTEN` | `:8080` | Address and port to listen on |
| `DAILYRILL_DATA_DIR` | `data` (`/data` in the container) | Folder for the SQLite database and its backups. Must be on a local disk. Not used with Postgres |
| `DAILYRILL_DATABASE_URL` | | Use Postgres instead of SQLite. See below |
| `DAILYRILL_BASE_URL` | | Public address, such as `https://reader.example.com`. Needed for OIDC. With `https`, cookies are sent only over HTTPS |
| `DAILYRILL_BACKUP_EVERY` | `24h` | How often to back up, in hours or days such as `12h` or `7d`, from `1h` to `366d`. `off` stops automatic backups. Not used with Postgres |
| `DAILYRILL_BACKUP_KEEP` | `7` | How many backups to keep, 1 to 1000. Each is a full copy of the database |
| `DAILYRILL_WORKERS` | `8` | Feeds fetched at the same time, 1 to 64 |
| `DAILYRILL_TRUSTED_PROXIES` | | Networks of your reverse proxies, such as `172.16.0.0/12` |
| `DAILYRILL_ALLOW_PRIVATE_NETWORKS` | | Private networks that feeds may be on, such as `192.168.1.0/24`. Applies to all users |

Lists are separated by commas or spaces.

## Postgres

SQLite is the default and suits almost everyone: it needs no second service, and DailyRill backs it up for you. Choose Postgres if you already run it, or if your data must live on another machine than DailyRill.

```sh
DAILYRILL_DATABASE_URL=postgres://user:password@host:5432/dailyrill?sslmode=verify-full
```

- Postgres 15 or newer. DailyRill creates its tables in an empty database, and only needs to own that database.
- To keep the password out of the environment, put the address into a file and set `DAILYRILL_DATABASE_URL_FILE` to its path.
- Add `search_path=name` to the address to use a schema other than `public`. The schema must exist.
- Several DailyRill servers can share one database. See [Kubernetes](kubernetes.md#how-several-copies-work-together).
- Connect directly or through a pooler in session mode, not through PgBouncer's transaction mode.
- **DailyRill does not back up Postgres.** See [Backups and upgrades](operations.md#postgres).
- A new Postgres database starts empty. Everyone can bring their data along; see [Moving to another server or database](operations.md#moving-to-another-server-or-database).

[`compose.postgres.yaml`](../compose.postgres.yaml) is a complete example.

## First admin

| Variable | Meaning |
|---|---|
| `DAILYRILL_ADMIN_USERNAME` | Creates this admin if there are no accounts yet |
| `DAILYRILL_ADMIN_PASSWORD` | Its password, at least 12 characters and not easy to guess. Or `DAILYRILL_ADMIN_PASSWORD_FILE` with the path of a file |

Later changes to these have no effect. Use the web app, or `dailyrill reset-password`.

## Single sign-on (OIDC)

Works with Authentik, Authelia, Keycloak, Google and other standard providers. Register this return address with the provider:

```
https://reader.example.com/api/v1/auth/oidc/callback
```

| Variable | Default | Meaning |
|---|---|---|
| `DAILYRILL_OIDC_ISSUER` | | The provider's issuer address. Turns OIDC on |
| `DAILYRILL_OIDC_CLIENT_ID` | | Required |
| `DAILYRILL_OIDC_CLIENT_SECRET` | | Or `DAILYRILL_OIDC_CLIENT_SECRET_FILE` |
| `DAILYRILL_OIDC_NAME` | `single sign-on` | Shown on the button: "Log in with …" |
| `DAILYRILL_OIDC_ALLOW_SIGNUP` | `false` | Create accounts for people who log in for the first time |
| `DAILYRILL_OIDC_ALLOWED_GROUPS` | | With sign-up on, only members of these groups |
| `DAILYRILL_OIDC_ALLOWED_DOMAINS` | | With sign-up on, only verified emails at these domains |
| `DAILYRILL_OIDC_GROUPS_CLAIM` | `groups` | Where the provider lists groups |
| `DAILYRILL_OIDC_SCOPES` | `openid profile email` | |
| `DAILYRILL_PASSWORD_LOGIN` | `true` | Set to `false` to allow only OIDC |

If both groups and domains are set, matching either one is enough. The limits apply to creating accounts. To stop someone who already has one, turn the account off under Settings.

To move the admin to OIDC: log in with the password, choose **Connect** under Settings, check that the new login works, then turn password login off.
