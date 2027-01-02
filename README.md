# mailgo

mailgo is a mail server for testing email on your own computer. Your application sends email to it over SMTP. You read the email in the web UI or in a mail client over IMAP. Nothing ever reaches a real inbox.

> [!IMPORTANT]
> mailgo is for local testing only. It never delivers, forwards or relays email to another server, and it is not built to run on the public internet.

- SMTP, IMAP, web UI and database in one program, as a binary or as a container
- Several users, each with their own mailboxes and app passwords
- A catch-all store for mail to addresses that do not exist
- Runs on Linux and Windows, on amd64 and arm64

## Quick start: container

This works with Docker and Podman. With Podman, replace `docker` with `podman`.

```bash
docker run --rm --name mailgo -p 127.0.0.1:8080:8080 -p 127.0.0.1:1025:1025 -p 127.0.0.1:1143:1143 -v mailgo-data:/data ghcr.io/itzemoji/mailgo:latest
```

1. Open <http://localhost:8080> and create the admin account.
2. Follow the introduction: create a mailbox, generate an app password and copy the connection settings into your application.
3. Send an email. It appears in the mailbox without a page reload.

Press Ctrl+C to stop mailgo. Your data stays in the volume `mailgo-data`.

To use Compose instead, download [compose.yaml](compose.yaml) and run `docker compose up --detach`.

## Quick start: binary

1. Download the archive for your system from the [releases page](https://github.com/ItzEmoji/mailgo/releases) and unpack it. Or install mailgo with Go:

   ```bash
   go install github.com/itzemoji/mailgo/cmd/mailgo@latest
   ```

2. Start it. No configuration is needed.

   ```bash
   mailgo serve
   ```

3. Open <http://localhost:8080> and continue as described above.

Press Ctrl+C to stop mailgo.

To check a download, compare it with the file `SHA256SUMS` of the release, or verify where it was built:

```bash
gh attestation verify <archive> --repo ItzEmoji/mailgo
```

## Connect your application

| | SMTP (send) | IMAP (read) |
|---|---|---|
| Host | `localhost` | `localhost` |
| Port | `1025` | `1143` |
| Encryption | None, or STARTTLS with a certificate | None, or STARTTLS with a certificate |
| Login name | The mailbox address, for example `orders@test.local` | The mailbox address |
| Password | An app password of the mailbox | An app password of the mailbox |

Your account password works only in the web UI.

Every mailbox has a "Connection settings" page with examples for Go, Node.js, Python and a `.env` file, already filled in. This is the one for Python:

```python
import smtplib
from email.message import EmailMessage

address = "orders@test.local"

message = EmailMessage()
message["From"] = "app@example.com"
message["To"] = address
message["Subject"] = "Hello from Python"
message.set_content("It works.")

with smtplib.SMTP("localhost", 1025) as smtp:
    smtp.login(address, "your-app-password")
    smtp.send_message(message)
```

### Applications in containers

Inside a container, `localhost` is the container itself. Put your application on the same network as mailgo and use the service name as the host, for example `mailgo:1025`. [examples/compose-app](examples/compose-app) is a complete example:

```bash
cd examples/compose-app
docker compose up
```

### Thunderbird

1. Open **Account Settings**, then **Account Actions** and **Add Mail Account**.
2. Enter any name, the mailbox address and an app password that allows SMTP and IMAP. Choose to configure the account manually.
3. Enter these values for the incoming and the outgoing server:

   | | Incoming (IMAP) | Outgoing (SMTP) |
   |---|---|---|
   | Hostname | `localhost` | `localhost` |
   | Port | `1143` | `1025` |
   | Connection security | None | None |
   | Authentication method | Password, transmitted insecurely | Password, transmitted insecurely |
   | Username | The mailbox address | The mailbox address |

4. Thunderbird warns that the connection is not encrypted. This is fine on your own computer.

## Configuration

mailgo needs no configuration. To change something, use a flag, an environment variable or a config file. Flags override environment variables, and environment variables override the file.

| Setting in the file | Default | Meaning |
|---|---|---|
| `http_addr` | `127.0.0.1:8080` | Listen address of the web UI |
| `smtp_addr` | `127.0.0.1:1025` | Listen address of the SMTP server |
| `imap_addr` | `127.0.0.1:1143` | Listen address of the IMAP server |
| `data_dir` | See below | Directory for the database |
| `domain` | `test.local` | Domain for new mailboxes when you enter only a name |
| `smtp_auth` | `true` | Applications must sign in before they send email |
| `unknown_recipients` | `capture` | `capture` keeps mail for unknown addresses in the catch-all store, `reject` refuses it |
| `max_message_size` | `25MB` | Largest accepted message |
| `tls_cert`, `tls_key` | None | PEM files that turn on STARTTLS for SMTP and IMAP |
| `allow_insecure_auth` | `false` | Allow passwords without TLS on addresses other than loopback |
| `log_level` | `info` | `debug`, `info`, `warn` or `error` |
| `public_host` | `localhost` | Host name on the "Connection settings" page |
| `public_smtp_port` | `1025` | SMTP port on the "Connection settings" page |
| `public_imap_port` | `1143` | IMAP port on the "Connection settings" page |

The name of a flag uses hyphens, for example `--smtp-addr`. The name of an environment variable starts with `MAILGO_`, for example `MAILGO_SMTP_ADDR`.

mailgo reads its config file from `~/.config/mailgo/config.toml` on Linux and from `%AppData%\mailgo\config.toml` on Windows. Use `--config` or `MAILGO_CONFIG` for another place. [mailgo.example.toml](mailgo.example.toml) contains every setting with an explanation. The database is in the same directory unless you set `data_dir`.

## Commands

| Command | Purpose |
|---|---|
| `mailgo serve` | Start the mail server and the web UI |
| `mailgo reset-admin-password <name>` | Set a new random password for an admin and print it |
| `mailgo healthcheck` | Exit with 0 if SMTP, IMAP and the web UI all answer |
| `mailgo version` | Print version, commit and build date |

All commands accept the same settings, so use the same flags, variables or config file as for `mailgo serve`.

## Running in a container

**Data.** Everything is in `/data`. A named volume works without preparation. mailgo runs as user and group 65532, so a bind mount must be writable for that user:

```bash
mkdir mailgo-data && sudo chown 65532:65532 mailgo-data
docker run --rm --name mailgo -p 127.0.0.1:8080:8080 -v "$PWD/mailgo-data:/data" ghcr.io/itzemoji/mailgo:latest
```

With Podman, `-v "$PWD/mailgo-data:/data:U"` changes the owner for you. On systems with SELinux, also add the option `Z`.

**Hardening.** The image works with a read-only root filesystem, without capabilities and with `no-new-privileges`. `compose.yaml` turns all of this on.

**Passwords without TLS.** Connections into a container never come from loopback, so the image sets `MAILGO_ALLOW_INSECURE_AUTH=true`. This is acceptable because the examples publish the ports on `127.0.0.1` only, and the passwords do not leave your computer. If you publish the ports to other machines, use TLS:

```bash
docker run --rm --name mailgo -p 1025:1025 -p 1143:1143 -p 127.0.0.1:8080:8080 -v mailgo-data:/data -v "$PWD/certs:/certs:ro" -e MAILGO_TLS_CERT=/certs/cert.pem -e MAILGO_TLS_KEY=/certs/key.pem -e MAILGO_ALLOW_INSECURE_AUTH=false ghcr.io/itzemoji/mailgo:latest
```

User 65532 must be able to read both files. The web UI has no TLS of its own.

**Other ports.** If you publish other ports, tell the web UI about them, so that the connection settings are correct: `-p 127.0.0.1:2525:1025 -e MAILGO_PUBLIC_SMTP_PORT=2525`.

**Time zone.** Times are in UTC unless you set a zone, for example `-e TZ=Europe/Zurich`.

**Lost admin password.**

```bash
docker exec mailgo mailgo reset-admin-password <name>
```

## Troubleshooting

**A port is already in use.** mailgo names the service and the setting. Choose another port, for example `mailgo serve --http-addr 127.0.0.1:8081`.

**The sign-in to SMTP or IMAP fails.** Use the full mailbox address and an app password, not your account password. Check on the settings page of the mailbox that the app password allows SMTP or IMAP. mailgo logs every refused sign-in.

**"TLS is required".** The listener is not on a loopback address and has no certificate. Set `tls_cert` and `tls_key`, or `allow_insecure_auth` if only your computer can reach it.

**Go reports "unencrypted connection".** Without TLS, `net/smtp` sends passwords only to `localhost`. For another host name, use TLS, or turn off `smtp_auth` and pass `nil` as the auth argument.

**An email is not in the mailbox.** mailgo uses the envelope recipient and not the `To` header. Mail for an address without a mailbox is in the catch-all store, which admins find under **Admin**, **Status**.

**A browser on another machine cannot open the web UI.** mailgo listens on loopback only. Set `http_addr`, and remember that the web UI has no TLS.

## Build from source

You need the Go version from [go.mod](go.mod). The commands are the same in Bash and PowerShell.

```bash
git clone https://github.com/ItzEmoji/mailgo.git
cd mailgo
go run ./scripts/build
```

The binary is in `out`. `go run ./scripts/build all` builds all four release targets, and `make dist-build` (or `go run ./scripts/build dist`) also packs the release archives. The version comes from the last Git tag and the build number is the number of commits. Both are on the **About** page and in `mailgo version`. Build the image with `docker build --tag mailgo:dev .`.

See [CONTRIBUTING.md](CONTRIBUTING.md) for tests and commit rules.

## Design decisions

- **Delivery.** Each mailbox gets its own copy of a message. The copy shows only the envelope recipients of that mailbox, so a BCC recipient sees that they were addressed and nobody else does.
- **Messages stay unchanged.** mailgo stores every message byte for byte and adds no `Received` header. What you see is what your application sent.
- **App passwords** are random values with at least 128 bits. mailgo stores them as SHA-256 hashes, because a slow hash protects only passwords that people choose. Account passwords use Argon2id.
- **The catch-all store** belongs to no user. Admins can read it, but they cannot read the mailboxes of other users.
- **Deleting** a message in the web UI is permanent and does not use the Trash folder.
- **Mailbox addresses** contain ASCII characters only.
- **Remote content** in HTML email is blocked. You can load it for one view of one message.
- **Passwords without TLS** are accepted only on loopback addresses, unless you turn on `allow_insecure_auth`.
- **Sign-in** is blocked for a client after 10 failures in 5 minutes. A session lasts 30 days.
- **Unknown settings** in the config file are errors, so that a typing mistake does not go unnoticed.
- **IMAP** uses go-imap v2, which is still in beta. It covers every feature that mailgo needs and is actively maintained, while the last release of v1 is from 2022. The version is pinned, and no other package depends on its types.
- **The connection settings** show the default ports until you set the `public_*` settings. mailgo cannot know which ports a container publishes.

### Dependencies

| Module | Why |
|---|---|
| `emersion/go-smtp`, `go-imap`, `go-message`, `go-sasl` | The mail protocols and MIME, which mailgo does not implement itself |
| `modernc.org/sqlite` | SQLite without C code, so that cross-compilation needs no C toolchain |
| `golang.org/x/crypto` | Argon2id, which the standard library does not have |
| `BurntSushi/toml` | A config file format with comments, which the standard library does not have |
| `klauspost/compress` | Zstandard for the release archives, which the standard library does not have, not part of mailgo |
| `golang.org/x/sys` | Stops the program cleanly in the smoke test on Windows, not part of mailgo |

## License

[GPL-3.0](LICENSE)
