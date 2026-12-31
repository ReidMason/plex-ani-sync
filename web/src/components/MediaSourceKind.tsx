import type { MediaSource } from "@/api";
import { Badge } from "@reidmason/ui";

const kindNames: Record<MediaSource["kind"], string> = { plex: "Plex", jellyfin: "Jellyfin" };

export function MediaSourceKind({ kind }: { kind: MediaSource["kind"] }) {
  return <Badge variant="neutral">{kindNames[kind]}</Badge>;
}
