# Recorded Plex responses

Recorded from a real Plex 1.43.5 server, for the Plex adapter's contract tests. One unwatched Episode was marked as played and then marked unwatched again.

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
- Marking one of these Episodes wasn't recorded, so whether it also marks the others is unknown.

## Marking an Episode as played

Each request has a `*_state` file with the Episode read back straight afterwards. All are for the same Episode, in this order: `mark_played_before_state`, `mark_played_without_access`, `mark_played_with_date`, `mark_played_again`, `marked_unwatched_state`.

- Plex ignores the `lastViewedAt` it is sent and uses the current time. The play count becomes 1.
- Marking a played Episode again, without a date, raises the play count to 2 and replaces `lastViewedAt` with the current time.
- An accepted request gets 200 with no body.
- An unwatched Episode has no `viewCount` or `lastViewedAt`, and neither does one marked unwatched again. The request that marked it unwatched wasn't kept.
- An invalid token gets 401 with an HTML body, and the Episode is unchanged. A valid token without access to the Episode wasn't tried.
