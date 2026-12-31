import { useId } from "react";

import type { MediaSource } from "@/api";
import { Badge, Heading, SegmentedControl } from "@reidmason/ui";

export type Kind = MediaSource["kind"];

export const kindNames: Record<Kind, string> = { plex: "Plex", jellyfin: "Jellyfin" };

export function MediaSourceKind({ kind }: { kind: Kind }) {
  return <Badge variant="neutral">{kindNames[kind]}</Badge>;
}

function JellyfinLogo() {
  const gradient = useId();
  return (
    <svg viewBox="0 0 24 24" className="size-6">
      <defs>
        <linearGradient id={gradient} x1="0" y1="0.4" x2="1" y2="1">
          <stop offset="0" stopColor="#aa5cc3" />
          <stop offset="1" stopColor="#00a4dc" />
        </linearGradient>
      </defs>
      <path
        fill={`url(#${gradient})`}
        d="M12 .002C8.826.002-1.398 18.537.16 21.666c1.56 3.129 22.14 3.094 23.682 0C25.384 18.573 15.177 0 12 0zm7.76 18.949c-1.008 2.028-14.493 2.05-15.514 0C3.224 16.9 9.92 4.755 12.003 4.755c2.081 0 8.77 12.166 7.759 14.196zM12 9.198c-1.054 0-4.446 6.15-3.93 7.189.518 1.04 7.348 1.027 7.86 0 .511-1.027-2.874-7.19-3.93-7.19z"
      />
    </svg>
  );
}

function PlexLogo() {
  return (
    <svg viewBox="0 0 24 24" className="size-6">
      <path fill="#e5a00d" d="M5 1h7l7 11-7 11H5l7-11z" />
    </svg>
  );
}

export function KindLogo({ kind }: { kind: Kind }) {
  return (
    <span aria-hidden className="flex size-11 shrink-0 items-center justify-center rounded-lg bg-background">
      {kind === "plex" ? <PlexLogo /> : <JellyfinLogo />}
    </span>
  );
}

export function MediaSourceHeading({ source }: { source: MediaSource }) {
  return (
    <div className="flex min-w-0 flex-1 items-center gap-3">
      <KindLogo kind={source.kind} />
      <div className="min-w-0">
        <Heading level={2}>{kindNames[source.kind]}</Heading>
        <p className="font-mono text-sm break-all text-muted-foreground">{source.url}</p>
      </div>
    </div>
  );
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
