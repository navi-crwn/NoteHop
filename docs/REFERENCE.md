# NoteHop reference

Settings, commands, the encryption model and the HTTP API. For installing on a server, see [SELF-HOSTING.md](SELF-HOSTING.md).

## Settings

Every setting is an environment variable. On a VPS they live in `/etc/notehop/notehop.env`.

| Variable | Default | What it does |
| --- | --- | --- |
| `NOTEHOP_ADDR` | `:8080` | Address to listen on (or `-addr`) |
| `NOTEHOP_DB` | `notehop.db` | SQLite file (or `-db`) |
| `NOTEHOP_BASE_URL` | empty | Public URL, for example `https://note.example.com` |
| `NOTEHOP_SECURE_COOKIES` | `true` when BASE_URL is https | `Secure` cookies + HSTS |
| `NOTEHOP_TRUST_PROXY` | `false` | Use the first `X-Forwarded-For` entry for rate limits and quotas (turn on behind a reverse proxy). **Only safe if the proxy overwrites the header** with the connecting address (`proxy_set_header X-Forwarded-For $remote_addr;`, as in `deploy/nginx.conf.example`); a proxy that appends lets clients pick their own address and sidestep the limits |
| `NOTEHOP_REGISTRATION` | `true` | Open or close sign-ups |
| `NOTEHOP_SITE` | `NoteHop` | Site name |
| `NOTEHOP_SHARE_URL` | empty | A short domain for shared links (for example `https://nhop.link`). Reader links become `https://nhop.link/TOKEN`, which redirects to `NOTEHOP_BASE_URL/TOKEN`; nothing is served on it. Owner links stay on `NOTEHOP_BASE_URL` |
| `NOTEHOP_FILE_MB` | `20` | Largest attachment (MB), capped at 20. `0` turns attachments off. All attachments uploaded for one note share a 20 MB ciphertext budget, including encryption overhead; one file may use all of it. A signed-in account holds at most `NOTEHOP_FILES_ACCOUNT_MB` (100 MB by default) over all its notes. Put `client_max_body_size 21m;` (or more) on the reverse proxy in front of NoteHop, or uploads over its default 1 MB fail there |
| `NOTEHOP_GUEST_NOTES_IP` | `200` | Notes one IP address may create per 24 hours without signing in (signed-in people are not counted). `0` = no limit |
| `NOTEHOP_FILE_TTL_HOURS` | `24` | How long an attachment is kept, in whole hours, 1 to 720. Anything else is ignored (logged) and the default used. Applies to files uploaded after the change |
| `NOTEHOP_FILES_ACCOUNT_MB` | `100` | Live (not yet expired) attachments one signed-in account may hold at once (MB), counted by size and uploader id only. `0` = no limit; a negative or non-numeric value is ignored (logged) and the default used. The per-IP limit below still applies |
| `NOTEHOP_FILES_IP_MB` | `100` | Attachments one IP address may upload per 24 hours (MB). `0` = no limit |
| `NOTEHOP_FILES_TOTAL_MB` | `10240` | Shared budget across all users, capped at 10 GB. Nonpositive values use the cap. Expired blobs count until deleted by the janitor. Visitors without an account share half of it, so they can never keep people with an account from attaching files |
| `NOTEHOP_MIN_FREE_MB` | `1024` | Minimum free space reserved on the SQLite filesystem; nonpositive values use the default |
| `NOTEHOP_MIN_FREE_PERCENT` | `5` | Reserved disk percentage; the greater of this and the MB reserve applies |
| `NOTEHOP_AI` | `on` | Writing help: `on` (on-device AI + own API key; the editor page's `connect-src` opens for the providers in `middleware.go`), `device` (browser's built-in AI only), `off` (no AI button) |
| `NOTEHOP_AI_ORIGINS` | empty | Extra origins for the "Other" (OpenAI-compatible) provider, for example `https://ai.company.example`. Origins only, comma-separated |
| `NOTEHOP_GITHUB` | `navi-crwn/NoteHop` | GitHub repository (`owner/name`) whose numbers show on the home page through `GET /api/repo`. Fetched at most once an hour. The last answer is kept in the database, so a restart or an outage at GitHub still shows numbers. `-` hides that section |
| `NOTEHOP_SSH_ADDR` | empty | Turn on SSH for basic notes, for example `:2222` |
| `NOTEHOP_SSH_KEY` | `ssh_host_ed25519_key` next to the DB | SSH host key (made on first start) |
| `NOTEHOP_PRIVATE_HOOKS` | `false` | Allow Watch webhooks to private/loopback addresses and `http://` (own network only) |
| `TELEGRAM_BOT_TOKEN` | empty | Bot token from @BotFather; needs `NOTEHOP_BASE_URL` (the webhook is registered at start) |
| `NOTEHOP_ADMINS` | empty | Usernames given the **admin** role at start (comma-separated). A name counts only for the account that had it when the server first saw it in the list: create the account first, then list it. A name nobody had at that moment grants nothing, ever (the log says so). Admins may use short (< 7) and reserved link names. The list grants nothing by itself: the role lives in the `users.role` column, and is also set from the account server's roles (`owner`, `admin`, `admin:<client>`) at sign-on and through `/hop/profile`, so registering a listed name later makes nobody an admin. Reserved words such as `admin`, `help` or `support` can't be usernames, so list a name like `boss_ana` (example: `NOTEHOP_ADMINS=boss_ana`) |
| `NOTEHOP_HOP_CLIENTS` | `imperium,helink` | Apps that may call the signed `/hop/*` API with `NOTEHOP_SSO_SECRET`: the control center and the account server. See [Control center](#control-center-hop-app-protocol) |
| `NOTEHOP_NOTES_CLIENTS` | `biohop` | HOP apps that may list a member's basic notes with `GET /api/v1/me/notes`, for a picker of their own. Empty turns the route off |
| `HOP_PICKER_SECRET` | empty | A secret used only for those picker calls (at least 32 characters), the same value in the app that calls |
| `HOP_SSO_SECRET_<APP>` | empty | For picker calls from an app that has its own secret in the family, for example `HOP_SSO_SECRET_BIOHOP`. Without it `NOTEHOP_SSO_SECRET` checks the call |
| `NOTEHOP_RESERVED` | empty | Extra reserved names (comma-separated), besides `internal/app/names/reserved.txt` |
| `NOTEHOP_CONTACT` | empty | Email or URL for contact and abuse reports, shown on `/contact` |
| `NOTEHOP_SSO_URL` | empty | Account server for single sign-on ("Continue with …"). Empty = NoteHop's own accounts only |
| `NOTEHOP_SSO_SECRET` | empty | Secret shared with the account server (at least 32 characters). SSO also needs `NOTEHOP_BASE_URL` |
| `NOTEHOP_SSO_NAME` | `HOP ID` | Account server's name on the sign-in button |
| `NOTEHOP_SSO_PROVIDERS` | empty | Extra buttons straight to a provider on the account server, for example `google=Google`: visitors go to `<SSO_URL>/sso/<client>/google` |
| `NOTEHOP_SSO_CLIENT` | `notehop` | This app's name on the account server: visitors go to `<SSO_URL>/sso/<client>`, the ticket comes back to `/auth/sso/callback` |
| `NOTEHOP_LINKS` | empty | Related sites in the footer, `Name=URL`, comma-separated |
| `NOTEHOP_BACKUP_DIR` | `/var/lib/notehop/backups` | Read by `deploy/backup.sh`, not by the server: where the daily backup goes |
| `NOTEHOP_BACKUP_KEEP_DAYS` | `14` | Read by `deploy/backup.sh`: backups older than this many days are deleted |

The `notehop` command-line client reads three more: `NOTEHOP_SERVER` (the address for `new`, and for `get` with a bare id; default `http://127.0.0.1:8080`), `NOTEHOP_PASSWORD` (the extra password for `new`, `get` and `decrypt`) and `NOTEHOP_KEY` (the note key or the whole link, for `get` and `decrypt`).

Uploads return HTTP 507 with `Retry-After: 60` when the shared budget would be exceeded or the server disk cannot safely accept the upload. The editor shows a warning, disables file selection and checks again every 30 seconds. No restart is needed after capacity recovers. Existing downloads and text editing remain available. Binary units are used (MB = MiB, GB = GiB).

Uploads before note creation require a random 43-character `X-Upload-Draft` capability. Send it as `upload_draft` when creating the note; it is claimed transactionally and cannot be reused. Uploads to an existing note use `POST /api/n/{token}/files` with the usual `X-Write` and optional `X-Admin` proofs. Per-note accounting includes all unexpired uploads, even when their reference is removed from the encrypted text. The server cannot inspect encrypted note text or prevent readers from copying existing attachment references.

Operational recovery: check filesystem capacity and the janitor, remove expired or unwanted attachments through the existing admin controls, or expand storage. SQLite may reuse freed pages without shrinking its file; disk reserve remains enforced independently of the attachment byte budget. Do not delete live database/WAL files to recover space.

The database schema migrates itself at start (version in `PRAGMA user_version`, steps in `migrations` in `internal/db/db.go`). An older binary refuses to open a database migrated by a newer one.

### Languages

The UI comes in 9 languages: English (default and fallback), 简体中文 (zh-CN), Deutsch, Bahasa Indonesia, 日本語, Português (pt-BR), Español, Français and Русский. The old codes `zh` and `pt` still work and map to `zh-CN` and `pt-BR`. Anonymous visitors get English regardless of `Accept-Language`; the globe menu stores a choice in the family cookie `hop_lang` (shared on `.hel.ink`, host-only elsewhere; an old `nh_lang` cookie is still read once and carried over), and `?lang=xx` sets that cookie. The theme button writes `hop_theme` the same way. Both explicit choices always win over the default. Texts live in `web/i18n/*.json`, and `go test ./internal/i18n` checks that every file has the same keys, placeholders and tags. API errors come as `{error, code, vars}` and are translated in the browser.

When you add or change interface text, change it in all nine files in `web/i18n/`, then run `go test ./internal/i18n`. Two other places carry translated text and are separate from the interface catalogs:

- The README exists once per language (`README.md`, `README.zh-CN.md`, `README.de.md`, `README.id.md`, `README.ja.md`, `README.pt-BR.md`, `README.es.md`, `README.fr.md`, `README.ru.md`). Keep them in step with the English one.
- The documentation site in `docs/` (GitHub Pages) is generated. Edit `docs/locales.ini` (one section per language) or `docs/.template.html`, then run `node docs/.render.mjs` from the repository root to rewrite `docs/index.html` and `docs/<lang>/index.html`.

### Changelog

`CHANGELOG.md` is written by hand, newest first, with an `[Unreleased]` section on top and one entry per pull request. A release moves what is under `[Unreleased]` into a new `## [X.Y.Z] - date` section and gets the tag `vX.Y.Z`; the build takes its version from `git describe --tags`, so a build of the tagged commit shows `vX.Y.Z` on the Status page, in `notehop -version` and in `/hop/health`. A later commit shows `vX.Y.Z-N-g<hash>`, and a shallow clone (`install.sh` clones with `--depth 1`) that does not contain the tag shows the bare commit hash. `web/changelog.json` holds the released sections of that file for the `/changelog` page, so do not edit it by hand. After a change to a released section, rebuild it and check it:

```bash
python3 scripts/build-changelog.py --repo NoteHop --output web/changelog.json
python3 scripts/build-changelog.py --repo NoteHop --output web/changelog.json --check
```

Then commit `web/changelog.json`. The program embeds the file, so the page shows the change after the next build and deploy.

## Commands

```bash
notehop -addr 127.0.0.1:8090 -db notehop.db                         # run the server
notehop backup -db notehop.db copy.db                               # safe copy while it runs
notehop new -server https://note.example.com < note.md              # encrypted in the terminal, prints the link
notehop new -server https://… -password secret -expires 24h -burn 1 file.md
notehop get 'https://note.example.com/TOKEN#k=…'                    # download and decrypt in the terminal
notehop get < link.txt                                              # the link (or "TOKEN KEY" with -server) can come from stdin; -key-file / NOTEHOP_KEY give the key
notehop decrypt -key-file key.txt payload.txt                        # offline: decrypt a stored payload, never connects (key from a file or NOTEHOP_KEY; -key also works but shows in ps and history)
ssh -p 2222 note.example.com < note.md                              # a basic note, readable by the server (when NOTEHOP_SSH_ADDR is set)
notehop new -server https://… -public -slug monday-meeting note.md  # a basic note with a link name
notehop get -accept-warning 'https://…'                              # a note with a content warning opens only with this
notehop reports -db notehop.db                                      # what readers sent with "Report this note"; -all adds the handled ones
notehop reports -db notehop.db -done 12                             # mark report 12 as handled
notehop takedown -db notehop.db https://note.example.com/xxxx       # moderation: delete with its fixed copies + hold the link names for 365 days
notehop takedown -db notehop.db -file FILE_ID                       # moderation: delete one attachment
notehop rescue-inbox -db notehop.db -dry-run backup.db.gz …         # bring back inbox keys that version 1.7.0 and older deleted; -dry-run only counts (see SELF-HOSTING.md)
notehop help                                                        # the list of commands; each has -h
```

Link names (at least 7 characters) and usernames (at least 3), with reserved names, a word filter in 9 languages, and a 90-day hold after a note is deleted, are handled in `internal/app/names.go`.

## How the encryption works

```
K      = 32 random bytes                       → in the link: /<token>#k=<K>
secret = K, or PBKDF2(password, K‖salt, 310000) with a password
(basic note with a password, no K: write = HMAC(PBKDF2(password, salt‖"notehop/basic-pw", 310000), "notehop/write"))
enc    = HMAC-SHA256(secret, "notehop/enc")    → AES-256-GCM key for the note and its replies
write  = HMAC-SHA256(secret, "notehop/write")  → sent as X-Write; the server keeps its SHA-256
admin  = 32 random bytes                       → owner link: #k=<K>&a=<admin>; the server keeps its SHA-256
```

- Every change needs `X-Write` (proof of the key) **and** a link mode that allows it, so an easy-to-guess link name still can't be written to without the key.
- Notes with a password: `POST /open` also needs `X-Write`, so a wrong password is refused **without** using up a view. Wrong proofs are counted per address (10 a minute) and per note (200 an hour); past that every attempt gets 429 for a while, the owner's session and the admin key excepted. Right proofs are never counted, so an open editor keeps working.
- Accounts: `PBKDF2(password, "notehop/account/"+username, 600000)` → 64 bytes: the first 32 are the vault key (stays in the browser), the last 32 the login secret (argon2id-hashed on the server).
- Single sign-on accounts: NoteHop never sees their password, so the vault key comes from a separate phrase: `vault = PBKDF2(phrase, "notehop/vault/"+sso_id, 600000)`. The server only gets `HMAC(vault, "notehop/vault-check")` (argon2id-hashed) to tell a right phrase from a typo.
- Password change and recovery: the vault key itself never changes. After a change, the first 32 bytes of the password's PBKDF2 become a wrapping key, and `users.vault_wrap = AES-GCM(that key, vault key)`. Recovery codes are 16 characters (80 bits); `HKDF-SHA256(code, salt "notehop/recovery/"+S)` → 32 bytes that seal the vault key (`recovery_codes.wrap`) + 32 bytes of proof, of which the server keeps only the SHA-256. S never changes: `sub/<HOP ID>` for a HOP ID account, the username for a password account. `recovery_codes.salt` keeps it with the codes, so linking a HOP ID or a new username leaves them working. Codes of a HOP ID account made before that used the username of the day; `recovery_codes.names` lists the names it may have been when that is not certain, the recover page tries them all, and the security page asks for new codes.
- PIN blocks: `salt.b64 + "." + AES-GCM(PBKDF2(PIN, salt, 250000))`.

Limits a minute, per address (a whole /64 for IPv6) and, when signed in, per account too: new notes 30 for visitors and 120 for an account; attachments 20; opening a note 120 for visitors and 600 for an account; the inbox 60; bulk changes 60; sign-in, sign-up and vault 15, plus 20 for each username; password change, recovery and linking 20, plus 5 for each account; reports 10; joining a live session 120; everything else that writes 120. A refused request gets 429 with `Retry-After`.

What the server can see in an encrypted note: the ciphertext's size, times, view counts, link modes, the settings for expiry, open and lock times and allowed networks, which checkboxes are ticked (index + true/false), the votes of each poll (option index and a random browser ID), the number of replies, and any content warning label and reason, which are stored readable so the gate can show them before decryption.

A basic note is not encrypted. Its content is the JSON `{"t": title, "b": body}` in plain text, so the server can read it, and so can anyone who reads the database or a backup. Because the server has the text, `/raw`, the mock API, SSH, the public `/@name` page and a link name are possible for basic notes only; a decoy and self-destructing blocks need encryption and are refused for them. A basic note can have a password, but only as a lock: it is the proof described above, the text stays readable on the server, and the note is then refused by `/raw`, the mock API, SSH, the profile page, the version history and suggestion list without the password, kept out of the offline cache, and shown to moderators without title or preview. A note with a password cannot be converted. An attachment's key is stored inside the note text, so in a basic note the server can read attachments as well, and live editing in a basic note is relayed without encryption. The owner can change a note between the two types with `POST /api/n/{token}/convert`.

For an encrypted note, "the server cannot read it" assumes the browser runs the JavaScript the server sent. A server operator who changed that JavaScript could capture keys, which is why the `notehop` CLI, which encrypts on your own machine, and self-hosting exist.

## API

Everything is JSON. Headers: `X-Admin` (owner token), `X-Write` (proof of the key).

| Method & path | Who | What it does |
| --- | --- | --- |
| `POST /api/notes` | anyone | Create a note `{encrypted, password, salt, content, mode, slug, expires_in, max_views, admin, write, owner_blob, content_warning, warning_reason}`. `slug` is accepted only when `encrypted` is false; burn blocks and a decoy only when it is true; `password` needs a `salt`, and its `write` is derived from the password (see above) |
| `GET /api/n/{token}` | anyone | Metadata without content (owner: + links, snapshots) |
| `POST /api/n/{token}/open` | anyone (+X-Write with a password; 429 after too many wrong ones) | Content + replies + checks; counts a view. `{"poll":true}` doesn't count (refused for delete-after-reading notes) |
| `PUT /api/n/{token}` | edit mode / owner + X-Write | Save `{content, version, checks}`; 409 when the version is stale, or when somebody ticked something `checks` (the ticks this text has taken in, `{index: true/false}`) does not have. Without `checks` all stored ticks are cleared |
| `POST /api/n/{token}/entries` | edit/append/owner + X-Write | Add a reply |
| `DELETE /api/n/{token}/entries/{id}` | owner | Delete a reply |
| `POST /api/n/{token}/checks` | edit/check/owner + X-Write | `{index, checked}` |
| `POST /api/n/{token}/freeze` | owner | Make a frozen copy. It has the note's expiry, view limit (one count for the note and its copies), `open_at` and `ip_allow`, and follows them when they change |
| `POST /api/n/{token}/config` | owner | Optional features, partial body (unix time, 0/empty = off): `lock_at`, `open_at` (425 before), `sign_off`, `ip_allow` (IP/CIDR), `reset` (`daily`/`weekly`/`monthly`), `dms_days`, `watermark`, `check_in` |
| `GET /api/n/{token}/versions` · `…/versions/{v}` | owner / edit mode + X-Write | Version history (old ciphertext, at most 100, at least 5 minutes apart). For everyone but the owner closed before `open_at` and outside `ip_allow`, like the note |
| `POST /api/n/{token}/suggestions` · `GET` · `DELETE …/{id}` | suggest mode + X-Write / owner | Encrypted suggested edits; the owner reviews them |
| `POST /api/n/{token}/signatures` | X-Write, notes with `sign_off` | Sign `{name}`; the first signature on a version makes a frozen copy, with the limits of the note |
| `POST /api/n/{token}/votes` | X-Write | `{poll, option, voter}` for `:::poll` blocks; `voter` is a random browser ID, one vote per voter (can be changed), at most 20 new voters per network |
| `POST /api/n/{token}/burns` · `…/burns/{id}/reveal` | owner / X-Write | `:::burn` blocks: the block's key is stored apart, opened once, then deleted |
| `PUT` · `DELETE /api/n/{token}/decoy` | owner | Decoy password: a second ciphertext (encrypted notes only); its openings are counted for the owner. It opens as view only and has a live room of its own. Before the password is given, `GET /api/n/{token}` answers `mode: "read"` for every link of an encrypted note with a password |
| `POST /api/n/{token}/claim` | account owner + X-Admin | Move a guest note and its frozen copies into the account, or seal the key of a note already in this account whose `owner_blob` is empty (made while the vault was closed); 409 for a note in another account |
| `POST /api/n/{token}/links` · `DELETE …/links/{t}` | owner | Add / turn off a link |
| `PUT /api/n/{token}/links/{link}` | owner, basic notes | Rename a link `{slug}`; the old name is held for the owner for 90 days |
| `POST /api/n/{token}/convert` | owner + X-Admin | Change a note between basic and encrypted `{to: "basic"\|"encrypted", content, version, checks}`; the browser prepares `content`. 409 when the version is stale, when there is a tick that `checks` does not have, or (to encrypted) while the note has frozen copies that open without a key. Refused when the note has a password, entries, suggestions, a decoy, burn blocks, an inbox or sign-offs, or is a frozen copy |
| `DELETE /api/n/{token}` | owner or account owner | Delete the note |
| `GET` · `PUT /api/margins/{ref}` | account | Private margin notes (vault-encrypted) next to anyone's note |
| `GET /api/n/{token}/live` (WebSocket) | key holders | Live collaboration. First message `{t:"auth", write, admin, ed}` (`ed`: the editor is open in this tab; only such a tab is offered to the others as the one that saves), then `{t, to, d}` with `d` encrypted. Types: `y` (Yjs update, writers only), `saved` (version and mark of what was just stored, writers only), `need`/`sync`/`nosync` (initial state; inside `sync`, `v` is the saved version that text contains, so a tab that was away merges what was typed there with it), `aw` (presence/cursors), `chat`, `follow`. Not for frozen or delete-after-reading notes |
| `GET /api/nearby` (WebSocket) | anyone, per public IP + 6-digit `?code=` | WebRTC signaling for `/nearby` (`hi`, `sig`); pads and files go browser to browser |
| `POST /api/files` | anyone (20/min/IP) | Upload an attachment: the body is raw ciphertext (`application/octet-stream`). Answers `{id, expires}`; the key is only in the note's text (`nh-file:ID#KEY`) |
| `GET /api/files/status` | anyone | Whether uploads are possible now, and the limits: largest file, room left on the note (`?note=`, with its `X-Write` or `X-Admin`), and for an account what it uses and may use |
| `GET /api/files/{id}` | anyone who knows the ID | The attachment's ciphertext (404 after `NOTEHOP_FILE_TTL_HOURS`, 24 by default) |
| `POST /api/n/{token}/inbox` · `DELETE` | owner | Turn on an inbox `{pub, priv, fresh}` (P-256 public key + the private key sealed by the browser) / turn it off. The note keeps its key pair while the inbox is off and uses it again; `fresh: true` starts a new pair and keeps the old one for the messages it has. `open` returns the pair in use as `inbox_key` and older ones as `inbox_old` |
| `POST /api/n/{token}/inbox/keys` | owner | `{pub, priv}`: give back a pair the inbox had before, for old messages only |
| `POST /in/{token}` | anyone who knows the address (60/min/IP) | Raw text or JSON `{text, from}` → an encrypted reply. 403 after `lock_at` |
| `POST /api/telegram/{secret}` | Telegram | Bot webhook (checked with `X-Telegram-Bot-Api-Secret-Token`) |
| `GET /mock/{token}/{path…}` | anyone | JSON from a basic note without a view limit, CORS `*` |
| `GET /raw/{token}` | anyone | Plain text (basic notes only) |
| `POST /gate/{token}` | anyone | "Show" on a content warning (form field `remember=1`: for 24 hours, else until the browser closes). Sets a cookie for that note; without it `/open`, `/raw` and `/mock` do not hand out a note with a warning |
| `GET /@{username}` | anyone | Public profile (the basic notes its owner picked). A name the account had before leads to the present one; it stays reserved for that account for 90 days. 404 for a suspended account and when its owner does not want to be named |
| `GET /api/repo` | anyone | GitHub numbers for the home page (cached for an hour): `{repo, url, stars, forks, issues, license, pushed, langs, weeks}`. 404 when `NOTEHOP_GITHUB=-`, 503 with `Retry-After` while GitHub has never answered |
| `POST /api/register` · `/api/login` · `/api/logout`, `GET /api/me` | | Accounts |
| `GET /api/me/notes?before` | account | Dashboard rows, newest first, 500 at a time (`next` in the answer goes into `before` for the following ones): `token` (the note's first read-only link, else its first link), `mode`, `blob` (the owner's vault-sealed title and keys, opaque to the server), `encrypted`, `title` (basic notes only: the plain-text title the server can read anyway, so a note with an empty blob still has a name; always `""` for an encrypted note), counters and times |
| `POST /api/me/notes/bulk` | account | Up to 500 notes at once: `{action: "label", tokens, folder?, add_tags?, remove_tags?}` or `{action: "delete", tokens}`. Folder and tag names are stored readable. Tokens of other people's notes are counted in `skipped` |
| `POST /api/me/notes/{token}/takeover` | account | `{admin, write, salt?}`: new editing keys for a basic note of this account whose owner key is lost. Refused for encrypted notes and frozen copies; a HOP ID account must have signed in recently |
| `POST /api/me/link-hopid` · `…/cancel` | password account | `{auth, check, vault_wrap}`: last step of "Link my HOP ID" on the Security page, after coming back from the account server; `cancel` drops it |
| `GET` · `POST /api/me/vault/reset` | SSO account, right after a fresh sign-in | `GET`: what a reset would delete. `POST {confirm: "RESET"}`: a new start with a new vault key; everything the old key protected is deleted |
| `POST /api/me/reminders/dismiss` | account | `{key}`: hide a reminder card for 7 days |
| `GET /api/v1/me/notes?q&limit&cursor` | an app in `NOTEHOP_NOTES_CLIENTS` (signed, `X-HOP-Actor` = the member's HOP ID) | The member's basic notes that have a read-only link: `{items: [{id, title, url, updated}], next}`. Never an encrypted note |
| `GET /auth/sso` · `GET /auth/sso/callback` | | Single sign-on (HMAC ticket, `aud`, `state` + `nh_sso` cookie, one-time `jti`) |
| `GET /auth/sso/logout` | | The hub's sign-out for all apps, as a page visit. An image, a frame or a script on another site gets nothing; a plain link from another site only makes this session ask the hub again |
| `POST /api/vault` | SSO account | `{check}`: store the vault phrase check the first time (201), or verify it (200 / 401). The answer includes `vault_wrap` |
| `POST /api/me/recovery` | account | `{current, salt, codes:[{proof, wrap}]×8}`: replace all recovery codes (needs the current secret) |
| `POST /api/me/secret` | account | `{current, next, vault_wrap}`: change the password (or the SSO vault key); other devices are signed out |
| `POST /api/recover` | public | `{username, proofs}` (SSO accounts: no username, must be signed in; up to 10 proofs of one code, one for each name it may belong to): check a code → `{wrap, match, ticket}` |
| `POST /api/recover/finish` | public | `{ticket, next, vault_wrap}`: new password, the code is used up, every session ends and a new one starts |
| `GET /` · `/new` · `/diff` · `/nearby` · `/faq` | anyone | Home page, full create page, text compare, nearby devices, FAQ |
| `GET /sw.js` · `/manifest.webmanifest` · `/offline` | | Installable app (PWA) |
| `POST /api/n/{token}/report` | anyone (5 per hour per IP) | **Report this note** `{reason: illegal\|abuse\|spam\|copyright\|other, note (≤ 500)}`: queued for the operator, never includes the note's content |
| `GET /healthz` | anyone | Health check |
| `/hop/*` | control center / account server (signed) | See below |

## Control center (HOP App Protocol)

With single sign-on configured, NoteHop also speaks the HOP App Protocol v1 under `/hop/*`, so a control center can read and act on it and the account server can push account events. Every call is signed with `NOTEHOP_SSO_SECRET` by one of the apps in `NOTEHOP_HOP_CLIENTS` (`X-HOP-App`, `X-HOP-Timestamp`, `X-HOP-Nonce`, `X-HOP-Actor`, `X-HOP-Signature` = base64url HMAC-SHA256 of `hop1|app|ts|nonce|METHOD|path-with-query|sha256hex(body)`; 120 s max age, nonces work once). There are no cookies and no CSRF check here. Replies are `{ok:true, data, page?}` or `{ok:false, error, message}` (401 `bad_signature` / `stale_request` / `replay`, 404 `not_configured` while SSO is off). Times are ISO-8601 UTC; users are identified by their account-server id (`sub`) and `local_id` (password accounts: `local:<id>`). Everything that changes data lands in the `hop_audit` table.

**Encrypted notes stay unreadable here:** an encrypted note is listed with its metadata and `encrypted: true`, never its content; `title` and `preview` are filled only for basic notes.

**Links that allow more than reading are never named here:** all links of a note share one key, so somebody who has the read-only link and learns the name of the editing link could change the note. These answers say only that such a link exists, and its mode. In the text of a report the name of such a link is replaced too.

| Endpoint | What it does |
| --- | --- |
| `GET /hop/health` · `/hop/manifest` · `/hop/stats` · `/hop/metrics` | Health, self-description (content types, actions, extensions, settings), KPIs with a 14-day series, Prometheus text |
| `GET /hop/users?q&cursor&limit` · `GET /hop/users/{sub}` | Accounts (username or email contains `q`): role, status, vault set, notes, sessions |
| `POST /hop/users/{sub}/actions` | `{action, reason, params}`: `revoke_sessions`, `delete_notes`, `purge`, `set_role` (`params.role` admin/user), `reset_vault` |
| `POST /hop/profile` | Profile push from the account server: email, name, avatar, `username` (the hub's name, dots and dashes included, when free; else `username_kept: true`), `roles` (promotes **and** demotes), `show_owner` (off: `/@name` answers 404). A `status` in a profile is ignored |
| `POST /hop/events` | `{id, type, at, data}`, idempotent by `id` (stored once the change is made; a database error answers 5xx). Per account, a `profile.updated` or `account.status` with an older `at` than the last one applied, or than the last sign-in, changes nothing. An unknown type answers 200: `profile.updated`, `account.status` (`suspended` signs out and blocks sign-in), `account.deleted` (deletes the account with its notes, their attachments and its sessions, like the action `purge`). What stays: reports about its notes, the audit log, a file it added to somebody else's note, and its username and link names, reserved for 90 days, `session.revoked` |
| `GET /hop/content?type=note\|file&q&owner&status&cursor&limit` · `GET /hop/content/note/{id}` · `GET /hop/content/file/{id}` | Notes by the start of a read-only link's name, the whole name of any link, or public title; `status` = encrypted, public, expiring, frozen, burn. `url` is the read-only link, empty when the note has none. `links` has the mode of every link, and the name (`token`) of read-only ones. `owner.status` is `active` or `suspended`; a basic note of a suspended owner answers 404 to everyone. Attachments: id, size, created, expires |
| `POST /hop/content/note/{id}/actions` · `…/file/{id}/actions` | Notes: `delete`, `takedown` (with its frozen copies, names held 365 days, like the CLI; answers `copies`, and `original_id` when the note was a copy of one that has another text now and is still online, with its read-only link in `original` if it has one), `freeze` (read-only for everyone), `set_expiry` (`params.expires` ISO or null), `disable_inbox` (the owner cannot switch it on again; its messages stay readable), `allow_inbox`, `disable_watch`, `mark_nsfw`, `unmark_nsfw`, `mark_sensitive` (copies too). Files: `delete` |
| `GET /hop/reports?status&cursor` · `POST /hop/reports/{id}/actions` | Reader reports; `token` and `url` are the note's read-only link, empty when it has none or its page is not found; `dismiss`, `resolve`, `takedown` |
| `GET /hop/settings` · `PUT /hop/settings` | Environment values, read-only, plus `registration`, the one setting the control center may change (stored in the `settings` table, overriding `NOTEHOP_REGISTRATION`) |
| `GET /hop/search?q` · `GET /hop/audit?cursor` | Exact link name, public titles, usernames and emails; the audit log |
| `GET /hop/x/names` · `POST /hop/x/names/holds/{slug}/actions` | Reserved names, blocked-word count, holds and takedown holds; `release` |
| `GET /hop/x/files` · `/hop/x/realtime` · `/hop/x/integrations` | Attachment usage and budget; live rooms and nearby networks; Telegram, SSH and webhook status |

## Third-party code

Vendored in `web/static/vendor/`: marked 15.0.12 (MIT), DOMPurify 3.5.0 (Apache-2.0/MPL-2.0), highlight.js 11.11.1 (BSD-3-Clause), qrcode-generator 1.4.4 (MIT), Mermaid 11.16.1 (MIT, runs in a sandboxed frame), Yjs 13.6.27 + lib0 (MIT). Go modules: modernc.org/sqlite (BSD-3-Clause), golang.org/x/crypto (BSD-3-Clause), github.com/coder/websocket (ISC). The fonts are not in this repository: pages load them from `hel.ink/hop-assets`, and they are under the SIL Open Font License.
