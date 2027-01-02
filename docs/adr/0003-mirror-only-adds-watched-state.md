# Mirror only adds watched state and ignores the play dates it creates

Replaced in part by [ADR 0004](0004-mirror-carries-out-unwatches.md): Mirror now also marks Episodes unwatched. What this says about play dates still holds.

Mirror marks an Episode as played on a Media Source when it is Watched on another, and never marks one unwatched. A server only reports what is watched now, so an unwatched Episode looks the same as one never played, and a rebuilt server would look like a mass unwatch; a wrong unwatch also loses play history. We chose this over two-way state, which needs each server's previous state remembered and can be added later.

Plex stamps a marked Episode with the current time and ignores any date sent with the request (checked on 1.43.5). An AniList Entry's paused or dropped status comes from when its Episodes were last played, so mirroring an old play to Plex would make a dropped Show look current. Every play Mirror creates is therefore recorded, and its date is ignored unless the Episode is played again later.

## Consequences

- Records of mirrored plays must outlive the Media Source, or its false dates would count once the server is added again.
- A Restore marks Episodes in the same way, so its plays are recorded with Mirror's and their dates ignored alike. Its real dates come from the Backup.
- A Restore can also mark Episodes as unwatched, because there a User approves each one against a Backup that shows it unwatched, and the server is backed up just before. The operation is on a separate kind of connection (`UnwatchingSource`), so that nothing does it by accident.
- Marking an Episode as unwatched clears its play date, play count and resume position. So it is left alone, with a reason, whenever the server doesn't show it exactly as it was when backed up, and when it is already unplayed, as it can be part-watched.
- An unwatch ends any play Mirror or a Restore created on that item. A play dated after it is real, even within the ten minutes below, while an older date stays false, as another Plex Account on the server can still have it.
- Plex shows the time of the Mirror as when the Episode was watched.
- Marking an Episode that is already played raises its play count on Plex, so each Episode is read once more just before it is marked, as reading whole Libraries first can take over a minute. A Mirror works from that fresh read and never from a Mirror Plan, which would be out of date.
- The User doesn't approve each change. A Mirror Plan is a dry run to check it first, and every change is a Mirror Record.
- A false date is only replaced by the real one while the Episode is certainly the same: by its own IDs, by its place in the Show on the same server, or, when it has no number, by being the same item there with the same title. If the item has been identified as another Episode since, its date is dropped instead, so an Entry with no other date is treated as being watched.
- Marking the same server through two addresses would do the same, so Media Sources are told apart by the server's own ID (Plex's `machineIdentifier`, Jellyfin's `Id`) and, for Jellyfin, the user. One whose ID can't be read is Unavailable to Mirror.
- When Plex gives no clear answer to a mark, such as an error of its own, the date it may have created is unknown. A play of that Episode on that server within ten minutes of the attempt is then taken as Mirror's, which a real one started there afterwards is too long to be. One on another server is real, as finishing an Episode there is often what made Mirror mark it.
- Mirror was built when it wasn't known whether marking one Episode of a shared Plex file also marks the others, so it records and marks them together, and skips them once the User has played one of them there. Recordings have since shown that Plex keeps each apart, when marking as played and as unplayed, and a Restore treats them so. On Jellyfin a file holding several Episodes is one item, and is marked either way as a whole.
