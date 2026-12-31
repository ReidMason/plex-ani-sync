import { useMutation, useQueryClient } from "@tanstack/react-query";

import { type MediaSourceStatus, type Me, removeMediaSource } from "@/api";
import { AddServer } from "@/components/AddServer";
import { LibraryPicker } from "@/components/LibraryPicker";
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
              {s.needsSignIn && <Badge variant="warning">Needs sign-in</Badge>}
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
      {remove.isError && <Alert variant="destructive">{remove.error.message}</Alert>}
      <Card>
        <CardContent>
          <AddServer onAdded={onChanged} />
        </CardContent>
      </Card>
    </>
  );
}
