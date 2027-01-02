# Plex Ani Sync

Syncs the anime a person watches in a media server to the sites where they track it.

## Language

**User**:
A person who signs in through Authentik. Owns their Media Sources and, later, their Trackers.
_Avoid_: Account, member, profile

**Session**:
A signed-in browser's long-lived, revocable authorisation to act as a User.
_Avoid_: Login, token

**Plex Account**:
A User's plex.tv identity, proven by signing in with Plex. It holds the credential used to talk to any Plex server that account can access. A User links it before adding Plex Media Sources.
_Avoid_: Plex login, Plex user

**Jellyfin Sign-in**:
A User's proof of who they are on one Jellyfin server, given by approving a code there or by username and password. It belongs to a single Media Source, because Jellyfin has no identity shared between servers. Signing in again replaces it and keeps the Anime Libraries; the User may do so as a different Jellyfin user.
_Avoid_: Jellyfin Account, API key

**Media Source**:
A User's connection to one server that holds their watch history, such as a Plex or Jellyfin server at a given address. A User can have several, of any mix of kinds. A Plex one uses the User's Plex Account; a Jellyfin one has its own Jellyfin Sign-in.
_Avoid_: Integration, server connection

**Webhook Address**:
The secret address one Media Source's server sends messages to when something happens on it. A message is only a hint that an Episode may have changed, and is never taken as what is Watched.
_Avoid_: Webhook URL, callback

**Unavailable**:
A Media Source state: it could not be read when its watch history was needed, for a run or to list Shows on the mappings page, because the server is down, its sign-in no longer works or its response is unreadable. The read continues with the other Media Sources, and fails only if all are Unavailable.
_Avoid_: Offline, broken

**Discovered Server**:
A Plex server the User's Plex Account can access, found through plex.tv and not yet a Media Source. It may be owned by the User or shared with them. Relay Connections are never used.
_Avoid_: Detected server, available server

**Connection**:
One address a Discovered Server can be reached at, local or remote. Listing probes every Connection and shows which respond. The shortest responding one (local before remote on a tie) is the default, and the User may pick any responding one instead; adding the server saves the chosen address as the Media Source.
_Avoid_: Endpoint, URI

**Library**:
A named section of a Media Source that groups media of one kind, such as "Anime". Only libraries of shows are relevant.
_Avoid_: Section, collection

**Anime Library**:
A Library a User has chosen as holding anime. Only Anime Libraries are synced to a Tracker; every Show in one is treated as anime.
_Avoid_: Synced library, enabled library

**Mirrored Library**:
A Library a User has chosen to take part in Mirror. It is chosen separately from Anime Libraries, so it can hold any shows, and only counts while the Mirror choice of its Media Source isn't Off.
_Avoid_: Mirror source, synced library

**Show**:
A series in one or more Anime Libraries or Mirrored Libraries, made up of Seasons. Copies on different Media Sources that share a TVDB ID are one Show, holding every Episode any copy has.
_Avoid_: Series, title

**Season**:
A numbered group of Episodes within a Show.

**Episode**:
A single installment of a Season. It is the same Episode on whichever Media Sources hold it.

**Watched**:
An Episode state: the User has played it at least once on any of their Media Sources. Carries when it was last played on any of them.
_Avoid_: Seen, viewed, completed

**Mirror**:
Marking an Episode as played on a Media Source because it is Watched on another, or as unwatched because of an Unwatch. The User sets each Media Source to Off, Both ways, Copy from only or Copy to only. Watched Episodes are pooled from the Mirrored Libraries of those that can be copied from, and those that can be copied to are brought up to date with the pool, without the User approving each change. One that is only copied to gives nothing to the others, and one that is only copied from is never changed. What the last one did is kept until the next. Media Sources that reach one server as the same account count as one that does whatever either allows, while different accounts on it stay separate. A Media Source is backed up just before anything on it is marked unwatched, and nothing is if that fails. The play date a Mirror creates on a server is not a real one, so it never counts as when the Episode was last played. It never changes a Tracker.
_Avoid_: Sync (that is writing to a Tracker), two-way sync

**Unwatch**:
The User, or a Restore, marking an Episode unwatched on a Media Source that can be copied from, where a Mirror last saw it Watched. The next Mirror carries it out on every other Media Source holding the Episode that can be copied to, and it waits for those it can't change yet, during which the Episode isn't marked as played again. It finishes without those that are only copied from: the play one still shows no longer counts, and is cleared if Mirror can copy to it later. A later play on a Media Source that can be copied from, or a Restore of the Episode as played on any server, cancels it. An item holding several Episodes is only marked unwatched once all of them were, and a later play or a Restore of any Episode in a file cancels the Unwatch of the whole file. An Episode missing, or added again, is not an Unwatch.
_Avoid_: Unplay, removal (that is in a Restore Plan)

**Mirror Plan**:
The Episodes a Mirror would mark as played or unwatched, and on which Media Source, plus those skipped and why, as they were when it was made. It is a dry run: nothing on it is approved or applied, and a Mirror reads the Media Sources afresh without using or changing it. The latest one is kept until the User starts making another, and is gone even if that fails.
_Avoid_: Sync Plan

**Scheduled Mirror**:
A Mirror the project makes for a User every day at midnight, once enabled, after the Daily Backup and before the Scheduled Sync. It applies every change unattended, like one the User starts, and leaves the Mirror Plan alone. Turning it on changes no Media Source, but remembers what is Watched, so that an Unwatch before the first run is noticed. One that couldn't happen or was cut short is tried again every hour; one that only missed an Unavailable Media Source, or failed some changes, counts as done. A User who enabled it after the most recent midnight waits for the next.
_Avoid_: Auto mirror, background mirror

**Webhook Mirror**:
A Mirror of only the Shows that messages to a Webhook Address are about, once enabled, which is separate from enabling the Scheduled Mirror. It reads those Shows from every Media Source in Mirror once no message has come for 30 seconds, or five minutes after the first, and applies every change unattended. It leaves the Mirror Plan, the last run and what is remembered of other Shows alone, and never tries a change again: that is left to the next Mirror of everything. The last change that failed is shown until a later Mirror succeeds for its Show. Turning it on remembers what is Watched, as for the Scheduled Mirror.
_Avoid_: Instant mirror, live mirror, webhook sync

**Mirror Record**:
A permanent note of one attempt to mark an Episode as played or unwatched on a Media Source: which User, Episode and server, which of the two, whether a Scheduled Mirror, a Webhook Mirror or the User started it, whether it worked, and for a play the play date the server then showed and the real one, if known. Kept after the Media Source is removed, so a date Mirror created is never taken for a real one. The User doesn't approve what a Mirror changes, so this is where they can review it. A Restore keeps the same note of each Episode it marks, saying that it was a Restore.
_Avoid_: Audit Record (that is a change on a Tracker)

**False Play**:
A play Mirror or a Restore put on a server that carries a date the User didn't watch on, or may do because the server didn't confirm it. Its date is replaced by the real one, or by none if that isn't known, before it is used. A later play of the Episode is a real one, and so is any after a Mirror or a Restore marks it unwatched.
_Avoid_: Fake play, mirrored date

**Tracker**:
A site a User's watch progress is tracked on, such as AniList. A User links one by their public username, and may then Authorise it so syncs can change their list. Added after Media Sources.
_Avoid_: Destination, target, sink

**Authorised**:
A Tracker state: the User has granted this project permission to change their list on the site. A Tracker that is not Authorised can only be read, so it yields a Sync Plan but is never changed. Authorisation can lapse or be revoked, returning the Tracker to not Authorised.
_Avoid_: Connected, logged in

**Entry**:
A single item on a Tracker with its own episode numbering, such as one AniList anime. One Show can span several Entries, and one Entry can span several Seasons.
_Avoid_: Title, listing

**Mapping**:
A link between a run of Episodes in a Show's Season and a run of Episodes in an Entry. A Show is fully mapped when every Episode it has is covered by a Mapping.
_Avoid_: Match, link

**Custom Mapping**:
A Mapping this project maintains by hand for episodes the shared dataset gets wrong or lacks. It wins over any dataset Mapping it overlaps and survives dataset refreshes.
_Avoid_: Correction, override, patch

**Unmapped**:
A Show with no Mapping at all.

**Needs Review**:
A Show whose Mappings exist but disagree with the Episodes it has, such as differing episode counts. It is not synced until the dataset or a Custom Mapping fixes it.
_Avoid_: Broken, invalid

**Progress**:
The number of an Entry's Episodes that are Watched, counted across every Season Mapped to it. Episodes need not be consecutive. An Episode counts once however many Media Sources it was played on.
_Avoid_: Position, last episode

**Sync Plan**:
The changes a sync would make to a User's Tracker, each with the Entry's current and proposed state and a reason, plus the Shows skipped and why. It has at most one change per Entry, however many Media Sources contributed. The latest one is kept with when and how it was computed; a manual run or a Scheduled Sync replaces it. While any Media Source is Unavailable, changes that would set an Entry to paused or dropped are held back and listed as skipped. The User then chooses which of its changes to Sync.
_Avoid_: Diff, preview

**Sync**:
Writing a chosen change from a Sync Plan to the User's Authorised Tracker, one Entry or many at once. Each Entry succeeds or fails on its own.
_Avoid_: Push

**Scheduled Sync**:
A run the project makes for a User every day at midnight, once enabled. It always pulls the Tracker afresh, replaces the latest Sync Plan, and, in Apply mode, Syncs every change in it. A failed run retries until one succeeds; a run that only missed an Unavailable Media Source counts as succeeded, with a warning. A User who enabled it after the most recent midnight waits for the next.
_Avoid_: Auto sync, background sync

**Dry run**:
A Scheduled Sync mode that only replaces the latest Sync Plan and changes nothing on the Tracker. Making a Mirror Plan is one for Mirror. Also what an Apply run falls back to while the Tracker is not Authorised.

**Apply**:
A Scheduled Sync mode that also Syncs every change in the plan.
_Avoid_: Full sync

**Audit Record**:
A permanent note of one change written, or attempted, on a Tracker: which User and Entry, whether a Scheduled Sync, a manual Sync or a Restore made it, the Entry's state before and after, and whether it succeeded, which a Restore can't always confirm. A state before of "not on list" means the Entry was added, and one after means a Restore deleted it. Kept so changes can be reviewed and later reverted.
_Avoid_: History, log line

**Backup**:
A copy of one Media Source's watched state, or of one Tracker's list, as it was at one moment. A Media Source's covers every Library on it, not only Anime or Mirrored ones; a Tracker's covers everything saved on each Entry. It never holds this project's own settings, Mappings or records, nor any credentials.
_Avoid_: Snapshot, export, archive

**Daily Backup**:
A Backup the project makes of each Media Source and Tracker that has none from that day yet, after midnight and before the Scheduled Mirror and the Scheduled Sync. On for every User until they switch it off. It is deleted after 30 days, unless it is the newest of its Media Source or Tracker, or the newest that isn't incomplete.
_Avoid_: Scheduled backup, auto backup

**Restore**:
Bringing a Media Source or Tracker back towards a Backup by writing chosen changes from a Restore Plan. A Media Source's Backup can go to any of the User's Media Sources, of either kind. What it writes to is backed up just before, and nothing is written if that fails. Marking an Episode unwatched also clears its play count and resume position on the server. A Mirror then carries either over to the other Media Sources, like the User's own change.
_Avoid_: Import, rollback, revert

**Restore Plan**:
The changes that would bring a Media Source or Tracker back to a Backup, split into those that add history back and those that remove history gained since. The User approves which to write; removals are never chosen for them. Nothing is chosen for them when the Backup is of another Jellyfin user on the same server, or when both are Plex servers and it isn't known to be of the Plex Account linked now, as it can be another person's history. The same goes for a Backup of another AniList account, and then the plan never proposes deleting Entries. Servers without accounts in common, such as Plex and Jellyfin, can't be compared, so there the plan only names both.
_Avoid_: Sync Plan, Mirror Plan
