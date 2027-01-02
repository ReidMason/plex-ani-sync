# Plex Ani Sync

Syncs the anime you watch in Plex or Jellyfin to the sites where you track it. Go backend serving an embedded Vite/React SPA, Postgres for storage. Sign-in goes through an OIDC provider such as Authentik.

## Run

Set up the OIDC provider first (see [Authentik setup](#authentik-setup)). Copy `.env.example` to `.env` (git-ignored) and fill it in. Generate the encryption key once and keep it (losing it means everyone has to sign in to Plex and Jellyfin, and authorise AniList, again, and the Backups in the database can't be read):

```sh
openssl rand -base64 32
# without openssl:
head -c 32 /dev/urandom | base64
# PowerShell:
[Convert]::ToBase64String((1..32 | ForEach-Object { Get-Random -Maximum 256 }))
```

```sh
docker compose up --build
```

Open <http://localhost:8080>.

The database is kept in the named volume `postgres-data`, which stays when the containers are removed. `docker compose down -v` deletes it, along with every Backup.

### Moving an existing install to the named volume

Before the named volume, the database was in a volume without a name. **If you start the new `docker-compose.yml` without following these steps, the app starts with an empty database.** Your data is still in the old volume then, and can be [brought back](#if-the-app-already-started-empty).

Until you have checked the result, don't run `docker compose down`, `docker volume prune` or `docker system prune`. Run the steps one at a time, and stop if one fails.

1. Stop the app but not the database, so that nothing changes while it is copied:

   ```sh
   docker compose stop plex-ani-sync
   docker compose start postgres
   ```

2. Save the database to a file, and check that the list this prints has lines with `TABLE DATA`:

   ```sh
   docker compose exec postgres pg_dump -U plex-ani-sync -Fc -f /tmp/plex-ani-sync.dump plex-ani-sync
   docker compose exec postgres pg_restore --list /tmp/plex-ani-sync.dump
   docker compose cp postgres:/tmp/plex-ani-sync.dump plex-ani-sync.dump
   ```

3. Get the new `docker-compose.yml`, if you haven't yet, and start only the database. It starts empty, in the named volume:

   ```sh
   docker compose up -d --wait postgres
   ```

4. Load the file into it:

   ```sh
   docker compose cp plex-ani-sync.dump postgres:/tmp/plex-ani-sync.dump
   docker compose exec postgres pg_restore --clean --if-exists --single-transaction --exit-on-error -U plex-ani-sync -d plex-ani-sync /tmp/plex-ani-sync.dump
   ```

5. Start the app with `docker compose up -d --build`, sign in and check that your media sources are there.

The old volume isn't deleted by any of this. `plex-ani-sync.dump` holds everything in the database, so keep it private, and delete it once you no longer need it.

#### If the app already started empty

Run `docker compose stop plex-ani-sync`. Find the old volume with `docker volume ls -f dangling=true`; `docker volume inspect <volume>` says when each was created. Then save its database to a file:

```sh
docker run -d --name old-postgres -v <volume>:/var/lib/postgresql/data postgres:17-alpine
docker exec old-postgres pg_dump -U plex-ani-sync -Fc -f /tmp/plex-ani-sync.dump plex-ani-sync
docker cp old-postgres:/tmp/plex-ani-sync.dump plex-ani-sync.dump
docker rm -f old-postgres
```

If `pg_dump` can't connect, wait a few seconds and try again. If it says the database or role doesn't exist, that volume belongs to something else: run the last command and try another.

Once you have the file, set the database that started empty aside and make a new one to load the file into:

```sh
docker compose exec postgres sh -c 'if grep -q "_postgres-data/_data /var/lib/postgresql/data" /proc/self/mountinfo; then psql -U plex-ani-sync -d postgres -c "ALTER DATABASE \"plex-ani-sync\" RENAME TO \"plex-ani-sync-empty\"" && createdb -U plex-ani-sync plex-ani-sync; else echo "This is not the new database, so nothing was changed"; exit 1; fi'
```

It only works on the named volume, so it can't change the old database. Then carry on from step 4.

What the app saved after it started empty is kept as `plex-ani-sync-empty`. To go back to it, stop the app, run this, and start the app again:

```sh
docker compose exec postgres psql -U plex-ani-sync -d postgres -1 -c 'ALTER DATABASE "plex-ani-sync" RENAME TO "plex-ani-sync-recovered"' -c 'ALTER DATABASE "plex-ani-sync-empty" RENAME TO "plex-ani-sync"'
```

Once you have checked the result and no longer need it, delete it with `docker compose exec postgres dropdb -U plex-ani-sync plex-ani-sync-empty`.

## Configuration

| Variable | Description |
| --- | --- |
| `DATABASE_URL` | Postgres connection string (required; set by compose) |
| `PUBLIC_BASE_URL` | Externally visible base URL (required). The OIDC redirect URI is `<PUBLIC_BASE_URL>/auth/callback` |
| `OIDC_ISSUER_URL` | OIDC issuer URL; discovery runs at startup and the app exits if it fails (required). It must be reachable from inside the container, so not `localhost` |
| `OIDC_CLIENT_ID` | OIDC client ID (required) |
| `OIDC_CLIENT_SECRET` | OIDC client secret (required) |
| `APP_ENCRYPTION_KEY` | Base64 of 32 random bytes; encrypts Plex, Jellyfin and AniList tokens, webhook addresses and the contents of Backups at rest (required). Losing it means everyone has to sign in to Plex and Jellyfin, and authorise AniList, again, and existing Backups can't be read |
| `LISTEN_ADDR` | Listen address, default `:8080` |
| `ANILIST_CLIENT_ID` | AniList API client ID. Optional, but must be set together with `ANILIST_CLIENT_SECRET`; enables authorising Trackers on AniList. See [AniList setup](#anilist-setup) |
| `ANILIST_CLIENT_SECRET` | AniList API client secret. Optional, but must be set together with `ANILIST_CLIENT_ID` |
| `SCHEDULE_TIMEZONE` | IANA timezone whose midnight starts each day of daily Backups, Scheduled Mirrors and Scheduled Syncs, default `UTC` |
| `ANILIST_REQUESTS_PER_MINUTE` | Cap on requests to AniList, default `30` (AniList documents 90 but has lowered it before) |
| `LOG_LEVEL` | `debug`, `info`, `warn` or `error`, default `info`. See [Mirror](#mirror) for what `debug` adds |
| `LOG_FORMAT` | `json` for JSON logs, otherwise plain text. Not passed on by compose |

## Authentik setup

1. **Applications > Providers > Create > OAuth2/OpenID Provider.** Client type `Confidential`, redirect URI strict match on `<PUBLIC_BASE_URL>/auth/callback`.
2. **Applications > Applications > New Application > With existing provider.** Set a name and slug (e.g. `plex-ani-sync`).
3. Copy the client ID and secret from the provider into `.env`. The issuer is normally `https://<authentik-host>/application/o/<slug>/`.

## Media servers

Each User connects their own servers, during setup or later on the media sources page. Plex and Jellyfin work together or alone.

- **Plex**: sign in with a Plex account, then pick from the servers it can access or add one by address.
- **Jellyfin**: needs version 12.0 or newer. Enter the server's address, including any sub-path (without `http://` or `https://`, `https` is tried first), then sign in to each server in one of two ways:
  - **Quick Connect**: approve a code in Jellyfin, with a link that opens the right page. Offered when the server has Quick Connect enabled.
  - **Username and password**: the password is used once to sign in and never stored.

Addresses must be reachable from inside the container, so not `localhost`.

## Mirror

Mirror marks Episodes watched on one media server as played on the others, and those marked unwatched on one as unwatched on the others. Both follow the choice made for each server. Every server starts Off. On the Media Sources page, set each one that should take part, then pick its libraries:

- **Both ways**: its watches go to other servers, and it is brought up to date with them.
- **Copy from only**: its watches and unwatches go to other servers, and Mirror never changes it. If it still shows an Episode you marked unwatched elsewhere, that Episode isn't marked as played again until you play it again.
- **Copy to only**: it is brought up to date with the others, and its own watches and unwatches go nowhere. Playing an Episode there doesn't keep it from being marked unwatched.

Backups, Restores and AniList syncs ignore this choice.

A plan only shows what it would change. **Mirror now** reads the servers again and makes every change it finds, without asking. An Episode marked unwatched on one server since the last run is marked unwatched on the others, which clears its play date, play count and resume position there. Each server is backed up first, and nothing is marked unwatched on one that can't be. An unwatch waits for a server that is unavailable, and the Episode isn't marked as played again meanwhile. Playing it again on a server that is copied from, or restoring it as played, cancels the unwatch. If a server set to **Copy from only** can be copied to later, unwatches made elsewhere are then carried out there too.

The **Scheduled Mirror** does the same as Mirror now every day at midnight, after the daily Backup and before the Scheduled Sync. It is off until a User turns it on, and applies every change without asking, so make a plan first. Turning it on only reads the servers, to remember what is watched from then on, and the first run is at the next midnight. A run that couldn't happen, was missed or was cut short is tried again on startup and then every hour. One that only failed some changes isn't, as the next night's run tries those again. The Mirror page shows how the last run went, whichever way it was started.

The **Webhook Mirror** mirrors an Episode soon after it is finished or marked unwatched, when a server sends a [webhook message](#webhooks) about it. It is off until a User turns it on, separately from the Scheduled Mirror, and applies every change without asking. A message only says which Show to look at: that Show is read again on every server in Mirror, and only what the servers say counts. It waits until no message has come for 30 seconds, but at most five minutes, and for any other run to finish. It tries nothing again, and messages waiting when the app stops are lost. Plex sends nothing when an Episode is marked by hand. All of that waits for the next Scheduled Mirror or Mirror now, so turning on both is best. The Mirror page shows the last webhook change that failed until a later run succeeds for that Show.

A file holding several Episodes is one item on Jellyfin and one per Episode on Plex. Marking the Jellyfin item unwatched does the same to each of its Episodes on Plex. The other way round, the Jellyfin item is skipped with a reason until all of them are unwatched. Playing any Episode in the file on a server that is copied from, or restoring one, cancels the unwatch for all of it.

Each plan and run has its own `run_id` on all its log lines. They show what started it, how long each server took to read, and the changes and skips by reason. A Webhook Mirror also logs each Episode it changed, and why it left a message alone. To log each Episode changed or skipped in every run, set `LOG_LEVEL=debug` in `.env` and run `docker compose up -d`. Lines about an Episode hold show titles, but never tokens, server addresses or file paths.

## Webhooks

Plex and Jellyfin can send a message when an Episode is finished, and Jellyfin also when one is marked by hand. Each server's card on the Media Sources page has its own address, the setup steps and when the last message arrived. The Webhook Mirror acts on them, once turned on.

- Plex needs the server owner's Plex Pass. Jellyfin needs its Webhook plugin, which only an administrator can set up.
- The server must be able to reach `PUBLIC_BASE_URL`. If a login page is in front of the app, let `/api/webhooks/` through.
- The address is the only thing that protects it, so keep it private, and replace it on the card if it leaks. The app never logs it, but a reverse proxy may, and Jellyfin does when a message fails.

Each message is logged with its `media_source_id`, event and whether it was passed on or why not. The `message_id` on those lines is also on the one that says why the Webhook Mirror ignored it, or which `run_id` it waits for. `LOG_LEVEL=debug` adds the names of the fields received, never their values.

## Backups

The Backups page saves what each User has watched on a media server: the watched state, last played date, play count and resume position of every Episode in every show library. On Jellyfin, those are the libraries of type "Shows": one of mixed movies and shows isn't backed up, and can't be chosen for syncing or Mirror either. It also saves everything on each Entry of their AniList anime list, including private Entries and notes once AniList is authorised; otherwise only what is public, and the Backup is marked incomplete. Backups are kept when the server is removed from the app or AniList is unlinked. Backups don't protect against losing the app's own database, so back that up too.

Everything is backed up each day after midnight, before that day's Scheduled Mirror and Scheduled Sync, unless a User switches it off on the Backups page. What failed, or was missed while the app wasn't running, is tried again on startup and then every hour. Daily Backups, and those made before a Restore or a Mirror, are deleted after 30 days, except the newest and the newest complete one of each server and AniList account. Backups made by hand or uploaded are kept until their User deletes them.

A Backup can be downloaded as a file and uploaded again later, including to a fresh install. Files aren't encrypted. They hold no passwords or tokens, but do hold everything in the Backup, such as the server's address and file paths, or private AniList notes. An upload can be up to 16 MiB, and 64 MiB once decompressed, which is enough for over 100,000 Episodes. A reverse proxy in front of the app needs to allow bodies of that size (`client_max_body_size` in nginx, which is 1 MB by default).

From a Backup, a User can make a Restore Plan: what would bring the same server back to it, or bring another of their Media Sources to it, such as a rebuilt server or a Jellyfin one after moving from Plex. Making one only reads the server. The original server is recognised by its own ID at any address, and its items by theirs. Elsewhere, Episodes are matched in the same way as by Mirror, and those that can't be are listed with the reason. The User then chooses which Episodes to mark as watched again, and which ones that are unwatched in the Backup to mark as unwatched; the latter are never chosen for them. Marking an Episode as unwatched also clears its play date, play count and resume position on the server, and a Restore can't put the last two back. The server is backed up just before anything is written, and nothing is written if that fails. Jellyfin gets the original play dates back. Plex can only show the time of the Restore, but AniList syncs and later Backups use the original dates.

A Backup of AniList is restored to the account linked now, which must be authorised. Each Entry is one change with its current and restored values. Only missing Entries to add back, and changes that lower, clear or overwrite nothing, are chosen to start with; any other status counts as overwriting. Entries added since the Backup can be deleted, but only from a complete Backup of the same account. Everything saved on an Entry is restored, except that a custom list missing from the account is reported rather than made. AniList is backed up first, each Entry is checked again just before it is written, and what AniList saved is compared with what was asked for. Every change is kept on the Audit Log page.

AniList may post restored Entries to the User's activity feed. To avoid that, turn off list activity in AniList's settings before restoring; the app never changes those settings.

## AniList setup

Optional. Without it Users can still link an AniList username and read their Sync Plan, but cannot authorise the app to change their list.

1. Open <https://anilist.co/settings/developer> and **Create New Client**.
2. Set the redirect URL to `<PUBLIC_BASE_URL>/auth/anilist/callback`.
3. Copy the client ID and secret into `ANILIST_CLIENT_ID` and `ANILIST_CLIENT_SECRET` in `.env`. Setting only one makes startup fail.

## Development

```sh
docker compose up -d postgres
cd web && pnpm install && pnpm build
go test ./...   # needs Docker (Postgres via testcontainers)
```

Run the server against the compose Postgres:

```sh
export DATABASE_URL=postgres://plex-ani-sync:plex-ani-sync@localhost:5432/plex-ani-sync?sslmode=disable
export PUBLIC_BASE_URL=http://localhost:8080
export OIDC_ISSUER_URL=... OIDC_CLIENT_ID=... OIDC_CLIENT_SECRET=... APP_ENCRYPTION_KEY=...
go run ./cmd/plex-ani-sync
cd web && pnpm dev   # Vite on :5173, proxies /api and /auth to :8080
```

After editing migrations or queries, run `sqlc generate`.

## Credits

Show-to-AniList mappings come from [Fribb/anime-lists](https://github.com/Fribb/anime-lists). Episode-level mappings for Seasons folded into one Entry come from [Anime-Lists](https://github.com/Anime-Lists/anime-lists). Thanks to the maintainers and contributors of both.
