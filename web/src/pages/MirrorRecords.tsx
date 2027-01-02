import { type MirrorRecord, useMirrorRecords } from "@/api";
import { MediaSourceKind } from "@/components/MediaSourceKind";
import { type RecordColumn, RecordTable } from "@/components/RecordTable";
import { Time } from "@/components/Time";
import { Place } from "@/components/Place";
import { Badge, Text } from "@reidmason/ui";

const outcomes = {
  succeeded: { label: "Succeeded", variant: "success" },
  failed: { label: "Failed", variant: "destructive" },
  unconfirmed: { label: "Unconfirmed", variant: "warning" },
} as const;

const triggers = { manual: "Manual", scheduled: "Scheduled", webhook: "Webhook" };

const compareEpisodes = (a: MirrorRecord, b: MirrorRecord) =>
  a.episode.season - b.episode.season || (a.episode.number ?? Infinity) - (b.episode.number ?? Infinity) || 0;

const columns: RecordColumn<MirrorRecord>[] = [
  {
    label: "When",
    compare: (a, b) => a.id - b.id,
    cell: (r) => <Time value={r.attemptedAt} />,
    className: "whitespace-nowrap",
  },
  {
    label: "Show",
    compare: (a, b) => a.showTitle.localeCompare(b.showTitle) || compareEpisodes(a, b),
    cell: (r) => (
      <>
        <span className="font-medium">{r.showTitle}</span>
        <Text as="span" tone="muted">
          {" "}
          · {r.writtenBy === "restore" ? "Restore" : triggers[r.trigger]}
          {r.markedAs === "unwatched" && " · Marked as unwatched"}
        </Text>
      </>
    ),
  },
  {
    label: "Episode",
    compare: compareEpisodes,
    cell: (r) => <Place episode={r.episode} />,
  },
  {
    label: "Server",
    compare: (a, b) => a.mediaSource.url.localeCompare(b.mediaSource.url),
    cell: ({ mediaSource }) => (
      <div className="flex flex-col items-start gap-1">
        <MediaSourceKind kind={mediaSource.kind} />
        <span className="min-w-48 font-mono text-sm break-all">{mediaSource.url}</span>
      </div>
    ),
  },
  {
    label: "Outcome",
    compare: (a, b) => outcomes[a.outcome].label.localeCompare(outcomes[b.outcome].label),
    cell: ({ outcome, failure }) => (
      <div className="flex flex-col items-start gap-1">
        <Badge variant={outcomes[outcome].variant}>{outcomes[outcome].label}</Badge>
        {failure && (
          <Text as="span" size="sm" tone="muted" className="min-w-48">
            {failure}
          </Text>
        )}
      </div>
    ),
  },
];

export function MirrorRecords() {
  return (
    <RecordTable
      name="Media server changes"
      records={useMirrorRecords()}
      columns={columns}
      empty="No episodes have been marked on your media servers yet."
      loadError="Could not load the media server changes"
    />
  );
}
