import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";

import { type MediaSource, type Me, plexIsLinked } from "@/api";
import { AddJellyfinServer } from "@/components/AddJellyfinServer";
import { AddServer } from "@/components/AddServer";
import { KindChoices, connectStep } from "@/components/KindChoices";
import { LibraryPicker } from "@/components/LibraryPicker";
import { type Kind, MediaSourceHeading } from "@/components/MediaSourceKind";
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
      <KindChoices to="/media-sources/add" />
    </Step>
  );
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
