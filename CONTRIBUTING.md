# Contributing

## Development setup

You need the Go version from [go.mod](go.mod) and Git. All commands work in Bash and in PowerShell.

| Command | Purpose |
|---|---|
| `go run ./cmd/mailgo serve` | Start mailgo from source |
| `go test ./...` | Run all tests, including those with a complete server |
| `go vet ./...` and `golangci-lint run` | Find mistakes, with the golangci-lint version from [ci.yml](.github/workflows/ci.yml) |
| `go run ./scripts/build` | Build for your machine into `out` |
| `go run ./scripts/build all` | Build all release targets |
| `go run ./scripts/smoke binary <file>` | Test a finished binary over SMTP, IMAP and HTTP |
| `go run ./scripts/smoke container docker <image>` | Test an image, also with `podman` |
| `go run ./scripts/commitlint main..HEAD` | Check your commit messages |

## Structure

| Package | Content |
|---|---|
| `internal/store` | SQLite database. Nothing else contains SQL |
| `internal/service` | All rules: permissions, delivery, passwords |
| `internal/smtpd`, `internal/imapd`, `internal/web` | Protocols. They use the service and never the store for a decision |
| `internal/message` | Reads MIME messages for the web UI |
| `internal/app` | Starts and stops everything |
| `internal/e2e` | The core workflow, shared by tests and smoke tests |

mailgo must never connect to another mail server. Do not add code that sends email out.

## Commits

- One commit contains one logical change that builds and passes its tests.
- Follow [Conventional Commits](https://www.conventionalcommits.org): `type(scope): description`, in the imperative, in lower case, without a final period.
- Types: `feat`, `fix`, `docs`, `test`, `refactor`, `perf`, `build`, `ci`, `chore`.
- Scopes match the code: `smtp`, `imap`, `web`, `admin`, `auth`, `store`, `config`, `release`.
- Explain the reason in the body when the change does not show it.
- Mark a breaking change with `!` and a `BREAKING CHANGE:` footer.

Sign your commits with your own GPG key:

```bash
git config --local user.signingkey <key ID>
git config --local commit.gpgsign true
git log -1 --show-signature
```

## Pull requests

Work on a branch and open a pull request. CI must pass. Pull requests are merged with a **merge commit**. "Squash and merge" and "Rebase and merge" replace the commits, and their signatures are lost.
