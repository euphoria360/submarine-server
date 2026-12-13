# submarine-server

A self-hostable sync server for the [Submarine](https://github.com/SinaXhpm/Submarine) SSH client: a single static Go binary (`CGO_ENABLED=0`, compatible with glibc Linux, musl/OpenWrt, Windows x64, and `FROM scratch` containers) backed by a single SQLite file.

It implements the wire contract in [docs/selfhost/SERVER_SPEC.md](https://www.google.com/search?q=docs/selfhost/SERVER_SPEC.md): accounts, personal profile sync, identity keys, and shared profiles. The server is zero-knowledge—it stores only client-encrypted ciphertext, emails, profile/share names, and record metadata.

## Features

* **Single binary, zero runtime dependencies:** Static Go binary with embedded SQLite (`modernc.org/sqlite`), embedded admin templates/CSS, and no external database or runtime required.
* **Built-in HTTPS & self-signed LAN TLS:** Bring your own PEM cert/key or pass `--tls-self-signed` to auto-generate and persist an ECDSA P-256 certificate in the data directory with automatic LAN IP/hostname SANs and SHA-256 fingerprint display.
* **Flexible configuration:** Supports CLI flags, environment variables, and `submarine.conf` (auto-discovered next to the binary or in `/etc/submarine-server/submarine.conf`).
* **Admin Web UI:** Manage users, per-profile storage, shares, sign-up allowlist, TLS fingerprint, database backups/`VACUUM`, and live **Logs & Auth Codes** (`/logs`) for offline/no-SMTP sign-ups.
* **Linux & OpenWrt installer:** POSIX `install.sh` supporting `install`, `update`, and `uninstall` with automatic `systemd` (Debian/Ubuntu) and `procd` (OpenWrt) service setup.

---

## Quick start

### Option A: Linux / OpenWrt installer (`install.sh`)

Download and extract the release archive for your architecture (`linux-amd64` or `linux-arm64`), then run:

```sh
# Standard FHS layout (/usr/local/bin, /etc/submarine-server, /var/lib/submarine-server)
sudo sh install.sh install

# Or install everything into a single self-contained directory (e.g. /opt)
sudo sh install.sh install --dir /opt/submarine-sync-server
```

To upgrade or remove later:

```sh
sudo sh install.sh update    # stops service, replaces binary, preserves config & DB, restarts
sudo sh install.sh uninstall # removes service & binary (asks before deleting config/data)
```

### Option B: Standalone binary (LAN with self-signed HTTPS)

Run directly on Linux or Windows with auto-generated TLS and the Admin Web UI enabled:

```sh
./submarine-server \
  --listen 0.0.0.0:8443 \
  --tls-self-signed \
  --admin-addr 0.0.0.0:8444 \
  --admin-password "your-strong-password"
```

### Option C: Docker / Cloudflare Tunnel

```sh
docker build -t submarine-server .
docker run -d --name submarine \
  -p 127.0.0.1:8080:8080 \
  -e ALLOW_INSECURE_HTTP=true \
  -v submarine-data:/data \
  submarine-server
docker exec submarine /submarine-server user create you@example.com
```

[compose.example.yml](https://www.google.com/search?q=compose.example.yml) runs it behind a Cloudflare Tunnel whose `cloudflared` runs on the host, with the port bound to loopback.

#### Behind Cloudflare

* **Don't put Cloudflare Access, Bot Fight Mode, or other challenges in front of the API hostname.** The app is a native client, not a browser; a challenge page shows up in the app as `BAD_RESPONSE`.
* Set `TRUST_PROXY_HEADER=CF-Connecting-IP` so rate limits see real client IPs. Only do this when the port is reachable *only* through the tunnel (e.g. bound to `127.0.0.1`).
* Cloudflare's 100 MB request-body limit is above the server's 20 MB default, and its 100 s timeout is longer than the client's 60 s.

---

## LAN / offline sign-up (without SMTP)

When running on a local network without SMTP or internet access:

1. Start the server with `--tls-self-signed` (or `TLS_SELF_SIGNED=true` in `submarine.conf`).
2. Open the Admin Web UI (`https://<server-ip>:<admin-port>`) and go to the **Server** tab to view the certificate's **SHA-256 fingerprint**.
3. In the Submarine app, open **Cloud Sync → Sync server → Change**, enter `https://<server-ip>:<api-port>`, compare the fingerprint, and accept the self-signed certificate.
4. In the app, tap **Create account** (or **Forgot password** / **Sign in by email**) and enter your email.
5. Open the **Logs** tab (`/logs`) in the Admin Web UI to copy the one-time 32-character code from the **Local Mail Outbox** (no SSH or stdout access needed).

Alternatively, you can pre-create an account from the **Users** tab in the Admin Web UI or via `submarine-server user create you@example.com`.

---

## TLS / HTTPS rules

* **Loopback addresses** (`127.0.0.1`, `::1`, `localhost`): plain HTTP is allowed by default.
* **Non-loopback addresses** (`0.0.0.0`, LAN IPs, etc.) on either `LISTEN_ADDR` or `ADMIN_ADDR`: **HTTPS is mandatory**. You must provide one of:
  1. `--tls-self-signed` / `TLS_SELF_SIGNED=true`: generates and persists `cert.pem` and `key.pem` in the database directory (ECDSA P-256, 10-year validity). SANs automatically include `localhost`, `127.0.0.1`, `::1`, the machine hostname, `<hostname>.local`, active interface IPs, and any extras in `--tls-sans` / `TLS_SANS`.
  2. `--tls-cert <path>` + `--tls-key <path>` (`TLS_CERT` / `TLS_KEY`): use your own PEM certificate and private key.
  3. `--insecure-http` / `ALLOW_INSECURE_HTTP=true`: explicit escape hatch for containerized or reverse-proxy setups that bind `0.0.0.0` behind TLS termination.

---

## Configuration

Settings can be provided via **CLI flags**, **environment variables**, or a **`submarine.conf`** file (`KEY=VALUE` lines, `#` comments).

**Precedence:** `CLI flags > environment variables > config file > defaults`

**Config file lookup order:**

1. Path passed via `-c` / `--config <path>` (errors if missing).
2. `submarine.conf` in the same directory as the `submarine-server` executable.
3. `/etc/submarine-server/submarine.conf`.

See [submarine.conf.example](https://www.google.com/search?q=submarine.conf.example) for a commented template.

| Config / Env key | CLI flag | Default | Description |
| --- | --- | --- | --- |
| *(config path)* | `-c`, `--config` | auto | Path to `submarine.conf` |
| `LISTEN_ADDR` | `--listen` | `:8080` | Sync API listen address |
| *(port override)* | `-p`, `--port` | *(from `LISTEN_ADDR`)* | Override listening port while keeping host |
| `DB_PATH` | `--db` | `/data/submarine.db` (Docker) or `data/submarine.db` | SQLite database file path |
| `BASE_PATH` | `--base-path` | *(empty)* | URL path prefix (e.g. `/submarine`) |
| `SIGNUP` | `--signup` | `allowlist` | `open`, `allowlist` (requires `allow add`), or `closed` (`user create` only) |
| `TLS_CERT` | `--tls-cert` | *(empty)* | PEM certificate path (requires `TLS_KEY`) |
| `TLS_KEY` | `--tls-key` | *(empty)* | PEM private key path (requires `TLS_CERT`) |
| `TLS_SELF_SIGNED` | `--tls-self-signed` | `false` | Generate & persist self-signed cert in DB directory |
| `TLS_SANS` | `--tls-sans` | *(empty)* | Comma-separated extra hostnames/IPs for self-signed cert |
| `ALLOW_INSECURE_HTTP` | `--insecure-http` | `false` | Allow plain HTTP on non-loopback addresses |
| `TRUST_PROXY_HEADER` | `--trust-proxy-header` | *(empty)* | Client IP header (e.g. `CF-Connecting-IP`) |
| `MAX_BODY_MB` | `--max-body-mb` | `20` | Largest request body in MB |
| `MAX_RECORD_MB` | `--max-record-mb` | `4` | Largest single decoded record in MB |
| `SERVER_NAME` | `--server-name` | `Submarine Sync` | Server name used in email subjects |
| `SMTP_HOST` | `--smtp-host` | *(empty)* | SMTP server hostname (if empty, codes go to `/logs` and stdout) |
| `SMTP_PORT` | `--smtp-port` | `587` | SMTP server port |
| `SMTP_SECURITY` | `--smtp-security` | `starttls` | `starttls`, `tls` (implicit TLS), or `none` |
| `SMTP_USERNAME` | `--smtp-username` | *(empty)* | SMTP username |
| `SMTP_PASSWORD` | `--smtp-password` | *(empty)* | SMTP password |
| `SMTP_FROM` | `--smtp-from` | *(empty)* | Sender address (required when `SMTP_HOST` is set) |
| `ADMIN_ADDR` | `--admin-addr` | *(empty)* | Admin Web UI listen address (disabled when empty) |
| `ADMIN_PASSWORD` | `--admin-password` | *(empty)* | Admin UI HTTP Basic Auth password (any username) |
| `CF_ACCESS_TEAM_DOMAIN` | `--cf-access-team-domain` | *(empty)* | Cloudflare Access team name or `<team>.cloudflareaccess.com` |
| `CF_ACCESS_AUD` | `--cf-access-aud` | *(empty)* | Cloudflare Access application Audience (AUD) tag |
| `ADMIN_INSECURE_NO_AUTH` | `--admin-insecure-no-auth` | `false` | Allow Admin UI without authentication (keep port private) |

---

## Admin Web UI

Set `ADMIN_ADDR` (e.g. `127.0.0.1:8081` or `0.0.0.0:8444` with TLS) to enable the operator web UI:

* **Users (`/`):** Storage usage, last-seen time, devices, status, creating users, and per-user management (issue reset/sign-in codes, sign out all devices, disable/enable, delete individual profiles, or delete user).
* **Shares (`/shares`):** View shared profile usage, members, and delete shares.
* **Sign-up (`/signup`):** View current sign-up mode and add/remove emails on the allowlist.
* **Server (`/server`):** View TLS mode, certificate expiry, SANs, and SHA-256 fingerprint; download hot SQLite backups (`.db`); purge expired email tokens; run `VACUUM`; inspect active non-secret configuration.
* **Logs (`/logs`):** View the in-memory **Local Mail Outbox** (last 50 auth emails with extracted one-time codes when SMTP is off) and the last 200 server log entries, with a 5-second auto-refresh toggle and clear buttons. All `/logs` data is held strictly in RAM and cleared on restart.

The Admin UI will not start without authentication configured:

* **Cloudflare Access (recommended for internet-exposed admin):** Set `CF_ACCESS_TEAM_DOMAIN` and `CF_ACCESS_AUD`. The server verifies the Access JWT signature itself.
* **HTTP Basic Auth:** Set `ADMIN_PASSWORD` (rate-limited after 10 wrong attempts per minute).
* **No auth:** Set `ADMIN_INSECURE_NO_AUTH=true` only when the admin port is strictly private.

---

## Admin CLI

Run against the same database, including while the server is running:

```
submarine-server [flags] <command> [args]

Server:
  serve                         run the sync server (default)
  healthcheck                   exit 0 if the local server answers /health
  version                       print the version
  backup <file>                 write a consistent copy of the database (safe while serving)

Users:
  user list                     list users with storage usage
  user create <email>           create a user and print a password-setup code
  user reset-token <email>      print a password reset code (valid 24 h)
  user login-token <email>      print a one-time sign-in code (valid 1 h)
  user signout <email>          revoke every session of a user
  user disable <email>          block a user and sign out all their devices
  user enable <email>           unblock a user
  user delete <email>           delete a user and ALL their data (asks first)

Sign-up allowlist (used when SIGNUP=allowlist):
  allow list | add <email> | remove <email>
```

---

## Backups

Everything lives in a single SQLite database (plus `cert.pem`/`key.pem` if using `--tls-self-signed`). To take a consistent hot snapshot while the server is running:

* Click **Download backup (.db)** in the Admin Web UI (**Server** tab), or
* Run via CLI:

  ```sh
  submarine-server backup /path/to/backup-$(date +%F).db
  ```

Don't copy `submarine.db` directly with `cp` while the server is running; its WAL file may hold recent writes.

---

## Security behavior

* Bearer tokens are 256-bit random values; only their SHA-256 hashes are stored. Passwords use Argon2id.
* **401 means "your token is bad"**, and the client signs out when it gets one. Permission errors are always 403.
* Failed password logins back off exponentially per *(email, IP)* after 5 attempts without hard account lockout.
* Sign-up, reset, and magic-link requests respond identically whether or not an account exists, and `/keys/lookup` returns the same 404 for unknown users and users without keys.
* Admin UI forms use `http.CrossOriginProtection` and strict CSP (`default-src 'self'; style-src 'self'`, zero JavaScript).

---

## Building & Development

Run the full test suite:

```sh
go test -count=1 ./...
```

Build a static binary for Linux or Windows:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w -X main.version=v1.4.0" -o submarine-server ./cmd/submarine-server
```

Or run tests in Docker without Go installed locally:

```sh
docker run --rm -v "$PWD:/src" -v submarine-gomod:/go/pkg/mod -w /src golang:1-alpine go test ./...
```

Layout:

* `cmd/submarine-server` — CLI entry point, flag parsing, and server lifecycle
* `internal/api` — Sync API handlers
* `internal/admin` — Admin Web UI handlers, embedded templates, and CSS
* `internal/config` — Config file, environment, and CLI flag resolution
* `internal/tlsutil` — Custom and self-signed TLS setup and SAN/fingerprint generation
* `internal/mail` — SMTP delivery and in-memory `Outbox` fallback
* `internal/logbuf` — In-memory `slog.Handler` tee ring buffer for `/logs`
* `internal/store` — SQLite schema migrations and queries
* `internal/secret` — Token generation and Argon2id password hashing
