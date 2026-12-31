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
