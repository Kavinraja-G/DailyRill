# Design decisions

Why things are the way they are, and what would make us change our minds.

## Go, as one static binary
Easy to deploy and to build for every platform, and many self-hosters can read it. SQLite is a pure-Go port (`modernc.org/sqlite`), so no C compiler is needed. It is slower than the C version, which has not mattered so far.

## SQLite first
One file, no second service, and transactions that survive a power cut. One process writes at a time, which suits a server for a household or a team.

## Postgres as an option
For people who already run it, or whose data must live on another machine. Both databases run the same queries, with small differences handled in `internal/store/db.go` and `search.go`. Two separate stores would drift apart.

DailyRill writes one transaction at a time to Postgres too. This keeps the rules that the code relies on, such as article ids becoming visible in order, and rules out a whole class of errors that would only show up under load. Reading happens in parallel. **Reconsider** if writing ever becomes the bottleneck.

## Several servers without Redis
Postgres already offers what they need to work together: locks to agree on one that fetches, and messages to tell each other what happened. Another service would be one more thing to run and to fail. Only one server fetches at a time, because that is simple and has been fast enough.

## No shared articles between users
See [Data model](data-model.md). **Reconsider** if large installs follow mostly the same feeds.

## One API for every client
The web app has no private endpoints. Whatever it can do, another client can do too, and the API gets tested by daily use.

## Svelte, built to static files
Small downloads and no JavaScript server. Bits UI provides the accessible menu, loaded when a menu is first opened. Dialogs use the browser's own `<dialog>`.

## Sessions in the database, not signed tokens
Logging out, disabling an account or changing a password takes effect at once.

## Two-factor login: apps and passkeys, never forced
Codes from an app work everywhere, also without HTTPS. Passkeys are better, because a fake login page cannot use them, but they need HTTPS and a fixed name. Codes by text message or email would need outside services and are weaker. Each person decides, because most servers are for a household. **Reconsider** a setting that requires it if larger teams ask.

Passkeys come from a maintained library, `go-webauthn`. The codes are 15 lines in `internal/auth/codes.go`, checked with the values in the standard.

## OIDC accounts are matched by issuer and subject
Never by email or username, because at some providers people can change those. An existing user connects their login under Settings.

## New OIDC users are refused by default
With a public provider such as Google, anyone in the world could otherwise create an account.

## Compatible phone apps are not supported yet
The Google Reader API would allow them, but it is large. The web app works on phones and can be installed from the browser.