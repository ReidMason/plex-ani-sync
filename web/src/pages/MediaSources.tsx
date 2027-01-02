import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";

import { type ListedMediaSource, type Me, plexInUse, removeMediaSource } from "@/api";
import { JellyfinSignInAgain } from "@/components/JellyfinSignInAgain";
import { LibraryPicker } from "@/components/LibraryPicker";
import { MediaSourceHeading, kindNames } from "@/components/MediaSourceKind";
import { MirrorChoice } from "@/components/MirrorChoice";
import { ReSignInBanner } from "@/components/ReSignInBanner";
import { WebhookSetup } from "@/components/WebhookSetup";
import { refreshAll } from "@/refresh";
import { Alert, Badge, Button, Card, CardContent, ConfirmDialog, DialogTrigger, EmptyState, PageHeader } from "@reidmason/ui";

function AddServerLink() {
  return (
    <Button asChild>
      <Link to="/media-sources/add">Add a server</Link>
    </Button>
  );
}

export function MediaSources({ me, sources }: { me: Me; sources: ListedMediaSource[] }) {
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
        <ul className="grid gap-4 lg:grid-cols-2">
          {sources.map((s) => (
            <ServerCard
              key={s.id}
              source={s}
              removing={remove.isPending}
              // the failure is shown on the page; confirming must not throw
              onRemove={() => remove.mutateAsync(s.id).catch(() => {})}
            />
          ))}
        </ul>
      )}
    </>
  );
}

function ServerCard({ source, removing, onRemove }: { source: ListedMediaSource; removing: boolean; onRemove: () => Promise<void> }) {
  return (
    <Card asChild>
      <li>
        <CardContent className="flex h-full flex-col gap-6">
          <MediaSourceHeading source={source} />
          {source.kind === "jellyfin" && source.needsSignIn ? (
            <JellyfinSignInAgain mediaSourceId={source.id} />
          ) : (
            <LibraryPicker mediaSourceId={source.id} />
          )}
          <MirrorChoice source={source} />
          <WebhookSetup source={source} />
          <div className="mt-auto flex items-center justify-between gap-3 border-t pt-4">
            {source.needsSignIn ? (
              <Badge variant="warning">Needs sign-in</Badge>
            ) : (
              <Badge variant="success" dot>
                Connected
              </Badge>
            )}
            <RemoveServer source={source} disabled={removing} onRemove={onRemove} />
          </div>
        </CardContent>
      </li>
    </Card>
  );
}

function RemoveServer({ source, disabled, onRemove }: { source: ListedMediaSource; disabled: boolean; onRemove: () => Promise<void> }) {
  return (
    <ConfirmDialog
      tone="destructive"
      title={`Remove this ${kindNames[source.kind]} server?`}
      description={
        <>
          <span className="font-mono break-all">{source.url}</span> will stop syncing, and its library choices will be lost. Your AniList list and
          Backups stay as they are.
        </>
      }
      confirmLabel="Remove server"
      onConfirm={onRemove}
      trigger={
        <DialogTrigger asChild>
          <Button
            variant="outline"
            size="sm"
            className="border-destructive/40 bg-destructive/10 text-[color-mix(in_oklab,var(--destructive)_55%,var(--foreground))] hover:border-destructive/60 hover:bg-destructive/20"
            disabled={disabled}
          >
            Remove
          </Button>
        </DialogTrigger>
      }
    />
  );
}
