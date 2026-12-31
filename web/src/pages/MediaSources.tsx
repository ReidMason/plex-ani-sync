import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { type MediaSource, type MediaSourceStatus, type Me, plexInUse, removeMediaSource } from "@/api";
import { AddJellyfinServer } from "@/components/AddJellyfinServer";
import { AddServer } from "@/components/AddServer";
import { JellyfinSignInAgain } from "@/components/JellyfinSignInAgain";
import { LibraryPicker } from "@/components/LibraryPicker";
import { MediaSourceKind, MediaSourceKindPicker } from "@/components/MediaSourceKind";
import { PlexSignIn } from "@/components/PlexSignIn";
import { ReSignInBanner } from "@/components/ReSignInBanner";
import {
  Alert,
  Badge,
  Button,
  Card,
  CardContent,
  List,
  ListItem,
  ListItemBody,
  ListItemLeading,
  ListItemTrailing,
  PageHeader,
  StatusDot,
} from "@reidmason/ui";
import { refreshAll } from "@/refresh";

export function MediaSources({ me, sources }: { me: Me; sources: MediaSourceStatus[] }) {
  const queryClient = useQueryClient();
  const onChanged = () => refreshAll(queryClient);
  const plex = plexInUse(me, sources);
  const [kindToAdd, setKindToAdd] = useState<MediaSource["kind"]>(plex ? "plex" : "jellyfin");
  const [adding, setAdding] = useState(sources.length === 0);
  const formOpen = adding || sources.length === 0;
  const remove = useMutation({
    mutationFn: removeMediaSource,
    onSuccess: onChanged,
  });

  return (
    <>
      <PageHeader title="Media sources" description="Servers your watch history is read from." />
      <ReSignInBanner plex={plex} />
      <List empty="No media sources yet.">
        {sources.map((s) => (
          <ListItem key={s.id} className="flex-wrap">
            <ListItemLeading>
              {s.needsSignIn ? <StatusDot variant="warning" aria-hidden /> : <StatusDot variant="success" role="img" aria-label="Connected" />}
            </ListItemLeading>
            <ListItemBody className="min-w-44 font-mono text-sm break-all">{s.url}</ListItemBody>
            <ListItemTrailing>
              <MediaSourceKind kind={s.kind} />
              {s.needsSignIn && <Badge variant="warning">Needs sign-in</Badge>}
              <Button variant="outline" size="sm" disabled={remove.isPending} onClick={() => remove.mutate(s.id)}>
                Remove
              </Button>
            </ListItemTrailing>
            <div className="basis-full pl-5">
              {s.kind === "jellyfin" && s.needsSignIn ? <JellyfinSignInAgain mediaSourceId={s.id} /> : <LibraryPicker mediaSourceId={s.id} />}
            </div>
          </ListItem>
        ))}
      </List>
      {remove.isError && <Alert variant="destructive">{remove.error.message}</Alert>}
      {sources.length > 0 && (
        <Button variant="outline" className="self-start" aria-expanded={formOpen} onClick={() => setAdding(!adding)}>
          {formOpen ? "Close" : "Add a server"}
        </Button>
      )}
      {formOpen && (
        <Card>
          <CardContent className="flex flex-col gap-6">
            <MediaSourceKindPicker value={kindToAdd} onChange={setKindToAdd} />
            {kindToAdd === "jellyfin" && (
              <AddJellyfinServer
                onAdded={() => {
                  setAdding(false);
                  onChanged();
                }}
              />
            )}
            {kindToAdd === "plex" && (plex ? <AddServer onAdded={onChanged} /> : <PlexSignIn onLinked={onChanged} />)}
          </CardContent>
        </Card>
      )}
    </>
  );
}
