# Kubernetes

There are two variants in [`deploy/kubernetes`](../deploy/kubernetes). Both need Kubernetes 1.30 or newer.

| | `sqlite` | `postgres` |
|---|---|---|
| Copies of DailyRill | One | Any number, 2 by default |
| During an update | Away for a few seconds | No interruption |
| If a node fails | Away until the volume is available elsewhere | Another copy goes on |
| You provide | Storage on a disk | A Postgres database and its backups |

Start with `sqlite` unless you already run Postgres or need it to be available all the time.

## SQLite

```sh
kubectl create namespace dailyrill
kubectl apply -n dailyrill -k deploy/kubernetes/sqlite
kubectl port-forward -n dailyrill service/dailyrill 8080:80
```

Open <http://localhost:8080> and create your account before you make the server public: the first account is the admin.

The volume must be on a disk. **Do not use NFS or SMB,** because SQLite can lose data there. If that is your default storage class, set `storageClassName` in `sqlite/volume.yaml`.

DailyRill makes a checked backup every day, but on the same volume. Its size must fit the database and all [backups you keep](configuration.md#general). Copy `/data/backups` elsewhere, or take snapshots of the volume.

## Postgres

You need Postgres 15 or newer. [CloudNativePG](https://cloudnative-pg.io) is a good way to run it in the cluster, and a managed database works as well.

```sh
kubectl create namespace dailyrill
kubectl create secret generic dailyrill -n dailyrill \
  --from-literal=database-url='postgres://user:password@host:5432/dailyrill?sslmode=require' \
  --from-literal=secret-key="$(openssl rand -hex 32)"
kubectl apply -n dailyrill -k deploy/kubernetes/postgres
```

- **Connect directly to Postgres,** or through a pooler in session mode. PgBouncer's transaction mode does not work, because DailyRill keeps locks and listens for messages on a connection.
- Each copy uses up to 11 connections.
- DailyRill does not back up Postgres. See [Backups and upgrades](operations.md#postgres).
- `secret-key` locks the secrets of authenticator apps. **Keep a copy of it** outside the cluster, but not beside the backups of the database. See [Two-factor login](operations.md#two-factor-login).

## Your own settings

Keep your changes in a small overlay of your own, so that updating is easy. This also works with Argo CD and Flux.

```yaml
# kustomization.yaml
namespace: dailyrill
resources:
  - https://github.com/Kavinraja-G/DailyRill//deploy/kubernetes/postgres?ref=v0.1.0
patches:
  - target: { kind: Deployment, name: dailyrill }
    patch: |
      - op: add
        path: /spec/template/spec/containers/0/env/-
        value: { name: DAILYRILL_BASE_URL, value: https://reader.example.com }
      - op: add
        path: /spec/template/spec/containers/0/env/-
        value: { name: DAILYRILL_TRUSTED_PROXIES, value: 10.42.0.0/16 }
```

- `DAILYRILL_BASE_URL` is also what passkeys belong to. Without it, or without HTTPS, nobody can use them.
- `DAILYRILL_TRUSTED_PROXIES` should be the network of the pods of your ingress controller. Without it, all visitors seem to have the same address, and one person's wrong passwords can lock out everyone who uses the same name.
- [`ingress.yaml`](../deploy/kubernetes/ingress.yaml) is an example for an Ingress.
- People can import files of up to 2 GB. The nginx Ingress refuses more than 1 MB unless you raise [its limit](operations.md#moving-to-another-server-or-database).
- All settings are in [Configuration](configuration.md).

## How several copies work together

All copies are equal and answer requests. One of them also fetches the feeds; its log says "this server fetches the feeds". If it stops, another takes over within about 5 seconds, or about 20 if its machine disappeared without a word.

Everything that matters is in the database: sessions, failed logins, and logins that are not finished yet, such as on their way through a provider or before the second step. A request may therefore go to any copy, and the Service needs no sticky sessions. Copies tell each other about new articles through Postgres.

More copies help with availability and with many readers. They do not make fetching faster.

## Health

| Address | Answers when | Used for |
|---|---|---|
| `/livez` | The program runs | Restarting a program that hangs |
| `/readyz` | It can also reach the database | Sending requests to this copy |

If Postgres is away, all copies stop being ready and wait. They are not restarted, and go on when it is back.

## Testing the manifests

`make test-kubernetes` creates a throwaway cluster with [kind](https://kind.sigs.k8s.io). It updates both variants while requests keep coming, logs in with every step going to another copy, and takes the database away for a minute. It never touches your other clusters.
