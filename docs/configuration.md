# Configuration

DailyRill is set up with environment variables. All are optional.

## General

| Variable | Default | Meaning |
|---|---|---|
| `DAILYRILL_LISTEN` | `:8080` | Address and port to listen on |
| `DAILYRILL_DATA_DIR` | `data` (`/data` in the container) | Folder for the database and backups. Must be on a local disk |
| `DAILYRILL_BASE_URL` | | Public address, such as `https://reader.example.com`. Needed for OIDC. With `https`, cookies are sent only over HTTPS |
| `DAILYRILL_WORKERS` | `8` | Feeds fetched at the same time, 1 to 64 |
| `DAILYRILL_TRUSTED_PROXIES` | | Networks of your reverse proxies, such as `172.16.0.0/12` |
| `DAILYRILL_ALLOW_PRIVATE_NETWORKS` | | Private networks that feeds may be on, such as `192.168.1.0/24`. Applies to all users |

Lists are separated by commas or spaces.

## First admin

| Variable | Meaning |
|---|---|
| `DAILYRILL_ADMIN_USERNAME` | Creates this admin if there are no accounts yet |
| `DAILYRILL_ADMIN_PASSWORD` | Its password, at least 10 characters. Or `DAILYRILL_ADMIN_PASSWORD_FILE` with the path of a file |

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
