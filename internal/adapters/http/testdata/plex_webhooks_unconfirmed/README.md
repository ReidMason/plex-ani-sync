# Made-up Plex webhook messages (unconfirmed)

None of these were recorded. They follow [docs/research/plex-webhooks.md](../../../../../docs/research/plex-webhooks.md), which says what comes from Plex's documentation and what only from third parties. The manual review in #202 settles what is right, and these should then be corrected or replaced by recordings.

- `payload` is the JSON of the form field of that name. Tests send it as `multipart/form-data`, some with an image as a second part.
- `unconfirmed` says what each example assumes.
- All of them assume that `Server.uuid` is the server's `machineIdentifier`.
