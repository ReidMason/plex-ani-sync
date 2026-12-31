import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { type MediaSource, type MediaSourceStatus, type Me, removeMediaSource } from "@/api";
import { AddJellyfinServer } from "@/components/AddJellyfinServer";
import { AddServer } from "@/components/AddServer";
import { JellyfinSignInAgain } from "@/components/JellyfinSignInAgain";
import { LibraryPicker } from "@/components/LibraryPicker";
import { MediaSourceKind } from "@/components/MediaSourceKind";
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
  SegmentedControl,
  StatusDot,
} from "@reidmason/ui";
import { refreshAll } from "@/refresh";

export function MediaSources({ me, sources }: { me: Me; sources: MediaSourceStatus[] }) {
  const queryClient = useQueryClient();
  const onChanged = () => refreshAll(queryClient);
  const [kindToAdd, setKindToAdd] = useState<MediaSource["kind"]>(me.plex ? "plex" : "jellyfin");
  const remove = useMutation({
    mutationFn: removeMediaSource,
    onSuccess: onChanged,
  });

  return (
    <>
      <PageHeader title="Media sources" description="Servers your watch history is read from." />
      <ReSignInBanner me={me} />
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
      <Card>
        <CardContent className="flex flex-col gap-6">
          <SegmentedControl
            aria-label="Kind of server to add"
            className="self-start"
            options={[
              { value: "plex", label: "Plex" },
              { value: "jellyfin", label: "Jellyfin" },
            ]}
            value={kindToAdd}
            onValueChange={(kind) => setKindToAdd(kind as MediaSource["kind"])}
          />
          {kindToAdd === "plex" ? <AddServer onAdded={onChanged} /> : <AddJellyfinServer onAdded={onChanged} />}
        </CardContent>
      </Card>
    </>
  );
}
