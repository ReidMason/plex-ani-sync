# AniList API limits (issue #69, spec #67)

Researched 2026-11-29.

## Verified from AniList's own docs

Source: AniList API v2 docs, Rate Limiting guide (https://docs.anilist.co/guide/rate-limiting, mirrored at https://anilist.gitbook.io/anilist-apiv2-docs/docs/guide/rate-limiting). docs.anilist.co returned HTTP 403 to automated fetch, so the text was read through the gitbook mirror and search excerpts of the live page.

- Normal limit: 90 requests per minute.
- Currently degraded: the page says the API is limited to **30 requests per minute**, "a temporary measure until the API is fully restored". The reduced limit is not reflected in the headers; throttling shows at `X-RateLimit-Remaining` of 60 once the 30 are used.
- Headers: `X-RateLimit-Limit`, `X-RateLimit-Remaining` on every response.
- Exceeding the limit: a 1-minute timeout and `429 Too Many Requests`. Those responses also carry `Retry-After` (seconds) and `X-RateLimit-Reset` (Unix timestamp). Error body message is "Too Many Requests.".
- A separate burst limiter rejects many requests in a very short period. Its size is not documented.
- Limit raises are not being accepted at present.

Source: Considerations guide (https://anilist.gitbook.io/anilist-apiv2-docs/docs/guide/considerations).

- During severe outages AniList may lower limits or suspend access; an unavailable API returns 403 with a GraphQL error.
- IPs sending large request volumes may be blocked.

## Not found in primary sources

- Query complexity limit: not documented in the guides read.
- Alias count limit and mutation batching limit: not documented.
- Maximum `perPage`: the Pagination page was not reachable.

Web searches returned no AniList-specific statement on these. They would need an observed test against the live API (send chunks of increasing size and record errors) or confirmation from AniList's Discord.

## Recommendations

- Default requests per minute: keep **30**. It matches the documented degraded limit and is a third of the normal 90. Raise only once the docs drop the degraded warning. This is already the code default (`DefaultAniListRequestsPerMinute`), so no change is needed.
- `SaveChunkSize`: keep **25** for now. No alias or complexity limit is documented, so any larger value is unverified. A chunk costs one request however many aliases it holds, so a bigger chunk would save budget, but only after a live test shows AniList accepts it. The burst limiter is a further reason not to send very large or rapid batches.
- Follow-up: run an observed test of the largest accepted aliased mutation, then revisit `SaveChunkSize`.
