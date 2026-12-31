import { Alert, Chip, ChipGroup, Skeleton, SwapFade, Text } from "@reidmason/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";

import { type Library, setAnimeLibraries, useLibraries } from "@/api";

const titleOf = (library: Library) => library.title || "Unnamed library";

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

  const chosen = libraries.data.filter((l) => l.selected);

  return (
    <SwapFade swapKey="ready">
      <fieldset className="flex flex-col gap-3">
        <legend className="mb-2 text-sm text-muted-foreground">Libraries that contain anime</legend>
        <ChipGroup
          type="multiple"
          className="flex flex-wrap gap-2"
          value={chosen.map((l) => l.key)}
          onValueChange={(keys) => save.mutate(libraries.data.filter((l) => keys.includes(l.key)).map((l) => l.key))}
        >
          {libraries.data.map((l) => (
            <Chip key={l.key} value={l.key}>
              {titleOf(l)}
            </Chip>
          ))}
        </ChipGroup>
        {chosen.length === 0 && (
          <Text size="sm" tone="muted">
            Nothing syncs from this server until you pick a library.
          </Text>
        )}
        {chosen
          .filter((l) => l.missing)
          .map((l) => (
            <Alert key={l.key} variant="warning">
              {titleOf(l)} is no longer on the server, or you can't access it any more. Its shows aren't being synced. Deselect it if you don't need it.
            </Alert>
          ))}
        {save.isError && <Alert variant="destructive">{save.error.message}</Alert>}
      </fieldset>
    </SwapFade>
  );
}
