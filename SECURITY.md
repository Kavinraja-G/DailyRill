# Security policy

## Report a problem

**Please do not open a public issue.** Others could use the problem before there is a fix.

Use [Report a vulnerability](https://github.com/Kavinraja-G/DailyRill/security/advisories/new) instead, which you also find under the **Security** tab of the repository. Only the maintainers can read it.

These details help:

- What an attacker can do, and what they need for it, such as an account or a feed that someone follows
- The steps to repeat it, or a small example
- The version, which is at the bottom of Settings, and whether you use SQLite or Postgres

DailyRill is a small project, so an answer can take a few days. Once there is a fix, it is released together with a description of the problem. You are named in it if you like.

Examples of what we want to know:

- Reading or changing another person's data
- Getting in without a login, or more rights than one should have
- A feed, website or imported file that runs scripts in the browser, reaches a private network, or stops the server

[docs/security.md](docs/security.md) describes how DailyRill protects against these, and its known limits. What is listed there as a known limit is not news to us, but ideas for improving it are welcome as a normal issue.
