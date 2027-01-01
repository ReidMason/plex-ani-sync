# Plex webhook messages (issue #226, spec #202)

Researched 2027-01-01. Nothing here was recorded or tested: webhooks need an account with Plex Pass. The manual review in #202 settles what is unconfirmed.

Plex's article, https://support.plex.tv/articles/115002267687-webhooks/, returned HTTP 403 to an automated fetch. It was not read directly. What is attributed to it comes from search excerpts and from libraries that quote it, so check it by hand. Plex's API reference (https://developer.plex.tv/pms/) doesn't describe them: in the text that could be fetched, they are only named in a list of features.

## Documented by Plex, seen second-hand

- Webhooks need Plex Pass. (Search excerpt)
- Each event is a `POST` to the configured address, with JSON in a multipart request. `media.play` and `media.rate` also have a JPEG thumbnail as a second part. (Search excerpt)
- `media.scrobble` is "Media is viewed (played past the 90% mark)". (Quoted by [plex-api for Rust](https://docs.rs/plex-api/latest/src/plex_api/webhook/mod.rs.html))
- The other events are `library.on.deck`, `library.new`, `media.pause`, `media.play`, `media.rate`, `media.resume`, `media.stop`, `admin.database.backup`, `admin.database.corrupted`, `device.new` and `playback.started`. None is described as a change to the played state. (Same source, which gives descriptions; the wire names of those not starting with `media.` are inferred)
- A message has top-level `event`, `user` and `owner`. `user` is true if it is sent because that user has a webhook, and `owner` if it is sent because the server's owner has one. Both are true when the owner triggers it. (Search excerpt)
- A server sends messages for the person signed in to it and for shared users. (Search excerpt)

## Third parties only

- The JSON is in a form field named `payload`. ([Splunk](https://www.splunk.com/en_us/blog/tips-and-tricks/splunking-webhooks-with-the-http-event-collector.html))
- `Account` has `id`, `title` (the username) and `thumb`, and `Server` has `title` and `uuid`. ([plexwebhooks for Go](https://pkg.go.dev/github.com/hekmon/plexwebhooks), plex-api for Rust)
- `Account.id` is relative to the server, and the owner's is 1. (plexwebhooks for Go; the sample in plex-api for Rust also has 1)
- `Player` has the viewer's public IP address in `publicAddress`. (Splunk)
- Messages come from servers the account doesn't own, and from Plex's own streaming service: a sample has `Server.uuid` as `tv.plex.provider.vod` and `owner` false. (Splunk, and a [forum reply](https://forums.plex.tv/t/plex-webhook-events-for-client-when-playing-off-remote-server/919457))
- Marking as played or unplayed by hand sends nothing. ([2022 feature request](https://forums.plex.tv/t/send-webhooks-events-for-mark-as-played-unplayed/787736), with no answer from Plex)

## Unconfirmed

- Whether Plex already shows the Episode as Watched when `media.scrobble` arrives. It is sent at 90%, while still playing.
- Whether `Account.id` is the plex.tv ID for anybody. If the owner's is always 1, it can't be compared directly with the linked Plex Account's ID.
- Whether `Server.uuid` is the server's `machineIdentifier`.
- Whether a mark made through the API, as Mirror does, sends anything.
- Whether a failed message is sent again, and how long Plex waits for an answer. Nothing was found on either.
- Whether every event is multipart, or only those with a thumbnail.

## What this means for #227

- Accept multipart and read only the `payload` part. Accepting a plain JSON body too costs little.
- Treat `Account.id` 1 as the server's owner, not as a plex.tv ID, until the manual review.
- Made-up examples should be marked as unconfirmed.
