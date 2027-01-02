# Recorded Jellyfin responses

Recorded from a throwaway Jellyfin 12.4.0 server with the TheTVDB plugin, for the Jellyfin adapter's contract tests.

- Tokens, secrets, codes, IDs, addresses, names of users, servers and libraries, and private dates are made up.
- Fields the app has no use for were removed, so a missing field here doesn't mean Jellyfin leaves it out.
- `shows_1`, `episodes_1` and `episodes_1_missing_only` hold only chosen examples, with `TotalRecordCount` changed to match. The `episodes_page_*` files keep the real total.
- Requests list the path, query and body, but not the `Authorization` header.
- `split_show_*` come from a Library with a Show split over two folders. Jellyfin lists such a Show once, but its Episodes point at both copies, and the unlisted copy can only be found by its ID. Asking for both IDs at once returns one of them again.
- An approved Quick Connect secret keeps returning the same token, even once that token was signed out and gets `revoked_token`.
- While Quick Connect is turned off, every secret gets the `quick_connect_*_disabled` answers. Codes given out before work again once it is turned back on.
- Libraries a user hid from their home screen are missing from `/UserViews` unless `includeHidden=true`.

## One Show

`one_show_*` were recorded from a sixth throwaway 12.4.0 server, which had no internet access, with made-up Shows named after a TheTVDB ID. `Example Show` is split over two folders of the Library, and a third copy is in another Library.

- With a Show as `parentId`, Jellyfin returns the Episodes of every copy of it in the same Library, for the listed copy and for the others. It never gave those in the other Library.
- `ids` finds an unlisted copy by its ID. `parentId` has no effect along with it, so it doesn't say which Library the copy is in.
- An unknown `parentId` gets 400 with a text body.

## Marking an Episode as played

`mark_played_*` were recorded from a second throwaway 12.4.0 server without the TheTVDB plugin. Each has a `*_state` file with the Episode read back straight afterwards. The three for an already played Episode are in order: `mark_played_no_date`, `mark_played_again_no_date`, `mark_played_again_past_date`.

- Jellyfin stores the `datePlayed` it is sent and returns it as `LastPlayedDate` in UTC. It keeps seven decimal places and rounds any beyond that. The number of decimals returned varies: `.123Z` comes back as sent, and a whole second as `.0000000Z`.
- Send `datePlayed` in UTC with a `Z`. A date without a zone is taken as the server's local time, and the answer to the request then differs from the date read back.
- Without a date, an Episode that has none gets the current time and a play count of 1. One that already has a date keeps it.
- Marking a played Episode again without a date changes nothing. With a date, it replaces the stored one, even with an older one, and adds 1 to the play count.
- Marking clears the resume position.
- A file holding several Episodes is one item, so marking it marks them all.
- A revoked token gets 401 with no body, and the Episode is unchanged.

## File paths

`episodes_with_paths` was recorded from a fourth throwaway 12.4.0 server, signed in to as a user who isn't an administrator. Its Episodes were given their play details through the API.

- `Path` is only returned when `fields` has it, and has the file's full path on the server. It is given to users who aren't administrators too.
- With the same folder in two Libraries, each Library lists the same Episodes under the same IDs.

## Files, versions and added dates

`episodes_with_versions*`, `episodes_version_count`, `version_paths_by_id`, `other_version_by_ids` and `mark_played_several_versions*` were recorded from a fifth throwaway 12.4.0 server, with generated files matched to a real Show and no TheTVDB plugin. Episodes 2 and 5 have two versions each, and one file holds Episodes 3 and 4. `episodes_with_versions_admin` was read as an administrator and the rest as an ordinary user. Both get the same paths, versions and added dates.

- Two files for an Episode in the same folder, named alike up to ` - 1080p` and ` - 720p`, were listed as one item without anyone merging them. Versions merged by hand or kept in different folders weren't tried.
- `Path` only has the file of the version listed. `MediaSources` has the path of every version, and is only returned by a bulk read when `fields` has it.
- `MediaSourceCount` in `fields` says how many versions an item has, and is left out when there is only one. `/Items?ids=` with several IDs then gives the `MediaSources` of just those.
- A file holding several Episodes is one item with one `Path`, and `IndexNumberEnd` is the last of them.
- The other version has its own ID, which `/Items?ids=` doesn't find. `/Items/{id}` does.
- Marking either version as played or unplayed changes `Played` on both. Only the one marked gets the play count.

### Added dates

`DateCreated` is only returned when `fields` has it. The dates here were given to the files before they were added.

- By default, `DateCreated` is the file's modified time, not when Jellyfin found it. Changing a file's modified time changed `DateCreated` at the next scan, with the same ID and watched state.
- With `UseFileCreationTimeForDateAdded` turned off, a new Episode gets the time it was scanned, and changing the file's modified time no longer changes it.
- After a file was removed, scanned, put back under the same name and scanned again, the Episode had its old ID and was still played. Its `DateCreated` was the new file's modified time.
- Adding another version can change which one is listed. The Episode then has another ID, `Path` and `DateCreated`, and goes back to the old ones once that version is removed. It stayed played throughout.

### Time taken

A Library of 6000 generated Episodes, read in six pages of 1000. Each is the median of ten reads, on a local server with tiny files that have one stream each, so only the differences matter.

| `fields` | One page at a time | After the first page, the rest at once | Size |
| --- | --- | --- | --- |
| `ProviderIds` | 1.04s | 0.65s | 4.3 MB |
| `ProviderIds,Path` | 1.04s | 0.66s | 4.7 MB |
| `ProviderIds,Path,DateCreated` | 1.06s | 0.70s | 4.9 MB |
| `ProviderIds,Path,DateCreated,MediaSourceCount` | 1.03s | 0.73s | 4.9 MB |
| `ProviderIds,Path,MediaSources` | 6.30s | 3.05s | 13.0 MB |
| `ProviderIds,Path,MediaSources,DateCreated` | 6.27s | 3.09s | 13.3 MB |

## Play details and marking an Episode as unplayed

`episodes_play_details` and `mark_unplayed_*` were recorded from a third throwaway 12.4.0 server, with made-up Shows and no TheTVDB plugin. Each request to mark has a `*_state` file with the Episode read back straight afterwards, and some have a `*_before_state`. They are in this order: `mark_unplayed`, `mark_unplayed_again`, `mark_unplayed_part_watched`, `mark_unplayed_several_episodes`, `mark_unplayed_missing_item`, `mark_unplayed_revoked_token`.

`episodes_play_details` is the bulk read the app already sends, which returns everything below without extra `fields`. Its Episodes are:

| Episode | What was done | `Played` | `PlayCount` | `PlaybackPositionTicks` | `LastPlayedDate` |
| --- | --- | --- | --- | --- | --- |
| 10 | Nothing | false | 0 | 0 | left out |
| 1 | Marked as played with a date | true | 1 | 0 | the date sent |
| 2 | Stopped a third of the way through | false | 1 | 4000000000 | set |
| 3 | Finished, then stopped a third of the way through | true | 2 | 4000000000 | set |
| 4 | Stopped after ten seconds | false | 1 | 0 | set |
| 5 | Finished twice | true | 2 | 0 | set |
| 6 | Played, then marked as unplayed | false | 0 | 0 | left out |
| 7 | A file holding two Episodes, marked as played with a date | true | 1 | 0 | the date sent |

- `PlayCount` and `PlaybackPositionTicks` are always there, and 0 when there is none. `LastPlayedDate` and `PlayedPercentage` are left out instead.
- A tick is 100 nanoseconds, so 4000000000 is 400 seconds.
- `PlayCount` goes up when playback starts. An unplayed Episode can have a play count and a last played date, with or without a resume position, so only `Played` says whether it was played.
- A played Episode can have a resume position, from being watched again.
- `DELETE /UserPlayedItems/{id}` marks an Episode as unplayed. It sets the play count and resume position to 0 and removes the last played date. The answer is the new state.
- It clears the same details from an Episode that is unplayed but part-watched. On one with nothing to clear it gets 200 and changes nothing.
- A file holding several Episodes is one item, so marking it as unplayed covers them all.
- An unknown ID gets 404. Reading it with `/Items?ids=` gets 200 with no items.
- A revoked token gets 401 with no body, and the Episode is unchanged.
