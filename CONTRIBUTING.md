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
| `make dist-build` or `go run ./scripts/build dist` | Pack the release archives into `out/dist` |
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

## Releases

release-please creates the releases from the commit messages. Nobody creates a tag or a release by hand.

1. Every push to `main` runs CI. Then release-please opens or updates a release pull request with the next version and the changelog. Before version 1.0.0, a breaking change raises the minor version.
2. Merge that pull request, with a merge commit, to release.
3. The [release workflow](.github/workflows/release.yml) creates the tag and a **draft** release. It builds the archives and the image once and tests these files on Linux and Windows, on amd64 and arm64.
4. It pushes the tested image, uploads the archives with `SHA256SUMS`, and creates attestations. Only then does the release become public.

If a job fails, the release stays a draft. Fix the cause and choose **Re-run failed jobs**.

To test the pipeline, open **Actions**, **Release** and **Run workflow**. This dry run tests and builds everything, checks that the app can create a token, and shows the next version. It creates no tag, release or image. Download the files from the page of the run.

The workflow needs the secrets `APP_ID` and `APP_PRIVATE_KEY` of the GitHub App `itzemoji-ci`. The app needs write access to the contents and pull requests of this repository.

The repository variable `UPDATE_NIX_PACKAGES` is off by default. Set it to `true` after `ItzEmoji/nix-packages` contains a package named `mailgo`.
