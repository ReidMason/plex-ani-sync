import { Alert, Checkbox, Skeleton, SwapFade, Text } from "@reidmason/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";

import { type Library, setAnimeLibraries, useLibraries } from "@/api";

export function LibraryPicker({ mediaSourceId }: { mediaSourceId: number }) {
  const queryClient = useQueryClient();
  const libraries = useLibraries(mediaSourceId);
  const save = useMutation({
    mutationFn: (keys: string[]) => setAnimeLibraries(mediaSourceId, keys),
    onMutate: (keys) => {
      queryClient.setQueryData<Library[]>(["libraries", mediaSourceId], (list) => list?.map((l) => ({ ...l, selected: keys.includes(l.key) })));
    },
    onSuccess: () => queryClient.removeQueries({ queryKey: ["anime"] }),
    onSettled: () => queryClient.invalidateQueries({ queryKey: ["libraries", mediaSourceId] }),
  });

  if (libraries.isPending)
    return (
      <div className="flex flex-col gap-2">
        <p className="mb-1 text-sm text-muted-foreground">Libraries that contain anime</p>
        <div role="status" aria-label="Loading libraries" className="flex flex-col gap-2">
          <Skeleton className="h-6 w-40" />
          <Skeleton className="h-6 w-32" />
        </div>
      </div>
    );
  if (libraries.isError) return <Alert variant="destructive">{libraries.error.message}</Alert>;
  if (libraries.data.length === 0)
    return (
      <Text size="sm" tone="muted">
        No show libraries on this server.
      </Text>
    );

  const toggle = (key: string, checked: boolean) => {
    const keys = libraries.data.filter((l) => (l.key === key ? checked : l.selected)).map((l) => l.key);
    save.mutate(keys);
  };

  return (
    <SwapFade swapKey="ready">
    <fieldset className="flex flex-col gap-2">
      <legend className="mb-1 text-sm text-muted-foreground">Libraries that contain anime</legend>
      {libraries.data.map((l) => (
        <div key={l.key} className="flex flex-col gap-2">
          <Checkbox label={l.title || "Unnamed library"} checked={l.selected} onCheckedChange={(checked) => toggle(l.key, checked === true)} />
          {l.missing && l.selected && (
            <Alert variant="warning">
              This library is no longer on the server, or you can't access it any more. Its shows aren't being synced. Untick it if you don't need it.
            </Alert>
          )}
        </div>
      ))}
      {save.isError && <Alert variant="destructive">{save.error.message}</Alert>}
    </fieldset>
    </SwapFade>
  );
}
