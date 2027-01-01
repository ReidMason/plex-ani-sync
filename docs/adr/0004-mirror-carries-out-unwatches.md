# Mirror carries out unwatches

When an Episode was last seen Watched on a Media Source and no longer is, Mirror marks it unwatched on every other one that can be copied to. This replaces the part of [ADR 0003](0003-mirror-only-adds-watched-state.md) that says Mirror only adds watched state; what it says about play dates stays. Without it, an unwatch is undone by the next run. What made it possible is that each run remembers what it saw on every server, by item, so an unwatched Episode no longer looks like one never played.

Marking an Episode unwatched clears its play date, play count and resume position for good. So whenever it isn't certain that the User unwatched it, or that the item is still the one that was compared, it is left Watched.

## Consequences

- The User approves no change and there is no limit on how many a run makes. Instead, a server is backed up just before anything on it is unwatched, and nothing is if that Backup isn't made or lacks anything.
- The Backup is made with the connection that then unwatches, so both are of the same server and account as was compared. If that can't be confirmed, nothing is unwatched there.
- A Mirror opens an `UnwatchingSource` in one place only, which returns it only with the Backup made through it.
- Each item is checked against what was compared, the Backup, and the server once more. A play it gained meanwhile keeps every copy of the Episode on that server Watched. On a server that is only copied to, plays never decide anything, so one is cleared as long as the Backup has it. One made after the Backup is left for the next run to back up first.
- An item that is missing, or was added again, is a new starting point and never an unwatch. A rebuilt server so doesn't look like a mass unwatch.
- An unwatch is finished once no other server that can be copied to has the Episode Watched. While a server is Unavailable it waits, as long as anything was last seen Watched there, even if that wasn't this Episode. Waiting too long keeps the Episode from being marked as played again, but clears nothing that it otherwise wouldn't.
- A server that is only copied from can go on showing the play. The unwatch is then kept with that item, not with the one it was made on, so it lasts when that one is gone and never reaches a server that joins later. Until a later play there, the Episode being Watched elsewhere again or a Restore of it, the play doesn't count, and it is cleared if the server can be copied to by then. An unwatch keeps waiting instead when it isn't certain that the item is of the same Episode and account, or while not every Episode the item holds was unwatched.
- A play a Restore made on any server, even one outside Mirror, cancels an unwatch of the same Episode that is from before it. A Restore that marks an Episode unwatched is mirrored as if the User had done it.
- What Mirror unwatched is remembered as unplayed and not as an unwatch of the User's, so it is never passed on again.
- Jellyfin marks a file holding several Episodes as a whole, so such an item is only unwatched when every Episode that any server shows in the file is to be, whatever the direction of that server. Until then it is skipped and nothing in the file is marked as played. Jellyfin can list only the first Episode, so an item that may hold more than it lists is skipped too, and waits while the only server that could tell is Unavailable. An item whose file no server has ever listed with several Episodes can't be told from any other.
- Plex keeps each Episode of a file apart. Those to unwatch are recorded and checked together, then marked one by one, and the rest are left alone once one was played. What one run didn't get to is done by the next.
- A play or a Restore of any Episode in a file cancels the unwatch of the whole file, as playing the file plays them all.
