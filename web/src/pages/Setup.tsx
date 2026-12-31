import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";

import { type MediaSource, type Me, plexInUse, useAniListStatus, useDiscoveredServers, useMediaSources } from "@/api";
import { AddJellyfinServer } from "@/components/AddJellyfinServer";
import { AddServer } from "@/components/AddServer";
import { AniListLink } from "@/components/AniListLink";
import { Brand } from "@/components/Brand";
import { LibraryPicker } from "@/components/LibraryPicker";
import { MediaSourceKind, MediaSourceKindPicker } from "@/components/MediaSourceKind";
import { PlexSignIn } from "@/components/PlexSignIn";
import { ReSignInBanner } from "@/components/ReSignInBanner";
import { Button, Card, CardContent, Heading, List, ListItem, ListItemBody, ListItemLeading, ListItemTrailing, Separator, StatusDot, Text } from "@reidmason/ui";
import { refreshAll } from "@/refresh";

const stepCount = 3;

function Progress({ current }: { current: number }) {
  return (
    <ol className="flex gap-1.5" aria-label="Setup progress">
      {Array.from({ length: stepCount }, (_, i) => (
        <li
          key={i}
          aria-current={i + 1 === current ? "step" : undefined}
          className={`h-1 flex-1 rounded-full ${i + 1 <= current ? "bg-primary" : "bg-border"}`}
        />
      ))}
    </ol>
  );
}

function SetupFrame({
  step,
  title,
  description,
  footer,
  children,
}: {
  step: number;
  title: string;
  description: string;
  footer: ReactNode;
  children: ReactNode;
}) {
  return (
    <main className="flex min-h-screen flex-col items-center justify-center gap-8 p-6">
      <Brand />
      <Card className="w-full max-w-lg">
        <CardContent className="flex flex-col gap-6">
          <Progress current={step} />
          <div className="flex flex-col gap-1">
            <Text size="sm" tone="muted">
              Step {step} of {stepCount}
            </Text>
            <Heading level={1}>{title}</Heading>
            <Text tone="muted">{description}</Text>
          </div>
          {children}
          <Separator />
          <div className="flex items-center justify-between gap-3">{footer}</div>
        </CardContent>
      </Card>
    </main>
  );
}

function BackButton({ to, children = "Back" }: { to: string; children?: string }) {
  const navigate = useNavigate();
  return (
    <Button variant="ghost" onClick={() => void navigate({ to })}>
      {children}
    </Button>
  );
}

export function SetupConnect() {
  const queryClient = useQueryClient();
  const [kind, setKind] = useState<MediaSource["kind"]>("plex");
  const onConnected = () => refreshAll(queryClient);
  const hasExistingSetup = (useMediaSources(false).data?.length ?? 0) > 0;
  return (
    <SetupFrame
      step={1}
      title="Connect a media server"
      description="Plex Ani Sync reads your watch history from Plex or Jellyfin. You can add the other later."
      footer={hasExistingSetup ? <BackButton to="/media-sources">Cancel</BackButton> : <span />}
    >
      <MediaSourceKindPicker value={kind} onChange={setKind} />
      {kind === "plex" ? <PlexSignIn onLinked={onConnected} /> : <AddJellyfinServer onAdded={onConnected} />}
    </SetupFrame>
  );
}

export function SetupServers({ sources }: { sources: MediaSource[] }) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const discovered = useDiscoveredServers().data ?? [];
  const addedByAddress = sources.filter((s) => !discovered.some((d) => d.mediaSourceId === s.id));
  return (
    <SetupFrame
      step={2}
      title="Choose your server"
      description="Select the Plex server your watch history is read from."
      footer={
        <>
          <BackButton to={sources.length === 0 ? "/media-sources" : "/"} />
          <Button disabled={sources.length === 0} onClick={() => void navigate({ to: "/setup/anilist" })}>
            Continue
          </Button>
        </>
      }
    >
      {addedByAddress.length > 0 && (
        <List>
          {addedByAddress.map((s) => (
            <ListItem key={s.id}>
              <ListItemLeading>
                <StatusDot variant="success" role="img" aria-label="Connected" />
              </ListItemLeading>
              <ListItemBody className="font-mono text-sm break-all">{s.url}</ListItemBody>
              <ListItemTrailing>
                <MediaSourceKind kind={s.kind} />
              </ListItemTrailing>
            </ListItem>
          ))}
        </List>
      )}
      <AddServer onAdded={() => refreshAll(queryClient)} />
    </SetupFrame>
  );
}

export function SetupAnimeLibraries({ me, sources }: { me: Me; sources: MediaSource[] }) {
  const navigate = useNavigate();
  return (
    <SetupFrame
      step={2}
      title="Choose your anime libraries"
      description="Every show in the libraries you pick is synced as anime."
      footer={
        <>
          <BackButton to="/" />
          <Button onClick={() => void navigate({ to: "/setup/anilist" })}>Continue</Button>
        </>
      }
    >
      <ReSignInBanner plex={plexInUse(me, sources)} />
      <List>
        {sources
          .filter((s) => s.kind === "jellyfin")
          .map((s) => (
            <ListItem key={s.id} className="flex-wrap">
              <ListItemBody className="font-mono text-sm break-all">{s.url}</ListItemBody>
              <ListItemTrailing>
                <MediaSourceKind kind={s.kind} />
              </ListItemTrailing>
              <div className="basis-full">
                <LibraryPicker mediaSourceId={s.id} />
              </div>
            </ListItem>
          ))}
      </List>
    </SetupFrame>
  );
}

export function SetupAniList() {
  const navigate = useNavigate();
  const linked = useAniListStatus().data?.username;
  return (
    <SetupFrame
      step={3}
      title="Link AniList"
      description="Enter your AniList username. Your anime list must be public."
      footer={
        <>
          <BackButton to="/setup/servers" />
          <div className="flex items-center gap-2">
            <Button variant="ghost" className="text-muted-foreground" onClick={() => void navigate({ to: "/" })}>
              Skip for now
            </Button>
            <Button disabled={!linked} onClick={() => void navigate({ to: "/" })}>
              Finish
            </Button>
          </div>
        </>
      }
    >
      <AniListLink returnTo="setup" guided />
    </SetupFrame>
  );
}
