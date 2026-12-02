# Operating msgd

`msgd` is a single static binary with a single SQLite database file. This
guide covers running it as a service, TLS, backups, upgrades and retention.

## Install

Build on any machine with Go 1.26+ and copy the binary over:

```sh
make release                       # dist/msgd-<version>-linux-amd64, …
sudo install -m 0755 dist/msgd-*-linux-amd64 /usr/local/bin/msgd
sudo useradd --system --home-dir /var/lib/msgd --shell /usr/sbin/nologin msgd
sudo install -d -o msgd -g msgd -m 0700 /var/lib/msgd
```

## Configuration

Every setting is a flag with an `MSGD_*` environment fallback (flags win).
On startup `msgd` prints the effective configuration, without secrets.

| Flag | Environment | Default |
|---|---|---|
| `-listen` | `MSGD_LISTEN` | `127.0.0.1:8080` |
| `-db` | `MSGD_DB` | `msgd.db` |
| `-tls-cert` / `-tls-key` | `MSGD_TLS_CERT` / `MSGD_TLS_KEY` | (none) |
| `-session-ttl` | `MSGD_SESSION_TTL` | `720h` (30 days) |
| `-log-level` | `MSGD_LOG_LEVEL` | `info` |
| `-log-format` | `MSGD_LOG_FORMAT` | `text` (`json` for log shippers) |
| `-trusted-proxy-header` | `MSGD_TRUSTED_PROXY_HEADER` | (none) |

Set `-trusted-proxy-header` only when `msgd` sits behind a reverse proxy
that sets that header. Otherwise clients could forge their IP and get around
the rate limiter on `/v1/register` and `/v1/login`.

## systemd

`/etc/systemd/system/msgd.service`:

```ini
[Unit]
Description=MSG relay server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=msgd
Group=msgd
Environment=MSGD_DB=/var/lib/msgd/msgd.db
Environment=MSGD_LISTEN=127.0.0.1:8080
Environment=MSGD_LOG_FORMAT=json
Environment=MSGD_TRUSTED_PROXY_HEADER=X-Forwarded-For
ExecStart=/usr/local/bin/msgd serve
# msgd drains in-flight requests within 20s, then checkpoints the database.
KillSignal=SIGTERM
TimeoutStopSec=30
Restart=on-failure
RestartSec=2

# Hardening
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
PrivateDevices=true
ReadWritePaths=/var/lib/msgd
UMask=0077
CapabilityBoundingSet=
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
SystemCallArchitectures=native
LockPersonality=true
MemoryDenyWriteExecute=true

[Install]
WantedBy=multi-user.target
```

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now msgd
journalctl -u msgd -f
curl -s http://127.0.0.1:8080/healthz      # {"status":"ok"}
```

## TLS through a reverse proxy

Clients require HTTPS for any server that is not on loopback. The simplest
setup is to keep `msgd` on `127.0.0.1:8080` and terminate TLS in a reverse
proxy. With Caddy (which obtains certificates automatically):

```caddyfile
msg.example.com {
	reverse_proxy 127.0.0.1:8080 {
		header_up X-Forwarded-For {remote_host}
	}
}
```

With nginx:

```nginx
server {
    listen 443 ssl;
    server_name msg.example.com;
    ssl_certificate     /etc/letsencrypt/live/msg.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/msg.example.com/privkey.pem;
    ssl_protocols TLSv1.2 TLSv1.3;

    client_max_body_size 128k;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_read_timeout 60s;    # inbox long-polls last up to 30s
        proxy_buffering off;
    }
}
```

Users then register with `msg register --server https://msg.example.com alice`.

Alternatively, `msgd` can serve TLS itself with `-tls-cert` and `-tls-key`
(TLS 1.2 minimum). It does not renew certificates, so restart it after a
renewal.

## Backups

The database is the only state. Two safe methods:

- **Online**, with the `sqlite3` CLI (it uses SQLite's backup API, which is
  safe while `msgd` is running):

  ```sh
  sqlite3 /var/lib/msgd/msgd.db ".backup '/var/backups/msgd-$(date +%F).db'"
  ```

- **Offline**: stop the service and copy the file. On shutdown `msgd`
  checkpoints and truncates the WAL, so `msgd.db` alone is complete.

  ```sh
  sudo systemctl stop msgd
  sudo cp /var/lib/msgd/msgd.db /var/backups/msgd-$(date +%F).db
  sudo systemctl start msgd
  ```

Never copy the `.db` file alone while `msgd` is running. Recent writes may
still be in `msgd.db-wal`.

Backups contain usernames, password hashes, public keys, contact lists,
session-token hashes and queued ciphertext. Protect them like the live
database (mode 0600). They contain no private keys or message plaintext.

To restore, stop `msgd`, replace the file (and delete any `-wal` and `-shm`
files next to it), then start `msgd`.

## Upgrades and migrations

Schema changes ship as numbered migrations embedded in the binary.

```sh
sudo systemctl stop msgd
sqlite3 /var/lib/msgd/msgd.db ".backup '/var/backups/msgd-pre-upgrade.db'"
sudo install -m 0755 msgd-new /usr/local/bin/msgd
sudo -u msgd MSGD_DB=/var/lib/msgd/msgd.db msgd migrate   # prints "applied N migration(s)"
sudo systemctl start msgd
```

`msgd serve` also applies pending migrations at startup, so the explicit
`migrate` step is optional, but it lets you see the result before the
service starts. Each migration runs in its own transaction; a failed
migration is rolled back and `msgd` refuses to start.

To downgrade, restore the pre-upgrade backup. An older binary refuses to
open a database whose schema is newer than it knows.

## Retention

A janitor runs at startup and then every 10 minutes. It deletes:

- **sessions** whose expiry has passed (30 days after login by default;
  set with `-session-ttl`);
- **queued messages** 30 days after they were queued, delivered or not.

Messages that are delivered and acknowledged are deleted at once. With
`secure_delete=FAST`, SQLite overwrites deleted content when it can do so
without extra I/O; this is not a guarantee that old data is gone from disk. To reclaim disk space after a
large purge, stop the service and run `sqlite3 msgd.db 'VACUUM'`.

## Monitoring

- `GET /healthz` returns `200 {"status":"ok"}` while the process serves
  requests.
- Each request produces one access-log line: request ID, method, route
  pattern, status, duration and user ID. Bodies, tokens and passwords are
  never logged. Look for `level=ERROR` for internal errors, and for many
  `status=429` responses for brute-force attempts.
