import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";

import { type MediaSourceStatus, type Me, plexInUse, removeMediaSource } from "@/api";
import { JellyfinSignInAgain } from "@/components/JellyfinSignInAgain";
import { LibraryPicker } from "@/components/LibraryPicker";
import { MediaSourceHeading } from "@/components/MediaSourceKind";
import { ReSignInBanner } from "@/components/ReSignInBanner";
import { refreshAll } from "@/refresh";
import { Alert, Badge, Button, Card, CardContent, EmptyState, PageHeader } from "@reidmason/ui";

function AddServerLink() {
  return (
    <Button asChild>
      <Link to="/media-sources/add">Add a server</Link>
    </Button>
  );
}

export function MediaSources({ me, sources }: { me: Me; sources: MediaSourceStatus[] }) {
  const queryClient = useQueryClient();
  const remove = useMutation({
    mutationFn: removeMediaSource,
    onSuccess: () => refreshAll(queryClient),
  });
  const empty = sources.length === 0;

  return (
    <>
      <PageHeader title="Media sources" description="Servers your watch history is read from." actions={!empty && <AddServerLink />} />
      <ReSignInBanner plex={plexInUse(me, sources)} />
      {remove.isError && <Alert variant="destructive">{remove.error.message}</Alert>}
      {empty ? (
        <EmptyState
          headingLevel={2}
          title="No media sources yet."
          description="Add your Plex or Jellyfin server to start syncing what you watch."
          action={<AddServerLink />}
        />
      ) : (
        <ul className="grid items-start gap-4 lg:grid-cols-2">
          {sources.map((s) => (
            <ServerCard key={s.id} source={s} removing={remove.isPending} onRemove={() => remove.mutate(s.id)} />
          ))}
        </ul>
      )}
    </>
  );
}

function ServerCard({ source, removing, onRemove }: { source: MediaSourceStatus; removing: boolean; onRemove: () => void }) {
  return (
    <Card asChild>
      <li>
        <CardContent className="flex flex-col gap-5">
          <MediaSourceHeading source={source} />
          <div className="flex items-center justify-between gap-3">
            {source.needsSignIn ? (
              <Badge variant="warning">Needs sign-in</Badge>
            ) : (
              <Badge variant="success" dot>
                Connected
              </Badge>
            )}
            <Button variant="ghost" size="sm" className="text-muted-foreground" disabled={removing} onClick={onRemove}>
              Remove
            </Button>
          </div>
          {source.kind === "jellyfin" && source.needsSignIn ? (
            <JellyfinSignInAgain mediaSourceId={source.id} />
          ) : (
            <LibraryPicker mediaSourceId={source.id} />
          )}
        </CardContent>
      </li>
    </Card>
  );
}
