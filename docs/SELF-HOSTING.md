# Running NoteHop on your own server

NoteHop is one static Go binary plus one SQLite file. On a VPS it runs as a systemd service on `127.0.0.1:8090`, behind Caddy or nginx, which serve HTTPS for your domain.

```
Internet ──HTTPS──► Caddy/nginx (:443) ──HTTP──► notehop (127.0.0.1:8090) ──► /var/lib/notehop/notehop.db
```

| File | Where it goes on the VPS |
| --- | --- |
| `deploy/install.sh` | Install or update in one command |
| `deploy/notehop.service` | `/etc/systemd/system/notehop.service` (with systemd hardening) |
| `deploy/notehop.env.example` | `/etc/notehop/notehop.env` (every setting) |
| `deploy/notehop-backup.{service,timer}` + `deploy/backup.sh` | Daily backup to `/var/lib/notehop/backups`, kept for 14 days |
| `deploy/Caddyfile.example` / `deploy/nginx.conf.example` | Reverse proxy + HTTPS |

## The one-command installer (any computer)

For a computer you control, a home server or a test machine, the installer in the repository root is the quickest way. It checks for Go or Docker, asks a few questions (every one has a default) and writes a private `.env`. It then builds the program, starts it once to check `/healthz`, and tells you how to run it: in the foreground with `./start.sh`, as a systemd unit, or with Docker Compose.

```bash
curl -fsSL https://raw.githubusercontent.com/navi-crwn/NoteHop/main/install.sh | bash
```

Options include `--yes` (accept every default), `--dry-run`, `--dir`, `--url`, `--port`, `--run foreground|systemd|docker|none` and `--hub existing|new` (join a HOP hub you already run, or install one together with NoteHop; `--hub standalone` is no longer offered). `./install.sh --help` lists them all.

You can run `./install.sh` again at any time. It keeps the hub, the name, the address, the port, the data folder, the keys and the way NoteHop runs, unless you give an option that changes one of them. It copies the database into `backups/` first. When there is a database but `--data` names a folder without one, it asks before it starts with an empty database; with `--yes` it stops. The same happens when the database that `.env` names is not there, for example because its disk is not connected.

`./update.sh` copies the database into `backups/` (the server may keep running, and the `sqlite3` tool is not needed), pulls the new code with `git pull --ff-only` and rebuilds. When the copy fails or is damaged, or when it cannot tell where the database is (a Docker volume that `compose.local.yml` does not name as a folder), it stops and changes nothing; `--no-backup` goes on without one. `./uninstall.sh` removes the program and keeps `.env`, the data folder and `backups/`; `--purge` also deletes `.env`, the database and its copies in `backups/`, after you type the site name. It names every file first and deletes nothing else: a folder goes only when it is empty, and what stays is listed.

The rest of this guide covers the other route: a Linux VPS with systemd and a reverse proxy, using `deploy/install.sh`.

## 1. Before you start

- A Linux VPS with systemd (Ubuntu, Debian, Rocky…) and root access over SSH.
- DNS: an `A` record (and `AAAA` with IPv6) for a subdomain, for example `note.example.com`, pointing at the VPS.
- Firewall: open only 22, 80 and 443. **Don't** open 8090: NoteHop only listens on localhost.

```bash
sudo ufw allow OpenSSH && sudo ufw allow 80,443/tcp && sudo ufw enable
```

## 2. Install

**Way A: build on the VPS** (needs Go 1.27+):

```bash
git clone https://github.com/navi-crwn/NoteHop.git && cd NoteHop
sudo DOMAIN=note.example.com ./deploy/install.sh
```

**Way B: build on your own computer**, then send the binary and the `deploy/` folder:

```bash
make linux                       # bin/notehop-linux-amd64 and -arm64
scp -r bin/notehop-linux-amd64 deploy root@VPS:/root/notehop/
ssh root@VPS 'cd /root/notehop && mv notehop-linux-amd64 notehop && DOMAIN=note.example.com ./deploy/install.sh ./notehop'
```

(For way B, run `install.sh` from the folder that holds `deploy/`.)

The script creates a `notehop` system user, installs the binary to `/usr/local/bin/notehop`, creates `/etc/notehop/notehop.env` (only if it doesn't exist yet), installs and starts the service and the backup timer, then checks `/healthz`.

Check `/etc/notehop/notehop.env`, especially `NOTEHOP_BASE_URL=https://note.example.com`, then `sudo systemctl restart notehop`. Every setting is listed in [REFERENCE.md](REFERENCE.md#settings).

## 3. HTTPS

**Caddy** (easiest, certificates are automatic):

```bash
sudo apt install caddy
sudo cp deploy/Caddyfile.example /etc/caddy/Caddyfile   # replace note.example.com
sudo systemctl reload caddy
```

If Caddy already serves other sites, just add a `note.example.com { … }` block to the Caddyfile you have.

**nginx** + certbot:

```bash
sudo cp deploy/nginx.conf.example /etc/nginx/sites-available/notehop   # replace note.example.com
sudo ln -s /etc/nginx/sites-available/notehop /etc/nginx/sites-enabled/
sudo certbot --nginx -d note.example.com
sudo nginx -t && sudo systemctl reload nginx
```

Both examples make rate limits use the visitor's real IP (`NOTEHOP_TRUST_PROXY=1`). In nginx, `X-Forwarded-For` is *set* to `$remote_addr` (not appended), so visitors can't fake it.

### A short domain for shared links (optional)

Notes live at `note.example.com/link-name` (or `/TOKEN`). To make the links people share shorter, for example `nhop.link/link-name`:

1. Point the second domain's DNS at the same VPS and add its block in Caddy or nginx (there's an example in `deploy/Caddyfile.example`). It can proxy to NoteHop like the main domain, or simply redirect: `return 301 https://note.example.com$request_uri;`.
2. Set `NOTEHOP_SHARE_URL=https://nhop.link` in `/etc/notehop/notehop.env` and restart.

Links for readers then look like `https://nhop.link/rapat-senin#k=…`. Opening one redirects to `https://note.example.com/rapat-senin#k=…`, where the note opens; the browser keeps the `#…` part (key and rights). Owner links stay `note.example.com/…`. The short domain serves no pages and holds no sessions: everything on it goes to the same path on the main site.

Older links keep working: `note.example.com/n/TOKEN` redirects to `note.example.com/TOKEN`, whatever rights the link carries. Link names are the same on both domains, so removing or reusing a name affects its short link too.

## 4. Check

```bash
systemctl status notehop
journalctl -u notehop -f
curl -I https://note.example.com/healthz
notehop -version
```

Open the site, make a note, and check that the `#k=…` link opens in another browser.

## 5. Update

```bash
cd NoteHop && git pull
sudo ./deploy/install.sh            # or: sudo ./deploy/install.sh ./notehop (a new binary)
```

Before it changes anything, the script copies the database to `/var/lib/notehop/backups/pre-update-*.db`. When that fails, it stops and the running version stays. Schema migrations run by themselves at start. An older binary refuses to open a database a newer one has migrated; to go back a version, restore the `pre-update` backup. These copies are not deleted by themselves; remove old ones when you no longer need them, and read [Inbox messages that no longer open](#inbox-messages-that-no-longer-open) first if you come from 1.7.0 or older.

## 6. Backup and restore

- Automatic, every day at about 03:17 (server time): `systemctl list-timers notehop-backup`.
- By hand: `sudo systemctl start notehop-backup`, or `sudo -u notehop notehop backup -db /var/lib/notehop/notehop.db /tmp/copy.db` (safe while the service runs, no `sqlite3` needed).
- **Keep copies off the VPS too.** A backup on the same disk doesn't help if the VPS is gone. For example with rclone (daily root cron):
  `rclone copy /var/lib/notehop/backups remote:notehop-backups --max-age 48h`
- Restore:

```bash
sudo systemctl stop notehop
gunzip -c /var/lib/notehop/backups/notehop-YYYYMMDD-HHMMSS.db.gz | sudo -u notehop tee /var/lib/notehop/notehop.db >/dev/null
sudo rm -f /var/lib/notehop/notehop.db-wal /var/lib/notehop/notehop.db-shm
sudo systemctl start notehop
```

Encrypted notes stay encrypted in the backup; their keys exist only in the links people hold. Basic notes are stored as plain text, so a backup shows them to anyone who can read the file. The backup files are readable by the `notehop` user only; keep any off-server copies just as private.

### Inbox messages that no longer open

Up to version 1.7.0, switching the inbox of a note off, or off and on, deleted the key to the messages it already had. The note then says in their place that they can't be opened. A backup made before that still has the key, and `notehop rescue-inbox` copies it back. Update and start NoteHop first, then look at what can be saved:

```bash
sudo -u notehop sh -c 'cd /var/lib/notehop && notehop rescue-inbox -db notehop.db -dry-run $(ls backups/*.db.gz backups/*.db 2>/dev/null)'
```

Run the same line without `-dry-run` to do it. The service can keep running.

- It reads the inbox keys in each backup, and the number, date and owner-key hash of the notes they belong to. The keys are locked with the key in each note's link, so the command cannot read a message.
- It adds the missing keys to notes that still exist and to their fixed copies. It changes nothing else: no texts, links or settings, and the backups stay as they are. A second run finds nothing more to do.
- A backup that cannot be read is named and skipped, and the command then ends with status 1.
- At the end it says how many messages are known to have no key. Give it older backups if you have them. A message whose key is in no backup stays unreadable; the owner of the note can delete it there.

Do this soon after updating and keep every backup until then: daily backups are deleted after 14 days, and they can be the only place that still has a key.

## 7. Reports from readers

Every note has **Report this note**. A report holds a reason and a short message, never the text of the note. If you run a control center, reports are shown there. Without one, read them on the server:

```bash
sudo -u notehop notehop reports -db /var/lib/notehop/notehop.db             # the open ones, newest first
sudo -u notehop notehop takedown -db /var/lib/notehop/notehop.db TOKEN      # delete the note with its fixed copies
sudo -u notehop notehop reports -db /var/lib/notehop/notehop.db -done 12    # mark report 12 as handled
```

There is no message when a new report comes in, so look now and then. `NOTEHOP_CONTACT` puts an address on the contact page for people who want to write to you.

## 8. Optional: single sign-on with your own account server

NoteHop uses its own accounts while `NOTEHOP_SSO_URL` is empty. If you run an account server that can issue NoteHop tickets:

1. Make a secret: `openssl rand -hex 32`.
2. In `/etc/notehop/notehop.env`: `NOTEHOP_SSO_URL=https://accounts.example.com`, `NOTEHOP_SSO_SECRET=<secret>`, `NOTEHOP_SSO_NAME=<name on the button>`. Then `sudo systemctl restart notehop`.
3. On the account server: register NoteHop with the same secret and the callback `https://note.example.com/auth/sso/callback`.

The account server receives `GET <SSO_URL>/sso/<NOTEHOP_SSO_CLIENT>?state=…&return_to=…`, signs the user in, then redirects to `return_to?ticket=…`. The ticket is `base64url(JSON).base64url(HMAC-SHA256(secret, first part))` with `sub`, `email`, `name`, `avatar` (an absolute https address; a path is resolved against `NOTEHOP_SSO_URL`), `state`, `iat`, `exp` (≤ 2 minutes), `jti`, and optionally `aud` (= `NOTEHOP_SSO_CLIENT`).

## Docker (optional)

There's a `Dockerfile` for those who prefer containers:

```bash
docker build -t notehop .
docker run -d -p 127.0.0.1:8090:8080 -v notehop:/data -e NOTEHOP_BASE_URL=https://note.example.com -e NOTEHOP_TRUST_PROXY=1 notehop
```

On a plain VPS, the systemd setup above is simpler.
