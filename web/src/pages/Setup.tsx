import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";

import { type MediaSource, type Me, plexInUse, useAniListStatus, useDiscoveredServers, useMediaSources } from "@/api";
import { AddJellyfinServer } from "@/components/AddJellyfinServer";
import { AddServer } from "@/components/AddServer";
import { AniListLink } from "@/components/AniListLink";
import { Brand } from "@/components/Brand";
import { KindChoices, connectStep } from "@/components/KindChoices";
import { LibraryPicker } from "@/components/LibraryPicker";
import { type Kind, MediaSourceKind } from "@/components/MediaSourceKind";
import { PlexSignIn } from "@/components/PlexSignIn";
import { ReSignInBanner } from "@/components/ReSignInBanner";
import { StepCard, type StepCardProps } from "@/components/StepCard";
import { Button, List, ListItem, ListItemBody, ListItemLeading, ListItemTrailing, StatusDot } from "@reidmason/ui";
import { refreshAll } from "@/refresh";

function SetupFrame(props: Omit<StepCardProps, "progressLabel" | "stepCount">) {
  return (
    <main className="flex min-h-screen flex-col items-center justify-center gap-8 p-6">
      <Brand />
      <StepCard progressLabel="Setup progress" stepCount={3} {...props} />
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

export function SetupChooseKind() {
  const hasExistingSetup = (useMediaSources(false).data?.length ?? 0) > 0;
  return (
    <SetupFrame
      step={1}
      title="Connect a media server"
      description="Plex Ani Sync reads your watch history from Plex or Jellyfin. You can add the other later."
      footer={hasExistingSetup ? <BackButton to="/media-sources">Cancel</BackButton> : <span />}
    >
      <KindChoices to="/setup/connect" />
    </SetupFrame>
  );
}

export function SetupConnect({ kind }: { kind: Kind }) {
  const queryClient = useQueryClient();
  const onConnected = () => refreshAll(queryClient);
  return (
    <SetupFrame step={1} {...connectStep(kind, false)} footer={<BackButton to="/setup/connect" />}>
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
