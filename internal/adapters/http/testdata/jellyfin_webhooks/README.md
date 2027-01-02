# Recorded Jellyfin webhook messages

Recorded from a throwaway Jellyfin 12.4.0 server with the official [Webhook plugin](https://github.com/jellyfin/jellyfin-plugin-webhook) 22.0.0.0 and made-up Episodes, for tests that read webhook messages.

- `trigger` lists the API requests that caused the messages, in order, and `messages` what arrived, in order. `stateOnArrival` is the Episode's state for that person, requested from Jellyfin as soon as the message arrived and before it was answered.
- `*_all_properties` files come from a second destination that sends every property of every playback and user data message. The others use the [settings below](#plugin-settings).
- Tokens, IDs, addresses, `traceparent` and names of users and servers are made up. User `...02` is `test-user` and `...03` is `other-user`.
- `Content-Length` was removed, as the made-up values change it. From `*_all_properties`, these were removed too: `RemoteEndPoint` (the viewer's IP address), device and session IDs, stream details (`Video_0_*`), and fields the app has no use for.
- Playback was reported through the API as a player does, not by playing the file. Marks by hand use the request Jellyfin's web app sends. The plugin was set up through the API, not its settings page.

## Plugin settings

These send only what Mirror needs. Only a Jellyfin administrator can change them: another user gets 403.

1. Install **Webhook** from the plugin catalogue and restart Jellyfin.
2. In its settings, fill in **Server Url**. It is required, but not sent with this template.
3. Choose **Add Generic Destination** and paste the address into **Webhook Url**. **Webhook Name** is only for display.
4. Notification Type: only **User Data Saved**.
5. User Filter: optionally the person's own Jellyfin user. With none ticked, messages about everyone are sent.
6. Item Type: only **Episodes**.
7. Leave **Send All Properties** off. Turn on **Do not send when message body is empty**, as the template leaves the body empty for what Mirror doesn't need. Trimming whitespace was on too.
8. **Add Request Header** with key `Content-Type` and value `application/json`.
9. Template:

```handlebars
{{#if_equals SaveReason 'PlaybackProgress'}}{{else}}{{#if_equals SaveReason 'PlaybackStart'}}{{else}}{{#if_equals SaveReason 'UpdateUserRating'}}{{else}}{"Played":{{#if Played}}true{{else}}false{{/if}},"ServerId":"{{ServerId}}","NotificationType":"{{NotificationType}}","UserId":"{{UserId}}","ItemType":"{{ItemType}}","ItemId":"{{ItemId}}","SeriesId":"{{SeriesId}}","SaveReason":"{{SaveReason}}"}{{/if_equals}}{{/if_equals}}{{/if_equals}}
```

- Without the template, use **Send All Properties** instead. Progress messages then arrive throughout playback and hold the username. With playback notification types on as well, they hold the viewer's IP address too.
- Keep a tag away from a closing brace: `{{/if}}}` fails to compile and nothing is sent, with an error only in Jellyfin's log.

## Request format

- `POST` over HTTP/1.1 with the JSON as the whole body, one message per request. There is no signature or sign-in, so only the address shows who it is from.
- `Content-Type` is `text/plain; charset=utf-8` unless the header above is set, even though the body is JSON.
- IDs have no dashes with Send All Properties, but have dashes in a template. `ServerId` never has any, and equals `Id` from `/System/Info/Public`.

## What is sent

| What was done | `SaveReason` | `Played` | Messages with the settings above |
| --- | --- | --- | --- |
| Finished | `PlaybackFinished` | true | 1 |
| Stopped partway, never played before | `PlaybackFinished` | false | 1 |
| Stopped partway, played before | `PlaybackFinished` | true | 1 |
| Marked as played, by hand or as Mirror does | `TogglePlayed` | true | 1 |
| Marked as unplayed | `TogglePlayed` | false | 1 |
| Season or whole Show marked | `TogglePlayed` | as marked | 1 for each Episode, none for the Season or Show |
| Changed with `POST /UserItems/{id}/UserData` | `UpdateUserData` | as set | 1 |
| Playback started, or made a favourite | `PlaybackStart`, `UpdateUserRating` | current state | none |
| Playback progress | `PlaybackProgress` | current state | none |

- `PlaybackFinished` means playback stopped, not that the Episode was finished. With `Played` false it isn't an unwatch. With `Played` true it can be a rewatch stopped partway.
- Only a `PlaybackStop` message has `PlayedToCompletion`, and it has no `Played` or `SaveReason`.
- Past about 90%, a progress report already marks the Episode as played, before playback stops (`finish_past_the_end_mark_all_properties`).
- Marking an Episode that is already in that state sends a message again.
- A mark by hand and one by Mirror look the same. Nothing says which app or person made the change: one made by an administrator for somebody else holds the other person's `UserId`.

## Timing

- The server already showed the new state in every message with a `Played` field: all 98 such messages of the run agreed with a read made on arrival.
- Messages arrived within about 0.3 seconds of the request that caused them, or 0.5 for the first of the run. With one destination's messages, 53 of 54 arrived before that request was answered, so the app can hear about its own mark before it knows the mark worked.
- A Season of six Episodes arrived as six messages within 0.2 seconds.
- `UserDataSaved` and `PlaybackStop` for the same finish can arrive in either order.

## Failed messages

Nothing is sent again. Each case below was one attempt, watched for the time given.

| Answer | Watched for | What the plugin does |
| --- | --- | --- |
| 500 | 60 seconds | Logs a warning |
| 404 | 5 seconds | Logs a warning |
| Connection refused | 65 seconds | Logs a warning |
| No answer | 130 seconds | Gives up after 100 seconds and logs an error |

- The plugin's source has no retry or queue for these messages either, so those missed while the app is down are lost.
- After a 4xx or 5xx answer, Jellyfin writes the full webhook address and the message to its own log.
- Destinations are sent to one after another, so a slow one delays the next.
- With `PlaybackStop` turned on, a listener that took 5 seconds to answer held up the player's own stop request by 5 seconds. Marking wasn't held up.
