# Recorded Plex responses

Recorded from a real Plex 1.43.5 server, for the Plex adapter's contract tests. One unwatched Episode was marked as played and then marked unwatched again. The play details, marking as unplayed and shared file recordings came from a throwaway server instead, described under [Play details](#play-details-and-marking-an-episode-as-unplayed). So did `episodes_with_versions`, from another one described under [Versions and added dates](#versions-and-added-dates).

- IDs, titles, file paths and dates are made up. The library is always `1`. The dates Plex set while marking were moved by the same amount, so the gap between them is real. The 2020 date is the one that was sent.
- Fields the app has no use for were removed, so a missing field here doesn't mean Plex leaves it out.
- A `removed://` guid stands for one that wasn't a `plex://` guid.
- `episodes` and `episodes_several_in_a_file` hold only chosen Episodes, with `size` and `totalSize` changed to match.
- Requests list the path, query and paging headers, but not the token or other headers. All were sent with `Accept: application/json`.
- `GET /identity` wasn't recorded. The app relies on its `machineIdentifier`, as documented at https://developer.plex.tv/pms/.

## Episode IDs

- With `includeGuids=1`, the bulk request returns an Episode's TheTVDB, TMDB and IMDb IDs in `Guid`. Not every Episode has all three, and one without any has no `Guid` at all, like the last one in `episodes`.
- `Guid` is separate from `guid`, which is Plex's own ID.

## A file holding several Episodes

`episodes_several_in_a_file` comes from a file listed under 72 Episodes, trimmed to the first three.

- Each Episode is its own item, with its own rating key, external IDs, `Media` ID and `Part` ID. Only the `file` path shows that they share a file.
- Marking one of them as played or unplayed leaves the others alone. See the `shared_file_*` recordings below.

## Marking an Episode as played

Each request has a `*_state` file with the Episode read back straight afterwards. All are for the same Episode, in this order: `mark_played_before_state`, `mark_played_without_access`, `mark_played_with_date`, `mark_played_again`, `marked_unwatched_state`.

- Plex ignores the `lastViewedAt` it is sent and uses the current time. The play count becomes 1.
- Marking a played Episode again, without a date, raises the play count to 2 and replaces `lastViewedAt` with the current time.
- An accepted request gets 200 with no body.
- An unwatched Episode has no `viewCount` or `lastViewedAt`, and neither does one marked unwatched again. The request that marked it unwatched wasn't kept.
- An invalid token gets 401 with an HTML body, and the Episode is unchanged. A valid token without access to the Episode wasn't tried.

## Play details and marking an Episode as unplayed

`episodes_never_played`, `episodes_part_watched`, `episodes_played`, `missing_item`, `set_resume_position*`, `mark_unplayed_*` and `shared_file_*` were recorded from a throwaway Plex 1.43.5.11079 server in a container. It was unclaimed, so no Plex account was involved, and held generated files that Plex matched to a real Show. Requests were let in through its `allowedNetworks` setting instead of a token. The fake IDs are separate from those in the other recordings.

- Each request to mark has a `*_state` file with the Episode read back straight afterwards. They are in this order: `mark_unplayed_missing_item`, `mark_unplayed_already_unplayed`, `mark_unplayed_part_watched`, `mark_unplayed_refused_token`, `mark_unplayed`.
- `mark_unplayed_before_state` is the Episode before the last two, marked as played twice and then given a resume position.
- `mark_unplayed_refused_token` was sent with an invalid token from outside the allowed networks. From inside them, this server accepted the same token.

In bulk reads and single ones:

| Episode | `viewCount` | `viewOffset` | `lastViewedAt` |
| --- | --- | --- | --- |
| Never played, or marked as unplayed | left out | left out | left out |
| Part-watched | left out | 300000 | set |
| Played twice, then part-watched | 2 | 300000 | set |

- `viewOffset` is the resume position in milliseconds. No field is ever 0 when there is none.
- An unplayed Episode can have a `lastViewedAt`, so only `viewCount` says whether it was played. Plex raises it when an Episode is finished, not when it starts.
- The resume position was set with `/:/progress`. Reporting real playback with `/:/timeline` gave the same fields.
- `GET /:/unscrobble` marks an Episode as unplayed and gets 200 with no body. It removes the play count, last played date and resume position.
- It clears the same details from an Episode that is unplayed but part-watched. On one with nothing to clear it gets 200 and changes nothing.
- An unknown ID gets 404 with an HTML body, both when marked and when read.
- An invalid token gets 401 with an HTML body, and the Episode is unchanged.
- The Show and Season keep their own `viewCount` and `lastViewedAt` after every Episode is marked as unplayed. Only their `viewedLeafCount` goes back to 0.

`shared_file_*` use a file listed under two Episodes. The first was marked as played, which left the other unplayed. Then, with both played, the first was marked as unplayed, which left the other played.

## Versions and added dates

`episodes_with_versions` was recorded from a second unclaimed throwaway Plex 1.43.5.11079 server, set up like the one above. Episodes 2 and 5 have two versions each, and one file holds Episodes 3 and 4. The fake IDs are separate from those in the other recordings. It was read without an account, so what someone a server is shared with gets wasn't tried.

- The bulk read returns every version's path without being asked. Each version is an entry in the Episode's `Media`, with its own `Part` and `file`.
- `addedAt` is always there, in seconds. The dates here were given to the files before they were added, and Plex used their modified times, not when it found them.
- The Episodes of one file have the same `addedAt`.
- Changing a file's modified time, or adding another version of an Episode, left `addedAt` and the rating key as they were after the next scan.
- After a file was removed, scanned, put back under the same name and scanned again, the Episode had a new rating key. Its `addedAt` was about when it was found again, 16 seconds after the new file's modified time. It was still played.

## One Show

`one_show_*` were recorded from a third unclaimed throwaway Plex 1.43.5.11079 server, set up like the one above, with a file holding two Episodes. The fake IDs are separate from those in the other recordings.

- `/library/metadata/{id}/allLeaves` returns a Show's Episodes with the same IDs, files, dates and watched state as the bulk read, and pages like it.
- It leaves `Guid` out unless `includeGuids=1` is sent.
- An unknown ID gets 404 with an HTML body.
