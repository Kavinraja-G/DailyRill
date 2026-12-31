# Architecture

DailyRill is one Go program. It serves the web app and an HTTP API, fetches feeds in the background, and keeps everything in one database: SQLite, or Postgres if you prefer.

```mermaid
flowchart LR
  web[Web app] -->|/api/v1| api
  later[Later: desktop and mobile apps] -.->|/api/v1| api
  subgraph program [dailyrill]
    api[internal/api] --> store[internal/store]
    api --> scheduler[internal/scheduler]
    scheduler --> feed[internal/feed]
    scheduler --> store
    scheduler -->|events| events[internal/events]
    events -->|live updates| api
    api --> auth[internal/auth]
  end
  store --> db[(SQLite or Postgres)]
  feed --> sites[Websites]
  auth --> idp[OIDC provider]
```

## Packages

| Package | Job | Knows nothing about |
|---|---|---|
| `cmd/dailyrill` | Commands, start-up, shutdown, scheduled backups | |
| `internal/config` | Reads and checks environment variables | |
| `internal/api` | HTTP: routes, sessions, permissions, serving the web app | SQL |
| `internal/store` | All SQL, migrations, backups | HTTP |
| `internal/scheduler` | Which feed to fetch when; saving results | HTTP, SQL |
| `internal/feed` | Download, parse and sanitise one feed; find a site's feeds and icon | The database |
| `internal/auth` | Passwords, tokens, app codes, passkeys, the secret key, the OIDC exchange | HTTP handlers, the database |
| `internal/events` | Tells other parts what happened | Who listens |
| `internal/pgtest` | Lets tests run on Postgres | |
| `internal/opml` | Reads and writes OPML | |
| `internal/userdata` | Reads and writes export files | The database |
| `internal/xmlclean` | Repairs common faults in XML files, for feeds and OPML | |
| `web` | The Svelte app, embedded into the program | |

`api/openapi.yaml` is the contract between server and clients. A test compares it with the server's routes, and the web app's types are generated from it.

## How an article arrives

1. The scheduler asks the store which feeds are due. It runs up to 8 fetches at once (`DAILYRILL_WORKERS`) and at most 2 per website.
2. `feed.Fetch` sends a conditional request, so an unchanged feed costs one small "304 Not Modified" answer.
3. Reading stops after 10 MB. Of a longer RSS or Atom feed, the complete articles up to there are used, unless it lists the oldest ones first; then new ones would be missing, and it counts as failed. The response is converted to UTF-8, parsed, and its HTML sanitised. Only sanitised HTML is ever stored. Feeds over 1 MB are parsed one at a time, because that takes several times their size in memory.
4. `store.SaveFetch` compares each item with what it has. New items are added. Items the publisher edited are updated and stay read or starred.
5. The scheduler sets the next fetch: about twice per expected post, between 15 minutes and 6 hours. The pace comes from the dates in the feed itself as well as from stored articles, so a new busy feed is checked often from the start. After errors it waits 30 minutes, then doubles up to a day, and respects `Retry-After`. If the result cannot be saved, for example because the disk is full, it pauses for a minute instead of fetching the feed again at once.
6. If there is something new, or the feed starts or stops failing, a `feed.updated` event reaches the user's open browsers, which reload their counts and ask which articles are newer than the list on screen. They ask instead of adding up events, because events can be missed. If a proxy answers with an error page while the server restarts, the app connects again after 10 seconds. Hidden tabs drop this connection and catch up when shown, because browsers allow only about six per server over plain HTTP.

Icons take their own path beside this, so a slow site never delays articles. After a feed loads, the scheduler looks up its website's icon (`feed.Icon`) and stores it. It looks again after 30 days, or after 7 if the site had none.

## Several servers on one Postgres

```mermaid
flowchart LR
  browsers[Browsers] --> A & B
  A[Server A, the leader] -->|fetches feeds| sites[Websites]
  A <--> db[(Postgres)]
  B[Server B] <--> db
```

All servers answer requests. The one that holds a lock in Postgres is the leader and also runs the scheduler (`Lead` in `internal/store/postgres.go`). When its connection ends, for whatever reason, another gets the lock.

Events travel through Postgres (`Notify` and `Listen`), so a browser on server B hears what server A fetched. Events may get lost when a connection breaks. That is why they only say "look again" and never carry data that someone relies on.

**Nothing that matters may live only in one server's memory.** The next request may reach another server, and this one may be gone. Login attempts and unfinished logins are in the database for that reason. Limits that protect the server itself, such as hashing two passwords at a time, stay in memory.

With SQLite there is exactly one server. It runs the same code, and is always the leader.

## How a request is handled

`internal/api/server.go` lists every route in one place and marks it `public`, `user` or `admin`. The wrapper loads the user from the session before the handler runs. Handlers pass the user's id to every store method, and each query filters by it. A test calls every route as the wrong user to make sure of that.

## The web app

A SvelteKit app built to static files. There is no server-side JavaScript.

| File in `web/src/lib` | Job |
|---|---|
| `api.ts` | The only module that talks to the server |
| `platform.ts` | The only module for features that differ between a browser and a future app: storage, sharing, saving files, the server's address |
| `session`, `library`, `stream` (`.svelte.ts`) | State: who is logged in and their display settings, folders and feeds, the current article list |
| `task.svelte.ts` | Runs a server action, blocks a second click, and reports the result |
| `accent.ts` | Accent colors, and making any color readable in both themes |
| `rows.ts` | Row positions for the virtual list, and the stream drawing beside it |

Settings open in a dialog over the reader, so changes to the look show at once behind it. The address remembers it (`?settings=people`), and its code loads only when it is first opened. To add a section, create a component in `web/src/lib/components/settings` and list it in `SettingsDialog.svelte` there.

The address bar holds what is on screen (`/?feed=3&article=9`), so the back button, reloads and bookmarks work.

Theme, accent, view and article text options belong to the account and follow it into every browser. The browser keeps a copy of them, and of changes the server has not received yet (`Preferences` in `session.svelte.ts`). A small script in `web/src/app.html` applies the theme and accent before the first paint. It reads the browser's storage directly, because the app has not loaded yet.

Lists of any length stay fast because only visible rows exist on the page. Row heights are fixed, so nothing has to be measured.

## Where to extend it

| To add | Do this |
|---|---|
| A desktop or mobile app | Wrap the web app, and give `platform.ts` native versions. Accept a token beside the cookie in `currentUser` (`internal/api/account.go`); sessions are already plain tokens. |
| Another client API, such as Google Reader | Add a package beside `internal/api` that calls the same store methods |
| Webhooks or plugins | Subscribe to `internal/events`. It only sends events per user today; add a way to subscribe to all |
| More speed for writing | Allow parallel writes on Postgres. Today `write` in `internal/store/store.go` lets one transaction write at a time, over all servers, and much code relies on that |
| Another way to log in | Verify the person, then call `finishLogin` (`internal/api/security.go`). If it is no stronger than a password, ask for the second step first, as `login` does |
| A route that changes what protects accounts | Give it the check `fresh` in `internal/api/server.go`, write "(recent login)" in its summary in `api/openapi.yaml`, and call it through `sure` in `web/src/lib/api.ts` |

We add an interface when a second implementation arrives, not before.
