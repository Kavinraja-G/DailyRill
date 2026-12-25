# Contributing

Thank you for wanting to make DailyRill better. You do not have to write code for that.

## Ways to help

- **Report what does not work.** [Open an issue](https://github.com/Kavinraja-G/DailyRill/issues/new/choose) and choose the form that fits. Feeds that look wrong are worth reporting too: the web is full of odd ones.
- **Suggest something.** Describe what you want to do, not only the solution you have in mind.
- **Improve the documentation.** If something confused you, it will confuse others.
- **Send code.** Read on.

Security problems are the exception: please [report them in private](SECURITY.md).

## Before you write code

For a small fix, just open a pull request. For anything larger, **open an issue first**, so that you do not spend an evening on something that does not fit.

These ideas decide what fits. [Design decisions](docs/decisions.md) has the reasons.

- **Easy to run.** One program with one data folder. No feature may require another service.
- **Light.** It should feel fast on a small computer with many feeds.
- **Safe with data.** Nothing a person saved may get lost, and nobody may see what belongs to someone else.
- **Few settings and few dependencies.** Each one has to be understood and looked after for years.

## Making the change

1. Fork the repository and create a branch from `main`. [DEVELOPMENT.md](DEVELOPMENT.md) helps you get started.
2. Change one thing. Two topics are easier to review as two pull requests.
3. Add a test that fails without your change.
4. Update the documentation if something works differently now. If people will notice the change, add a line under "Unreleased" in [CHANGELOG.md](CHANGELOG.md). Write it for those who use DailyRill, not for those who program it.
5. Run the checks:

   | When | Command |
   |---|---|
   | Always | `make check` and `make test` |
   | You changed the web app | `make e2e` |
   | You changed a query or a table | `make test-postgres` |
   | You changed `deploy/kubernetes` | `make test-kubernetes` |

   They all run again on GitHub, so it is fine if you cannot run every one of them yourself.
6. Open a pull request and say what changes for the people who use DailyRill.

Commit messages start with the kind of change: `feat`, `fix`, `ui`, `docs`, `test` or `chore`. For example: `fix: keep the reading position after a refresh`.

## Review

Reviews look at these questions, in this order: Is it correct? Is it safe? Does it still work with many feeds and several users? Is there a test? Could it be simpler?

Comments are about the code, not about you. If you disagree, say so. Sometimes the reviewer is wrong.

## Licence

DailyRill is under the [GNU Affero General Public License](LICENSE), version 3 only, and so is everything you contribute.

Only send what you wrote yourself or are allowed to pass on under this licence. If part of it comes from another project, even rewritten in another language, say which project and which licence it has.

Everyone who takes part follows the [code of conduct](CODE_OF_CONDUCT.md).
