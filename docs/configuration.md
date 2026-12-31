# Configuration

DailyRill is set up with environment variables. All are optional.

## General

| Variable | Default | Meaning |
|---|---|---|
| `DAILYRILL_LISTEN` | `:8080` | Address and port to listen on |
| `DAILYRILL_DATA_DIR` | `data` (`/data` in the container) | Folder for the SQLite database, its backups and the secret key. Must be on a local disk. Not used with Postgres |
| `DAILYRILL_DATABASE_URL` | | Use Postgres instead of SQLite. See below |
| `DAILYRILL_BASE_URL` | | Public address, such as `https://reader.example.com`. Needed for OIDC and for passkeys. With `https`, cookies are sent only over HTTPS |
| `DAILYRILL_SECRET_KEY` | A file in the data folder; with Postgres none | Locks the secrets of authenticator apps. At least 32 characters. Or `DAILYRILL_SECRET_KEY_FILE` with the path of a file. See below |
| `DAILYRILL_BACKUP_EVERY` | `24h` | How often to back up, in hours or days such as `12h` or `7d`, from `1h` to `366d`. `off` stops automatic backups. Not used with Postgres |
| `DAILYRILL_BACKUP_KEEP` | `7` | How many backups to keep, 1 to 1000. Each is a full copy of the database |
| `DAILYRILL_WORKERS` | `8` | Feeds fetched at the same time, 1 to 64 |
| `DAILYRILL_TRUSTED_PROXIES` | | Networks of your reverse proxies, such as `172.16.0.0/12` |
| `DAILYRILL_ALLOW_PRIVATE_NETWORKS` | | Private networks that feeds may be on, such as `192.168.1.0/24`. Applies to all users |

Lists are separated by commas or spaces.

## Two-factor login

Everyone decides for themselves, under **Settings > Security**. What each way needs from the server:

- **Authenticator apps** need a secret key. To check the codes, the server has to know the same secret as the app. The database holds that secret only in locked form, and the key is kept somewhere else, so a stolen database or backup is not enough. With SQLite, DailyRill makes the key on the first start and keeps it in `secret.key` in the data folder. With Postgres, make one and give it to all servers that share the database:

  ```sh
  DAILYRILL_SECRET_KEY=$(openssl rand -hex 32)
  ```

- **Passkeys** need no key, but HTTPS and `DAILYRILL_BASE_URL`. They belong to exactly that name. If it changes, people have to add new ones. A name such as `reader.example.com` works; an IP address or a bare name such as `nas` does not. `http://localhost:8080` works for trying it out.

Whoever logs in through OIDC is not asked for a second step here, because that is the provider's job. With `DAILYRILL_PASSWORD_LOGIN=false`, apps and passkeys are not used.

[Two-factor login](operations.md#two-factor-login) in the operations guide says what to do about a lost phone or key.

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
- Set `DAILYRILL_SECRET_KEY` if people should be able to use authenticator apps. See [Two-factor login](#two-factor-login).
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

Works with standard providers. Tested with Authelia 4.39, Authentik 2026.11, Keycloak and Pocket ID 2.19. Google should work too, but is not tested. Register this return address with the provider:

```
https://reader.example.com/api/v1/auth/oidc/callback
```

| Variable | Default | Meaning |
|---|---|---|
| `DAILYRILL_OIDC_ISSUER` | | The provider's issuer address. Turns OIDC on. Without it, there is no login button |
| `DAILYRILL_OIDC_CLIENT_ID` | | Required |
| `DAILYRILL_OIDC_CLIENT_SECRET` | | Or `DAILYRILL_OIDC_CLIENT_SECRET_FILE` |
| `DAILYRILL_OIDC_NAME` | `single sign-on` | Shown on the button: "Log in with …" |
| `DAILYRILL_OIDC_ALLOW_SIGNUP` | `false` | Create accounts for people who log in for the first time |
| `DAILYRILL_OIDC_ALLOWED_GROUPS` | | With sign-up on, only members of these groups |
| `DAILYRILL_OIDC_ALLOWED_DOMAINS` | | With sign-up on, only verified emails at these domains |
| `DAILYRILL_OIDC_GROUPS_CLAIM` | `groups` | Where the provider lists groups |
| `DAILYRILL_OIDC_SCOPES` | `openid profile email` | |
| `DAILYRILL_PASSWORD_LOGIN` | `true` | Set to `false` to allow only OIDC |

What the providers need:

| Provider | Issuer | To get groups |
|---|---|---|
| Authelia | `https://auth.example.com` | Allow the scope `groups` for the client, and set `DAILYRILL_OIDC_SCOPES="openid profile email groups"` |
| Authentik | `https://auth.example.com/application/o/dailyrill/`, with the slash at the end. `dailyrill` is the slug of the application | Nothing, they are part of `profile` |
| Keycloak | `https://auth.example.com/realms/your-realm` | Add a mapper of the type "Group Membership" to the client, with the claim name `groups` and "Full group path" off |
| Pocket ID | `https://id.example.com` | Set `DAILYRILL_OIDC_SCOPES="openid profile email groups"` |

If both groups and domains are set, matching either one is enough. The limits apply to creating accounts. To stop someone who already has one, turn the account off under Settings.

To move the admin to OIDC: log in with the password, choose **Connect** under **Settings > Account**, check that the new login works, then turn password login off.
