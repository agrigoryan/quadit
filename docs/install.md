# Running Quadit

One binary serves the web app, the API and the background work. By default it keeps one SQLite file and the uploaded files in a data directory. The [README](../README.md#on-a-server) lists the ways to install it: the install script, Homebrew, Docker, a release archive (a `.zip` with `quadit.exe` for Windows), or a build from source.

## Start

```bash
quadit serve --data /var/lib/quadit --url https://quadit.example.com
```

| Flag | Environment | Default | What |
| --- | --- | --- | --- |
| `--listen` | `QUADIT_LISTEN` | `:4780` | Address to listen on |
| `--data` | `QUADIT_DATA` | `./data` | Database, files, backups, the install secret |
| `--db` | `QUADIT_DB` | `quadit.sqlite` in the data directory | A SQLite path, or a `postgres://` URL |
| `--url` | `QUADIT_BASE_URL` | `http://localhost:4780` | The address people use. Links in mail, passkeys and file addresses need it right, and so does a change made in a browser too old to say which page it comes from: a write sent with the sign-in cookie is taken only from the server's own pages |
| | `QUADIT_SECRET` | a file made in the data directory (`secret.key`) | Encrypts stored secrets (two-step sign-in codes, the vault, integration tokens, mail and storage passwords). Backups do not hold it: keep a copy apart from them (see [Backups](#backups)) |
| `--log-json` | `QUADIT_LOG=json` | text | Structured logs |
| `--trusted-proxies` | `QUADIT_TRUSTED_PROXIES` | `127.0.0.1,::1` | The reverse proxies in front of the server, addresses or networks: only their `X-Forwarded-For` is believed ([below](#behind-a-proxy)). `--trusted-proxies=` (empty) trusts none |
| `--allow-private-networks` | `QUADIT_ALLOW_PRIVATE_NETWORKS` | none | Networks off the public internet the server may call for its users, e.g. `192.168.1.0/24,10.0.0.5` ([below](#addresses-users-give)) |
| `--stop-on-stdin-close` | | off | Shut down cleanly when standard input closes: for a program that starts the server and holds its input open while it wants it running (the desktop app's [own server](#a-server-on-this-computer)) |
| `--run-agents` | `QUADIT_RUN_AGENTS=true` | off | On Postgres: this server may run the install's agents, on its machine, with its data folder ([Several servers](#several-servers)). A server on SQLite always does |
| `--agents-pass-env` | `QUADIT_AGENTS_PASS_ENV` | none | More of the server's environment for the agents' programs and setups: names between commas, `NAME*` for every one starting so ([agents](agents.md#what-a-program-a-setup-and-git-get)) |
| `--app-key-stdin` | | off | Read a key from the first line of standard input before listening (base64url of at least 32 random bytes; a missing or shorter one stops the start). A request carrying it in `X-Quadit-App-Key` is the program that started the server: only it may set the install up, and it signs the install's local owner in (the desktop app's [own server](#a-server-on-this-computer)). The key is never logged. `--listen` must then be on this computer only (`127.0.0.1` or another `127.x` address, `::1`, or `localhost`); any other address stops the start |

Put it behind a reverse proxy for HTTPS. The proxy must not buffer responses (the live stream and held requests need that): for nginx, `proxy_buffering off`.

### Behind a proxy

The caller's address counts sign-in attempts and goes on the audit log. Behind a proxy, every connection comes from the proxy, which says whom it forwards for in `X-Forwarded-For`. The server believes that header only from the proxies named in `--trusted-proxies`, and takes the last address in it that is not one of them, so a caller cannot write its own. The default trusts this machine (`127.0.0.1,::1`): Caddy, nginx, `tailscale serve` or a tunnel on the same machine. A proxy elsewhere is named by its address: in Docker Compose, the network the proxy's container shares with Quadit's (`QUADIT_TRUSTED_PROXIES=172.16.0.0/12`, or the network's own range). Name only addresses nobody else can connect from: with Docker publishing Quadit's port to the world, a direct visitor may come from the same bridge address as the proxy.

The first person to open the address creates the first account and workspace, and runs the install. Without a browser: `quadit admin setup --name … --email … --password … --workspace …`.

## Docker

The image `ghcr.io/agrigoryan/quadit` runs `quadit serve` on port 4780 with its data in the volume `/data`, as an ordinary user (uid 10001). It carries `git`, `ffmpeg` and Chromium, the optional programs below.

```bash
docker run -d --name quadit -p 4780:4780 -v quadit-data:/data \
  -e QUADIT_BASE_URL=http://localhost:4780 ghcr.io/agrigoryan/quadit:latest
```

Every setting below can be given as an environment variable (`-e`). The `deploy/` folder has three Compose files to start from:

| File | What |
| --- | --- |
| [`docker-compose.yml`](../deploy/docker-compose.yml) | One container, SQLite, files on disk |
| [`docker-compose.https.yml`](../deploy/docker-compose.https.yml) | The same over HTTPS, with a certificate from Let's Encrypt |
| [`docker-compose.postgres.yml`](../deploy/docker-compose.postgres.yml) | Postgres for the database and S3-compatible storage (RustFS) for files. Quadit waits for the bucket to be made |

`docker-compose.postgres.yml` holds no passwords: it reads them from `deploy/.env`, and refuses to start without them. Keep that file, and a copy of it apart from your backups: `QUADIT_SECRET` encrypts the secrets Quadit stores.

**A new install**, whose volumes do not exist yet: make the file once, with random values. The command makes it readable by you alone, and stops without writing anything if the file is there already:

```bash
(umask 077; set -o noclobber; printf 'QUADIT_SECRET=%s\nPOSTGRES_PASSWORD=%s\nS3_SECRET_KEY=%s\n' "$(openssl rand -hex 32)" "$(openssl rand -hex 16)" "$(openssl rand -hex 16)" > deploy/.env)
```

**An install already running** from an earlier `docker-compose.postgres.yml`: do not make new values. The database keeps the password it was first made with, and stored secrets open only with the `QUADIT_SECRET` that encrypted them. Put in `deploy/.env` the values you run with today, which are the file's old ones if you never changed them, and make it readable by you alone (`chmod 600 deploy/.env`):

```bash
QUADIT_SECRET=change-me-to-a-long-random-string
POSTGRES_PASSWORD=change-me
S3_SECRET_KEY=change-me-too
```

Then change the two passwords, one at a time:

- `POSTGRES_PASSWORD`: change it in the database first, then in the file, then start again: `docker compose -f deploy/docker-compose.postgres.yml exec postgres psql -U quadit -c "ALTER ROLE quadit PASSWORD 'the-new-one'"`, edit `deploy/.env`, and `docker compose -f deploy/docker-compose.postgres.yml up -d`.
- `S3_SECRET_KEY`: edit `deploy/.env` and `up -d`. RustFS takes its key from the file each time it starts, and Quadit and the bucket maker with it.

`QUADIT_SECRET` stays as it is. Changed, everything encrypted with the old one no longer opens: vault secrets, two-step sign-in codes, integration tokens, webhook secrets, the mail and storage passwords. If yours is still the old published value, anyone with a copy of the database can open those. To move to a random one, set it, then set each of them again: the vault's secrets, the integrations' tokens, the webhooks' secrets, the mail and storage passwords; a person whose app's codes no longer work signs in with a recovery code, or a passkey, turns two-step off under Account (with their password or another recovery code), and sets the app up again. Someone with neither a recovery code nor a passkey left gets a new password with two-step off from whoever runs the server (`quadit admin reset-password EMAIL`).

The command-line client is in the image too: `docker exec quadit quadit admin …`, `docker exec quadit quadit backup --out /data/backup.tar.gz`.

## Linux packages

Each release has `.deb` and `.rpm` packages for x86-64 and ARM64. They install `/usr/bin/quadit` and a systemd service, which they do not start:

```bash
sudo apt install ./quadit_0.14.0_amd64.deb            # Debian, Ubuntu
sudo dnf install ./quadit-0.14.0-1.x86_64.rpm         # Fedora, RHEL
sudoedit /etc/quadit/quadit.env                      # QUADIT_BASE_URL and any other setting
sudo systemctl enable --now quadit
```

The service runs `quadit serve` as the system user `quadit`, made by the package, with its data in `/var/lib/quadit`. It reads its settings from `/etc/quadit/quadit.env`, which an upgrade keeps as you edited it. Logs: `journalctl -u quadit`. Removing the package stops and disables the service and leaves the data and the user. Commands that work on the data run as that user: `sudo -u quadit QUADIT_DATA=/var/lib/quadit quadit backup --out /var/lib/quadit/backup.tar.gz`.

## Settings

Everything else is set in the admin area of the web app. Each setting can also come from an environment variable, which then wins and shows as locked in the admin area: the setting `auth.google` is read from `QUADIT_SETTING_AUTH_GOOGLE` as JSON.

| Setting | Value |
| --- | --- |
| `install.name` | The name shown on the sign-in page and in mail |
| `auth.password`, `auth.passkeys` | `true` or `false`: turn a sign-in method on or off |
| `auth.registration` | `true` lets anyone make an account. Off by default: people join by invitation |
| `auth.allowed_domains` | `["example.com"]` limits new accounts to these email domains |
| `auth.require_2fa` | `true` requires every sign-in to take two steps: a passkey, or a password or outside account followed by an app's code or the person's passkey. A session of one step reaches nothing until it has two (no workspace, no install administration, no change to the account's password, email, passkeys or codes): someone with no second step reaches only setting one up; sessions that signed in with one step before are asked for the second. A passkey counts as two steps because every passkey ceremony requires the device to check who holds it (a fingerprint, a face, a PIN): a security key with no PIN cannot be added or used |
| `auth.google`, `auth.github` | `{"enabled": true, "client_id": "…", "client_secret": "…"}`. Redirect address: `<url>/api/v1/auth/oauth/google/callback` |
| `auth.oidc` | The same, plus `"issuer"` and a `"name"` for the button. Any OpenID Connect provider. Add `"trust_email": true` only if the provider checks every address but does not say so: an address it does not call verified is otherwise not enough to sign in to the account that has it |
| `mail` | `{"host", "port", "username", "password", "from", "tls"}`. `tls` is `starttls` (default), `tls` or `none` |
| `files` | Where uploads go: see below |
| `files.max_mb` | Largest upload, default 250 |
| `backup` | `{"enabled": true, "hour": 3, "keep": 14, "copy_to": {"kind": "folder", "folder": "/mnt/backups"}}`: see [Backups](#backups) |
| `limits.api_per_minute` | Requests per token per minute, default 1200 |
| `metrics.token` | If set, `/metrics` needs it as a bearer token. Without it `/metrics` is open, limited per address like the other calls that need no sign-in. Stored encrypted, and never shown again once set |

## File storage

| `kind` | Other fields |
| --- | --- |
| `disk` (default) | none: files live in the data directory |
| `s3` | `bucket`, `region`, `access_key`, `secret_key`; `endpoint` for Cloudflare R2, RustFS, MinIO and other S3-compatible stores |
| `gcs` | `bucket`, and `credentials` (a service account key as JSON) or the machine's own identity |
| `azure` | `bucket` (the container), `account`, `account_key` |

Switching from disk to a cloud store needs no downtime: new files go to the cloud at once, old ones are still served from disk, and a background job copies them over.

A cloud store set in the admin area is tried before it is kept, and refused if it does not take a test write. A cloud store that is set is never replaced by the local disk: while the server is opening it at start, and for as long as it cannot be used (its bucket not made yet, the store not up, a wrong key in `QUADIT_SETTING_FILES`), no file is stored or read, a request for one is answered `503` with `Retry-After`, and `/readyz` fails. The server tries the store again every minute at most, and says so in its log.

## Postgres

```bash
quadit serve --db 'postgres://quadit:secret@db.example.com:5432/quadit'
```

It needs Postgres 13 or later and its `unaccent` extension, which search uses to find words whatever their accents. The upgrade adds the extension itself when the role Quadit connects as may create in the database, as its owner may; otherwise have an administrator run `CREATE EXTENSION unaccent SCHEMA public;` in the database first. The extension comes with Postgres (in the `postgresql-contrib` package on some Linux systems), and the hosted services offer it (on Azure, allow it in the server's `azure.extensions` setting first).

The schema is the same on both databases. To move an install from one to the other, take a backup on the old one and restore it on the new one.

## Backups

```bash
quadit backup --out /backups/quadit.tar.gz      # database and files in one archive, verified
quadit backup verify /backups/quadit.tar.gz
quadit restore /backups/quadit.tar.gz --secret-key /safe/place/secret.key   # into an empty install, on SQLite or Postgres
quadit restore FILE --workspace games --task SVA-12     # bring back one task
quadit restore FILE --workspace games --doc PAGE_ID     # or one page
```

An archive is the install at one moment, taken while it runs: every table as it stood when the backup began, and the uploaded files those rows name. Checking an archive (`verify`, and every backup after it is written) reads every member against its checksum and the rows against each other.

**Keep the install secret apart from your backups.** The archive does not hold `secret.key` from the data directory (or `QUADIT_SECRET`), which encrypts two-step sign-in codes, vault secrets, integration tokens and the mail and storage passwords; an archive that leaks does not give those away. Copy `secret.key` once to somewhere safe that is not where the archives go. A full restore checks the secret before it writes anything:

- `--secret-key FILE` gives the original secret. The restore checks that it opens the archive's secrets, and the restored install keeps it as its `secret.key` (the one the new, empty install made for itself is kept beside it as `secret.key.before-restore-…`). With `QUADIT_SECRET`, set it as it was set before and leave the flag out.
- Without the flag, the restore uses the install's own secret, and refuses, changing nothing, when that is not the one the archive was made with.
- `--without-secret-key` is for a secret that is lost for good: everything else is restored, and two-step sign-in, vault secrets, integrations, mail, file storage and backup bucket settings must be set up again.

An archive that does not say which secret it was made with cannot be checked, and a full restore refuses it. `--without-secret-key` restores it unchecked: its encrypted values open only if this install's secret (its `secret.key`, or `QUADIT_SECRET`) is the one they were sealed with, and must be set up again otherwise.

A full restore goes into an empty install, with no server running on it: a server that ran there and looked for the agents' programs has already made it not empty, so restore before its first start, or into a new data folder. The restored install's agents are off until an install admin turns them on; runs that were open end interrupted; the worktrees and operations of the archive are of an earlier machine (abandon them, or close them); each project's source is checked again on this machine; and nothing starts for 30 seconds after. The archive holds no worktree: the agents' folder (`agents` in the data folder) is the machine's own. It reads the whole archive first and refuses a damaged one before writing anything, and one made by Quadit 0.12 or earlier (schema version 38 or before), which this version cannot restore, whole or one item of it (bring it in with `quadit import-old`: see [Coming from 0.12 or earlier](#coming-from-012-or-earlier)); then it loads every row in one transaction. When it fails, the database is left empty and the files it stored are taken out again, so it can simply be run again. An archive holds no part of an upload that was still arriving: after a restore, such an upload is sent again from the start.

Scheduled backups are a switch in the admin area. Each one is read back and checked before it counts; the last one shows in the health panel. Deleted tasks, pages and files stay in the trash for 30 days first, and a file's bytes a day longer.

Archives are written to `backups` in the data directory, on the same disk as the data. To have each one also kept somewhere else, choose where in the admin area ("Also copy each backup to"), or set `copy_to` in the `backup` setting:

| `copy_to.kind` | Where each archive is copied |
| --- | --- |
| none (default) | nowhere: archives stay only beside the data |
| `files` | file storage, under `backups/`. This takes them off the machine only when file storage is a cloud bucket |
| `folder` | `folder`, an absolute path on the server: a mounted network drive or a synced folder. It must be there; the server does not make it |
| `bucket` | `bucket`, a cloud bucket of their own, set with the same fields as [file storage](#file-storage) (`kind` is `s3`, `gcs` or `azure`); its keys are stored encrypted the same way |

Every backup, scheduled or made with "Back up now", is copied once it is verified, under its own name (`quadit-YYYYMMDD-HHMMSS.tar.gz`). `keep` holds there too: after a copy gets there, the oldest copies beyond it are removed; other files in that place are left alone. Saving the setting tries the place first and refuses it, saying why, when it is not there or does not take a test write. Saving a folder puts a file `.quadit-backups` in it, and a copy goes only to a folder that has it, so an unmounted drive's empty mount point is refused, not filled (a folder set through `QUADIT_SETTING_BACKUP` needs that file made by hand). A copy that fails does not fail the backup: the archive is kept, and the reason is shown on it in the admin area, in the health panel and on the dashboards of workspace admins; the next backup tries again. `quadit backup --out` writes only where it is told.

The install secret is not in the copies either: keep `secret.key` somewhere that is neither the data directory nor where the copies go.

## Export

An admin can download a workspace as one zip of open formats, in Settings → General → Export workspace or with `GET /api/v1/w/SLUG/export`: tasks and pages as Markdown, every table as JSON, and the uploaded files. Its `README.txt` says what is where.

An export contains every project and every member's private pages, which the admin who exports could not open in the app. Only other people's workspace agent chats are left out, with their files and their agents' work in them. Treat the file accordingly. A token limited to some projects is refused an export, and each export is written to the audit log.

## Upgrades

Quadit follows [Semantic Versioning](https://semver.org): releases are tagged `vX.Y.Z`, and `quadit version` prints the version a binary is. Within a major version an upgrade breaks nothing that people or agents rely on. What changed is in [CHANGELOG.md](../CHANGELOG.md) and in the notes of each [release](https://github.com/agrigoryan/quadit/releases). Quadit does not update itself: you upgrade it the way you installed it.

| Installed with | Upgrade |
| --- | --- |
| Homebrew | `brew upgrade quadit` |
| The install script | Run it again: it replaces the binary in place and says which version it replaced. `curl … \| QUADIT_VERSION=v0.14.0 sh` installs that version instead of the newest, older or newer than the one there |
| Docker | `docker pull ghcr.io/agrigoryan/quadit:latest` and recreate the container; with Compose, `docker compose pull && docker compose up -d`. Tags: `X.Y.Z`, `X.Y` (newest patch), `X` (newest minor) and `latest`; pin one of the first three to upgrade only that far |
| `.deb` / `.rpm` | Install the newer package: `sudo apt install ./quadit_X.Y.Z_amd64.deb` or `sudo dnf install ./quadit-X.Y.Z-1.x86_64.rpm`. A running `quadit` service is restarted on the new version |
| An archive from Releases | Download the new one, replace the binary, restart the server |
| From source | `git pull && make build`, then restart the server |
| The desktop app ([its own server](#a-server-on-this-computer)) | Install the newer app: it carries the newer server, which upgrades the database at its next start. From an app whose server is 0.12 or earlier, [make a backup first](#from-the-desktop-app) |

Then restart the server, if the upgrade did not. Take a backup first (`quadit backup --out …`, see [Backups](#backups)): it is the only copy of the files as well as the database.

**What an upgrade does to your data.** The server brings the database's schema up to its own version when it starts. Run `quadit upgrade` (with the same `--data` / `--db` as the server) to do that step by itself before starting it. When the new version changes the schema, a copy of the database as it was is made first, and if the copy cannot be made, nothing is changed and the server says why:

- on SQLite, a file beside it: `quadit.sqlite.before-vN`, where N is the schema version being upgraded to;
- on Postgres, a database beside it on the same server: `<name>_before_vN`. This needs the database to itself for a moment and a role allowed to create databases; with several servers on one database, stop them all first. Where that is not possible, take a backup yourself and set `QUADIT_UPGRADE_WITHOUT_COPY=1` to upgrade without the copy.

A release that does not change the schema makes no copy. Copies are not removed by Quadit: delete old ones once the new version has proved itself. Uploaded files are not copied; an upgrade does not change them.

**Going back.** A binary refuses a database that a newer version has upgraded ("database is at version 9, this binary knows 8: use a newer binary"), so an older version cannot simply be started again. To go back: stop the server, run `quadit upgrade --undo` with the newer binary (it puts the copy in its place and keeps the upgraded database beside it as `….after-vN` or `<name>_after_vN`), then install and start the older version. Anything written after the upgrade is in the upgraded database only, not in the copy: an upload that was under way goes on from where it stood at the upgrade, and one started after it is not there. A release that did not change the schema can be undone by installing the older version again.

A data folder or database of Quadit 0.12 or earlier is not upgraded: the server and `quadit upgrade` refuse it, changing nothing, and say to bring it in with `quadit import-old` (next section).

Agents are not broken by an upgrade: the API stays at `/api/v1`, and the list of changes, their arguments, the MCP tools and the command-line tool's commands only ever gain things within a major version. `GET /api/v1/changes` says which surface version a server speaks. After upgrading the `quadit` command, copy the skill it prints (`quadit skill`) over the one your agent program reads.

## Coming from 0.12 or earlier

Quadit 0.12 ran agents on the computers they were connected from; in this version the server runs them itself, on its own machine. The data comes over from a backup made by Quadit 0.12.1 (schema version 38), into a fresh install of this version:

1. Upgrade the old install to 0.12.1 if it is older, stop its server so that nothing changes after the backup, and make a backup with it: `quadit backup --out /backups/quadit-0.12.1.tar.gz`. Keep the old data folder, its database and its file storage as they are: they stay the way back. If this version has replaced the old one already, nothing is lost: it refuses the old data and changes nothing in it. Get 0.12.1 back for the backup, from the [0.12.1 release](https://github.com/agrigoryan/quadit/releases/tag/v0.12.1), with `curl … | QUADIT_VERSION=v0.12.1 sh` or as the image `ghcr.io/agrigoryan/quadit:0.12.1`, and install this version again after it.
2. Install this version, and give it a new, empty data folder (`--data`), or an empty Postgres database (`--db`) and a data folder of its own. Its file storage must hold none of the old install's files: the files are written into this install's own file storage, as it is set when the import runs, and the import refuses, before writing anything, storage that already holds one of them. Keep this version's server stopped until the import is done: the import takes the data folder, and is refused while a server runs on it.
3. Copy the old data folder's `secret.key` into the new one before anything else runs there (or set `QUADIT_SECRET` as it was set). Each value the old install sealed with its secret comes only if this install's secret opens it.
4. See what will come over, then bring it:

```bash
quadit import-old /backups/quadit-0.12.1.tar.gz --data /new/data --dry-run
quadit import-old /backups/quadit-0.12.1.tar.gz --data /new/data
quadit import-old /backups/quadit-0.12.1.tar.gz --data /new/data --db postgres://quadit@db/quadit
quadit import-old /backups/quadit-0.12.1.tar.gz --data /new/data --workspace games --workspace music
```

The dry run prints the report and writes nothing: a data folder that is not there is not made, one that is there is left as it was, and no secret or database is made. It says what would refuse the import.

The import is refused, with nothing written, when:

- the archive is not of schema version 38: one of an older version is to be restored into 0.12.1 and backed up again there, one of this version goes in with `quadit restore`. A damaged archive, or one that lacks a table, is refused too. So is a copy of the database file itself (`quadit.sqlite`), which is not an archive: the refusal says how to make one of it.
- the install already has data;
- a sealed value of the backup would not come. The refusal names each; copy the old `secret.key` as in step 3, or run it again with `--without-secrets` to import without them. On an install with no secret yet it is refused before one is made.

What does not come when this install's secret does not open it, each named in the report: a person's two-step sign-in, with its recovery codes (they sign in without a second step until they set one up again); vault secrets; a webhook's signing secret and an integration's token or signing secret (the webhook or integration comes turned off); the client secret of Google, GitHub or OpenID Connect sign-in; the mail password; the push key (this install makes its own); and where scheduled backups were copied to (a bucket comes whole or not at all; backups then stay on the server). The metrics token is not left out: a new one, sealed with this install's secret, takes its place so that `/metrics` stays closed, and the report says to set it again. The file storage setting never comes, opened or not: set a bucket up again in the admin area if one is wanted.

The report says, by workspace, how many rows of each kind come and what is left behind; the people, by what each has to sign in with (a password, a passkey, neither; two-step sign-in, a connected account; turned off), with a warning when no administrator who comes, and is not turned off, has a password or a passkey (give one a password with `quadit admin reset-password EMAIL`); the agents and helpers; the waits cleared and the questions closed; the claims, leases and uploads let go of; the sealed values that come and those left out; and the stored files the backup lacked or no finished upload names, which do not come.

Without `--workspace`, every workspace and every person comes, in a workspace or not, and the workspaces in the trash too: one whose slug a later workspace took is named. With `--workspace`, the workspaces in use named by their slugs come, with their members and the install's administrators; a person whose membership of them was ended comes for what they did there, turned off and unable to sign in (no password, passkey, connected account or two-step sign-in); the install's audit log stays behind, and a setting that names someone who does not come names no one.

The rows are written in one transaction. When it fails, no row is written, and the files it stored are taken out again; then it can be run again. When whether the transaction was kept cannot be read, the command says so and leaves the files: look at the install before running it again, as a second run on an install with data is refused. When the rows are in, the command prints the report and says "Imported."; if rebuilding search failed afterward, it says how to rebuild it.

Then start the server, and make a backup with this version: an archive of 0.12.1 cannot be restored one task or page at a time. Everyone signs in again, as sessions do not come over: with their old password (when password sign-in is on), a passkey (only at the address it was made at), or a connected account (once its provider is set up here with its client secret); a person turned off stays turned off. Tasks, pages, comments, results, decisions, databases, files, the trash and the audit log come with their ids, times and links. What changes:

- Every agent comes suspended, with no program to run. Give each a program in Settings → Agents and turn it on. A helper an agent had made for one task comes removed: its open tasks come assigned to no one, tasks waiting on it wait on no one, and questions asked of it come closed.
- An approval still waiting for an answer comes closed, noted "asked before the import; ask again", at the time of the import: what it would have done is not run. A task that waited on an answer to a question no longer open waits on no one. Other open questions stay open.
- No task is held by anyone, and a claim on a resource held at the backup comes let go of at the backup's time.
- A person or agent whose maker does not come comes with no maker. An upload still arriving at the backup is sent again from the start.
- A change a browser sent before the backup and sends again after the import is answered as it was then and not done twice; on an install with another secret it is refused as a change id already used.
- What reads the activity history starts again from the import, as the history does not come: how many times agents handed a task on (and each agent's count for the week); the fields named when a write made on an older copy of a task is refused (none, for changes made before the import); and how long a task has waited on someone, which the dashboard then counts from the task's last change.
- Not carried: the activity history and the inbox, where each reader had got to in the feed, sign-in sessions, invitations and sign-in links, API tokens (make new ones), what agents listened and connected with, webhook deliveries, push subscriptions and the server's own queue. People's notifications start empty.
- Nothing queued by the old server runs. What is set to run goes on once the server starts: active webhooks and integrations, scheduled backups, and pages synced from a repository.

### From the desktop app

The app's [server on this computer](#a-server-on-this-computer) keeps its data in the folder `server` of the app's own data folder, and carries its own `quadit`, so the same steps are, on macOS:

1. **Before you install the new app**, open the old one, and in the admin area, under Backups, choose Back up now. The archive is in `~/Library/Application Support/Quadit/server/backups`. If you have installed the new app already, its server refuses the old data and changes nothing in it: make the backup with the `quadit` of the [0.12.1 release](https://github.com/agrigoryan/quadit/releases/tag/v0.12.1), `quadit backup` with `--data` set to that `server` folder and `--out` to a file in its `backups`.
2. Quit the app, so that its server stops, and install the new one without opening it.
3. Move the old data aside, and start a new folder with its key:

```bash
cd ~/Library/Application\ Support/Quadit
mv server server-0.12
mkdir server && cp server-0.12/secret.key server/
```

4. Bring the backup in with the `quadit` inside the new app, with your archive's own name:

```bash
/Applications/Quadit.app/Contents/Resources/bin/quadit import-old server-0.12/backups/quadit-YYYYMMDD-HHMMSS.tar.gz --data server
```

5. Open the app. Keep `server-0.12` until you have seen that everything is there.

On Windows the folder is `%APPDATA%\Quadit\server` and the command `resources\bin\quadit.exe` in the folder the app is installed in; on Linux they are `~/.config/Quadit/server` and `resources/bin/quadit`.

## HTTPS

Passkeys and phone notifications need HTTPS. Three ways:

- `quadit serve --tls-domain quadit.example.com` gets a certificate from Let's Encrypt and renews it by itself. Ports 443 and 80 must reach the server.
  Another authority that speaks the same protocol (a company's own, for one) is named with `--acme-directory <url>`, with `--acme-ca <pem file>` when its own certificate is not publicly trusted; `--acme-http-listen` moves the plain-HTTP side off port 80.
- `quadit serve --tls-cert cert.pem --tls-key key.pem` uses a certificate of your own.
- or keep plain HTTP on `:4780` behind a proxy that terminates HTTPS (Caddy, nginx, a tunnel), and set `--url https://…`.

## Addresses users give

Some addresses the server calls are written by its users: a browser's push service, webhooks, the hosts a vault secret is bound to, a service to import from, a GitHub Enterprise. The server calls them only when they are on the public internet. An address on the server's own machine (`localhost`, `127.0.0.1`), on a private network (`10.x`, `172.16–31.x`, `192.168.x`, `fd00::/8`), link-local (the cloud metadata service at `169.254.169.254`), shared (`100.64.0.0/10`, Tailscale's) or reserved is refused, whatever name leads to it: the check is made on each connection as it opens, so a name that changes what it points to gains nothing. Redirects are not followed; a push service is reached over HTTPS only.

A webhook to an agent on the same machine or network, or a secret for a service inside it, needs that network opened: `--allow-private-networks 192.168.1.0/24,::1` (or `QUADIT_ALLOW_PRIVATE_NETWORKS`), networks or single addresses, split by commas. Open no more than is needed: anyone who may make a webhook can make the server call what is there. These calls use no proxy from the environment (`HTTPS_PROXY`).

## Repository sources

A repository source is reached by the server's own `git`, wherever its address leads, so only an install admin sets one up: a person who runs the install, signed in or with a token of their own that is not read-only or limited to projects. They make it and change its settings (address, branch, folder, write mode, which side wins) in Settings → Repository sources; an agent does it only with an approval an install admin gave. A workspace admin sees the sources and syncs or removes them. Its address is an `https`, `http` or `ssh` one (`git@host:owner/docs.git` too), a path on the server's disk or a `file://` address (a folder of your own on the desktop app); one with a name or token in it, one git would read as an option, and a transport helper (`ext::…`) are refused.

A source syncs while whoever last set it up is still an install admin. When they no longer are (their admin rights taken away, their account disabled), it stops, and its last error says an install admin must save it again; saving it, even unchanged, makes it sync on their standing.

## The desktop app

The Quadit desktop app opens a server's own web address in a window of its own; the server needs nothing turned on for it.

Download it from [Releases](https://github.com/agrigoryan/quadit/releases), under the newest `desktop-v…` release: the `.dmg` for macOS (`arm64` for Apple silicon, `x64` for Intel; drag Quadit to Applications), the `.exe` installer for Windows 10 or 11, or the AppImage or `.deb` for Linux. Builds so far are pre-releases, and the system may warn the first time one is opened:

- macOS: the app is signed, and Apple checks each build (notarization). A pre-release can be out before Apple has answered, and until then macOS says it could not verify the app. Allow it under System Settings → Privacy & Security, "Open Anyway", or run `xattr -dr com.apple.quarantine /Applications/Quadit.app` once. The warning stops by itself once Apple has accepted that build.
- Windows: the app is not signed, and SmartScreen says it protected the PC. Choose "More info", then "Run anyway".

The app does the same on Windows as on macOS and Linux: it runs Quadit on the computer, and its server runs your agents' work there with Claude Code, Codex or Antigravity. Windows support is new: agents have not been run there with any of them yet.

**Inside WSL.** The Windows app finds and runs agents installed for Windows; an agent installed inside WSL is not found. If you work inside WSL, install the Linux `quadit` there (the install script, in the [README](../README.md#on-a-server)) and run everything inside WSL: the server and the agents. A browser on Windows reaches a server in WSL at `http://localhost:4780`. A program inside WSL does not reach a server on Windows' `127.0.0.1` by default: that needs WSL's mirrored networking (Windows 11 22H2 or later).

The app does not update itself: it tells you when a newer version is out, and you download it the same way.

It can also be a server itself, so that downloading it is the whole install, and the agents then work on the computer it is on: see [A server on this computer](#a-server-on-this-computer).

What the app adds to the web app:

- **Set up.** At the first start (unless you choose Set up on this computer there), and again from the app menu (Set Up Quadit…), the app walks through adding a server, signing in, notifications, the quick-capture key and, on macOS and Windows, starting at login; each step can be skipped, and each shows where it stands.
- **Start at login.** In the installed app on macOS and Windows (not on Linux, nor run from source), "Start Quadit When I Log In" (in Set Up Quadit…, and beside it in the app menu on macOS or the File menu on Windows) starts the app when you log in, without opening a window. On macOS the system may first ask you to allow it in System Settings → General → Login Items; the switch shows on meanwhile. The server on this computer and the agents on it run while the app does, so this starts them with each login; it does not start them again if they stop.
- **Answer from a notification.** On macOS, a question's notification carries its options, and a mention's has a reply field.
- **The menu-bar icon** (on Windows, in the corner of the taskbar, where its tooltip gives the number) shows how many things wait on you (the questions asked of you and the tasks that wait on you), and so does the Dock. Clicking it opens a panel that lists them, with a question's answer buttons, then the runs open now, with Stop, and what each agent is doing. Unread inbox items are not counted: they stay in the inbox.
- **Quick capture.** Alt+Cmd+N (Alt+Ctrl+N on Windows and Linux) opens a small window that makes a task or a page from anywhere; the shortcut can be turned off in Set Up Quadit….
- **Open in desktop app**, in the web app's user menu in a browser, opens the same page in the app.


- Adding a server, the app asks `GET /api/v1/version` (no sign-in needed) whether the address is a Quadit server, which version of the sign-in hand-off it speaks, and whether its pages are laid out for a window without a title bar (`desktop.inset`). On macOS such a server's window has none: the page fills the window to its top edge and the window's buttons sit over its top left corner. A server that does not say so (one older than this) keeps a window with a title bar until its window is next made after it is upgraded.
- Passkeys and Google, GitHub or OpenID Connect sign-in do not work inside the app's window, so the app signs in through the system browser: it opens `/desktop/connect` there, the person signs in as usual (second step included) and presses Continue, and the browser hands the app a code that works once, for two minutes. The app trades it at `/desktop/finish` for a session of its own, of the steps the browser's session took: a browser signed in with one step hands over a session that still owes the second, where one is owed. That address answers only the app's own windows, so no link or page can sign a browser in with a code made for another account.
- The browser hands the app this server's address as set with `--url`, and the app checks it is the address it was given: add the server in the app by that same address.
- `/desktop/finish` answers only the app's own load of it, which carries the header `X-Quadit-Handoff: 1`: a proxy in front of the server must pass that header on (proxies do unless told otherwise). Its address carries the code and the app's secret for it, so keep query strings of `/desktop/finish` out of the proxy's access log.
- The app adds a server over plain `http://` without asking only on this computer or a private network (a private address, `localhost`, a `.local`, `.home.arpa` or `.internal` name); anywhere else it asks first, and says the connection is not encrypted.
- The app's session is listed under Settings → Sign-in and security, Signed-in browsers, as "Quadit desktop", and is signed out there like any browser. Each hand-off is in the audit log as a sign-in with the method `desktop`.
- The app shows a notification for each new inbox item of the workspace open in it, from the live connection (it has no push). "Send push notifications" off, under Settings → Notifications, turns these off too.

### A server on this computer

The app can run Quadit for you on the computer it is on, with no terminal: choose **Set up on this computer** on its first screen, which asks only your name, or File → Set Up on This Computer… later. It starts the `quadit` it carries (the same server, with the web app inside), adds it to the server list as "This computer", makes your account and a workspace called "Personal", and signs you in. All of this happens in one window, the one your workspace then opens in. It can sit in the list beside servers elsewhere.

- The app makes the account itself: it starts the server with a key of its own (`quadit serve --app-key-stdin`), made anew at each start and kept only in its memory, and sets the install up with it. Only a request carrying that key can set this install up (`POST /api/v1/auth/setup` with the key in `X-Quadit-App-Key`), so nothing else on the computer can make its first account; its `/setup` page says the app does it. The app signs you in with the same key whenever its window has no session (`POST /api/v1/auth/app-session`), so the account needs no password.
- Before the app counts its server as running, and before it sends it the key or a cookie, the server proves it holds the key: the app sends a fresh random value to `POST /api/v1/auth/app-proof` (no key, no session) and checks the answer, an HMAC-SHA256 of that value under the key. Another program that took the port cannot answer it, and the app says another program answers there.
- The account is a real one, the install's owner and admin, recorded as its local owner: the server keeps that record itself (it is written only by the app's set-up, in the same transaction as the account, and the admin area neither shows nor changes it). It has no email address and no password until you add them: to sign in from a browser too, set an email under Settings → Profile and a password under Settings → Sign-in and security (no current password is asked for one the account does not have). Without an email it is sent no mail.
- Daily backups are on from the start, as the stored `backup` setting (`"hour": 0`, the first time the server runs each day, keeping 14), which you can change or turn off in the admin area.
- An install that was set up with the form before, by an older app, keeps its account and its password: the app cannot sign it in by itself and shows its sign-in page.

- The server runs while the app does: the app starts it when it starts, and tells it to stop when you quit; the server finishes what it is doing on its own, without holding up the quit or a logout. Closing the windows leaves the app in the menu bar (the tray on Windows and Linux) and the server running. If the app ends any other way, the server stops with it (`quadit serve --stop-on-stdin-close`). To have it running all the time, let the app start at login.
- It listens on this computer only, at `http://127.0.0.1:4780`, or at another free port when 4780 was taken when it was first set up. That address never changes afterwards, because sign-ins and agents' settings are tied to it: if the port is still held a few seconds into a later start, the app says another program has it instead of moving, and you start the server again once the port is free. Other devices cannot reach it, and it trusts no proxy (`--trusted-proxies=`): everything reaches it directly. Passkeys are off for it (`QUADIT_SETTING_AUTH_PASSKEYS=false`), since a passkey cannot be made for an address that is a number like `127.0.0.1`: from a browser, sign in with your email and password. Until it runs, its window shows why it cannot be reached rather than loading its address, which another program may hold.
- Its data is the folder `server` in the app's own data folder: `~/Library/Application Support/Quadit/server` on macOS, `%APPDATA%\Quadit\server` on Windows, `~/.config/Quadit/server` on Linux. The app never deletes it. Removing "This computer" from the server list stops the server and keeps the folder; running Quadit on this computer again uses it. Show Data Folder and Show Log open it. Its log is `server.log` there, started anew at a start once it is over 5 MB, with the one before kept as `server.log.1`.
- The server list shows whether it is starting, running, stopped or failed (with the reason and the last lines of its log), with Start, Stop and Restart; File → Server on This Computer has the same. If it exits on its own, the app starts it again, up to three times, then shows it as failed.
- It gets the PATH of your login shell, so the [optional programs](#optional-programs-on-the-server) (`git`, `ffmpeg`, Chrome) are found as they are in a terminal, even when the app was opened from the Dock. On Windows it gets the PATH a terminal opened now would get, read from the registry.
- `quadit backup` and the other commands work on it as on any server, with `--data` set to that folder. A newer app carries a newer server, which upgrades the database at its first start, copying it first ([Upgrades](#upgrades)).

### Agents on this computer

The server on this computer runs its install's agents, as every server on SQLite does ([agents](agents.md#where-agents-run)): they work on this computer, as you, with the programs you installed and signed in to, in the folders each project's source names. Turn them on in the admin area, under Agents. The server finds the programs on the `PATH` it gets from your login shell, as it finds `git`. They stop with the server: quitting the app cuts the work under way short, and it goes on when you open Quadit again ([when Quadit stops](agents.md#when-quadit-stops)).

## Several tenants on one install

On a host whose workspaces belong to different customers or teams, keep each workspace's agents to what it was given. In the admin area, under Agents: turn "New workspaces may run agents" off, so that a new workspace runs none until you allow it; for each workspace you allow, give it its folders, the only ones its admins may point a project into, and set the most runs it may have at once, so that one workspace cannot take every slot ([Several workspaces on one install](agents.md#several-workspaces-on-one-install)). A workspace's runs use the install's sign-ins unless its agents have API-key accounts, and every run is the server's operating-system user: the folders limit what a workspace's admins can point a project at, not what a running program can read. Workspaces that must not reach each other's files need an install each, or their runs [in containers](agents.md#several-workspaces-on-one-install) with an API-key account of its own for each workspace: workspaces that use one account share its home folder.

## Several servers

More than one copy of the server can share a Postgres database and a cloud file store (not SQLite, and not files on local disk). Sessions, cursors, task leases, job claims, rate counts, page presence and uploads in progress are all in the database or the file store, and a write taken by one server wakes the live connections held by the others. Jobs (the daily backup, emptying the trash) run once, on whichever server claims them; a backup is written to that server's data directory.

The agents run on one machine. A server on Postgres may run them only when started with `--run-agents` (`QUADIT_RUN_AGENTS=true`), with a data folder of its own, which it then locks as a server on SQLite does; the others serve people only, and a run's calls to them are answered `agents_elsewhere`. The first server that may run them takes them, and that machine keeps them, across its restarts, by the id in its data folder's `agents/host` (keep that file with the folder: removed, the machine is a new one). What needs that machine (checking a source, a removal, a merge a person asks) is written down, and the server holding the agents takes it. While it holds them, it checks its hold on the database every 5 seconds; lost, every run there stops.

To move the agents to another machine, start Quadit there with `--run-agents` and choose **Run agents here** in its admin area, under Agents (`POST /api/v1/admin/agents/here`). It is refused while Quadit on the old machine still holds its connection to the database (`holder_alive`): stop it there first. Then runs under way there end, interrupted, and their agents start a new session here when asked again; worktrees there stay, of an earlier machine, to be abandoned, and merges or removals open there can only be closed; each project's source is checked again here, so its folder must be at the same path on this machine, with the same repository; the programs must be installed and signed in here; and nothing starts for 30 seconds.

Syncing pages with a git repository and GitHub integrations run on one server at a time: each pass, timed, asked for by hand or by a webhook, is held in the database by the server running it, which stops it after 15 minutes (a repository) or 10 (GitHub). A pass asked for by hand while one runs, on this server or another, says so at once; a pass that ran past its time records nothing over the one that took over. Each server keeps its own working copy of a repository in its data directory. The servers' clocks must agree within a few minutes, as they should anyway.

## Accounts with no mail server

```bash
quadit admin reset-password someone@example.com     # prints a new password, turns off their second step
quadit admin make-admin someone@example.com
quadit admin token games @coordinator               # an API token for a member, printed once
```

## Monitoring

| Address | What |
| --- | --- |
| `/healthz` | The process is up |
| `/readyz` | The database and the file store answer. A cloud file store that is set but cannot be used makes it fail: the server then keeps no file on its own disk instead, and takes the store as soon as it answers. The Docker image's health check is this address |
| `/metrics` | Prometheus counters: requests, the time they took (the histogram `quadit_http_request_duration_seconds`), rows per table, waiting jobs, dead webhook deliveries |

Each request gets an id, sent back in the answer's `X-Request-Id`: the one the request came with when it is up to 64 letters, digits and `.`, `_`, `:` or `-` (a proxy in front may set it), or else a new one. The log has one line per request (`request`, with its method, its route, its status, its size, the time it took and the caller's address, but not its path, which can hold an invitation's token), and that line, like the line of a request that failed, carries the id as `request_id`. With `--log-json` the lines are JSON.

The admin area's health panel shows failing webhooks, deliveries given up on or waiting to go out, repository syncs and integrations with errors, failing background jobs and the last backup. The dashboard shows the webhooks, deliveries, repository syncs and last backup to workspace admins whose sign-in or token is not limited to some projects, since its numbers are the whole workspace's; anyone else's dashboard has none.

## What Quadit sends out

No telemetry: the server, the `quadit` command and the desktop app send nothing about their users, the work in them or how they are used, to the project or to anyone else. There are no usage counts, no crash reports and no account with us. The website has no analytics either.

Quadit reaches other machines only for what is set up:

| What | When |
| --- | --- |
| Google, GitHub or another OpenID Connect provider | Someone signs in with it |
| S3-compatible storage, Google Cloud Storage or Azure | Files or backups are kept there |
| The mail server | Invitations, password resets and notices are sent by email |
| The browser's push service (Apple, Google or Mozilla) | Someone turns on push notifications; the message is encrypted for their device |
| Webhooks, the GitHub integration, imports | An admin sets them up |
| A repository source | An install admin sets it up |
| Secrets in the vault | An agent asks the server to make a call with one, to the hosts the secret is bound to |
| GitHub's list of releases | The desktop app reads it at most once a day to say when a newer version is out. It asks for the list and sends nothing else |

## Optional programs on the server

| Program | Used for |
| --- | --- |
| `claude`, `codex`, `agy` | The agents' programs, Claude Code, Codex and Antigravity (any of them), installed and signed in for the user the server runs as ([agents](agents.md#programs-and-sign-ins)) |
| `git` | The agents' worktrees and merges (git 2.29 or later). Syncing a folder of Markdown files in a repository with pages. The server keeps only the last commit, and for a source with a folder only that folder (git 2.25 or later; an older git, or a remote that refuses a shallow clone, gets a whole copy) |
| `ffmpeg`, `ffprobe` | A sheet of stills for each uploaded clip, so agents can look at video cheaply |
| Chrome or Chromium | The render check: a picture of a task or page as a person sees it. Set `QUADIT_CHROME` if it is not on the path. On Windows the server finds Chrome where its installer puts it, else Edge. Where the browser cannot make its own sandbox and stops with "No usable sandbox!" (Ubuntu 23.10 and later, most containers), set `QUADIT_CHROME_ARGS=--no-sandbox`; the Docker image already does |
