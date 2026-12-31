import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";

import { type MediaSource, type Me, plexIsLinked } from "@/api";
import { AddJellyfinServer } from "@/components/AddJellyfinServer";
import { AddServer } from "@/components/AddServer";
import { LibraryPicker } from "@/components/LibraryPicker";
import { type Kind, KindLogo, MediaSourceHeading, kindNames } from "@/components/MediaSourceKind";
import { PlexSignIn } from "@/components/PlexSignIn";
import { StepCard, type StepCardProps } from "@/components/StepCard";
import { refreshAll } from "@/refresh";
import { Button, Skeleton } from "@reidmason/ui";

function Step(props: Omit<StepCardProps, "progressLabel" | "stepCount">) {
  return (
    <div className="flex justify-center md:pt-6">
      <StepCard progressLabel="Adding a server" stepCount={3} {...props} />
    </div>
  );
}

const kindDescriptions: Record<Kind, string> = {
  plex: "Sign in with your Plex account, then pick from its servers.",
  jellyfin: "Enter your server's address, then approve a code or use your password.",
};

export function ChooseKind() {
  return (
    <Step
      step={1}
      title="Add a server"
      description="Which kind of server is it?"
      footer={
        <Button variant="ghost" asChild>
          <Link to="/media-sources">Cancel</Link>
        </Button>
      }
    >
      <ul className="flex flex-col gap-3">
        {(["plex", "jellyfin"] as const).map((kind) => (
          <li key={kind}>
            <Link
              to="/media-sources/add"
              search={{ kind }}
              aria-label={kindNames[kind]}
              aria-describedby={`${kind}-description`}
              className="flex items-center gap-4 rounded-lg border p-4 outline-none transition-colors hover:border-primary hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring"
            >
              <KindLogo kind={kind} />
              <span className="flex flex-col">
                <span className="font-medium">{kindNames[kind]}</span>
                <span id={`${kind}-description`} className="text-sm text-muted-foreground">
                  {kindDescriptions[kind]}
                </span>
              </span>
            </Link>
          </li>
        ))}
      </ul>
    </Step>
  );
}

function connectStep(kind: Kind, plexLinked: boolean): { title: string; description: string } {
  if (kind === "jellyfin") return { title: "Connect to Jellyfin", description: "Enter your server's address, then sign in." };
  if (!plexLinked) return { title: "Sign in to Plex", description: "Your Plex account lists the servers you can add." };
  return { title: "Choose your Plex servers", description: "Tick each server you want to read your watch history from." };
}

export function ConnectServer({ kind, me, sources }: { kind: Kind; me: Me; sources: MediaSource[] }) {
  const queryClient = useQueryClient();
  const [existingIds] = useState(() => sources.map((s) => s.id));
  const [connected, setConnected] = useState(false);
  const added = sources.filter((s) => s.kind === kind && !existingIds.includes(s.id));
  const refresh = () => refreshAll(queryClient);
  const plexLinked = plexIsLinked(me);

  if (connected) return <ChooseLibraries added={added} />;

  let form: ReactNode;
  if (kind === "jellyfin") {
    form = (
      <AddJellyfinServer
        onAdded={() => {
          setConnected(true);
          refresh();
        }}
      />
    );
  } else {
    form = plexLinked ? <AddServer onAdded={refresh} /> : <PlexSignIn onLinked={refresh} />;
  }

  return (
    <Step
      step={2}
      {...connectStep(kind, plexLinked)}
      footer={
        <>
          <Button variant="ghost" asChild>
            <Link to="/media-sources/add">Back</Link>
          </Button>
          {kind === "plex" && plexLinked && (
            <Button disabled={added.length === 0} onClick={() => setConnected(true)}>
              Continue
            </Button>
          )}
        </>
      }
    >
      {form}
    </Step>
  );
}

function ChooseLibraries({ added }: { added: MediaSource[] }) {
  return (
    <Step
      step={3}
      title="Choose your anime libraries"
      description="Every show in the libraries you pick is synced as anime."
      footer={
        <>
          <span />
          <Button asChild>
            <Link to="/media-sources">Done</Link>
          </Button>
        </>
      }
    >
      {added.length === 0 && <Skeleton className="h-24 w-full" />}
      {added.map((s) => (
        <div key={s.id} className="flex flex-col gap-4">
          <MediaSourceHeading source={s} />
          <LibraryPicker mediaSourceId={s.id} />
        </div>
      ))}
    </Step>
  );
}
