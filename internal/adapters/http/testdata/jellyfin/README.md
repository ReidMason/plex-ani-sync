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

## Marking an Episode as played

`mark_played_*` were recorded from a second throwaway 12.4.0 server without the TheTVDB plugin. Each has a `*_state` file with the Episode read back straight afterwards. The three for an already played Episode are in order: `mark_played_no_date`, `mark_played_again_no_date`, `mark_played_again_past_date`.

- Jellyfin stores the `datePlayed` it is sent and returns it as `LastPlayedDate` in UTC. It keeps seven decimal places and rounds any beyond that. The number of decimals returned varies: `.123Z` comes back as sent, and a whole second as `.0000000Z`.
- Send `datePlayed` in UTC with a `Z`. A date without a zone is taken as the server's local time, and the answer to the request then differs from the date read back.
- Without a date, an Episode that has none gets the current time and a play count of 1. One that already has a date keeps it.
- Marking a played Episode again without a date changes nothing. With a date, it replaces the stored one, even with an older one, and adds 1 to the play count.
- Marking clears the resume position.
- A file holding several Episodes is one item, so marking it marks them all.
- A revoked token gets 401 with no body, and the Episode is unchanged.
