import type { MediaSource } from "@/api";
import { Badge, SegmentedControl } from "@reidmason/ui";

type Kind = MediaSource["kind"];

const kindNames: Record<Kind, string> = { plex: "Plex", jellyfin: "Jellyfin" };

export function MediaSourceKind({ kind }: { kind: Kind }) {
  return <Badge variant="neutral">{kindNames[kind]}</Badge>;
}

export function MediaSourceKindPicker({ value, onChange }: { value: Kind; onChange: (kind: Kind) => void }) {
  return (
    <SegmentedControl
      aria-label="Kind of server to add"
      className="self-start"
      options={[
        { value: "plex", label: kindNames.plex },
        { value: "jellyfin", label: kindNames.jellyfin },
      ]}
      value={value}
      onValueChange={(kind) => onChange(kind as Kind)}
    />
  );
}
