import { useMutation, useQueryClient } from "@tanstack/react-query";

import { type MediaSource, type Me, removeMediaSource } from "@/api";
import { AddServer } from "@/components/AddServer";
import { LibraryPicker } from "@/components/LibraryPicker";
import { ReSignInBanner } from "@/components/ReSignInBanner";
import { Alert, Button, Card, List, ListItem, ListItemBody, ListItemLeading, ListItemTrailing, PageHeader, StatusDot } from "@reidmason/ui";
import { refreshAll } from "@/refresh";

export function MediaSources({ me, sources }: { me: Me; sources: MediaSource[] }) {
  const queryClient = useQueryClient();
  const onChanged = () => refreshAll(queryClient);
  const remove = useMutation({ mutationFn: removeMediaSource, onSuccess: onChanged });

  return (
    <>
      <PageHeader title="Media sources" description="Servers your watch history is read from." />
      <ReSignInBanner me={me} />
      <List empty="No media sources yet.">
        {sources.map((s) => (
          <ListItem key={s.id} className="flex-wrap">
            <ListItemLeading>
              <StatusDot
                variant={me.plex?.needsReSignIn ? "warning" : "success"}
                role="img"
                aria-label={me.plex?.needsReSignIn ? "Needs sign-in" : "Connected"}
              />
            </ListItemLeading>
            <ListItemBody className="truncate font-mono text-sm">{s.url}</ListItemBody>
            <ListItemTrailing>
              <Button variant="outline" size="sm" disabled={remove.isPending} onClick={() => remove.mutate(s.id)}>
                Remove
              </Button>
            </ListItemTrailing>
            <div className="basis-full pl-5">
              <LibraryPicker mediaSourceId={s.id} />
            </div>
          </ListItem>
        ))}
      </List>
      {remove.isError && <Alert variant="destructive" className="mt-2">{remove.error.message}</Alert>}
      <Card className="mt-6 p-5">
        <AddServer onAdded={onChanged} />
      </Card>
    </>
  );
}
