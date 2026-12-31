import { Alert, Chip, ChipGroup, Skeleton, SwapFade, Text } from "@reidmason/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";

import { type Library, setAnimeLibraries, setMirrorLibraries, useLibraries } from "@/api";

const titleOf = (library: Library) => library.title || "Unnamed library";

const purposes = {
  sync: {
    legend: "Anime libraries to sync to AniList",
    chosenAs: "selected",
    save: setAnimeLibraries,
    noneChosen: "Nothing syncs from this server until you pick a library.",
    outcome: "synced",
  },
  mirror: {
    legend: "Libraries to mirror",
    chosenAs: "mirrored",
    save: setMirrorLibraries,
    noneChosen: "Nothing is mirrored on this server until you pick a library.",
    outcome: "mirrored",
  },
} as const;

export function LibraryPicker({ mediaSourceId }: { mediaSourceId: number }) {
  const libraries = useLibraries(mediaSourceId);
  if (libraries.isPending)
    return (
      <div className="flex flex-col gap-2">
        <p className="mb-1 text-sm text-muted-foreground">{purposes.sync.legend}</p>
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

  return (
    <SwapFade swapKey="ready">
      <LibraryChoice mediaSourceId={mediaSourceId} libraries={libraries.data} purpose="sync" />
    </SwapFade>
  );
}

/** Shows nothing until the Libraries are loaded, because LibraryPicker beside it says why. */
export function MirrorLibraryPicker({ mediaSourceId }: { mediaSourceId: number }) {
  const { data } = useLibraries(mediaSourceId);
  return data && data.length > 0 ? <LibraryChoice mediaSourceId={mediaSourceId} libraries={data} purpose="mirror" /> : null;
}

function LibraryChoice({ mediaSourceId, libraries, purpose }: { mediaSourceId: number; libraries: Library[]; purpose: keyof typeof purposes }) {
  const queryClient = useQueryClient();
  const { legend, chosenAs, save: saveKeys, noneChosen, outcome } = purposes[purpose];
  const save = useMutation({
    mutationFn: (keys: string[]) => saveKeys(mediaSourceId, keys),
    onMutate: (keys) => {
      queryClient.setQueryData<Library[]>(["libraries", mediaSourceId], (list) => list?.map((l) => ({ ...l, [chosenAs]: keys.includes(l.key) })));
    },
    onSuccess: () => {
      if (purpose === "sync") queryClient.removeQueries({ queryKey: ["anime"] });
    },
    onSettled: () => queryClient.invalidateQueries({ queryKey: ["libraries", mediaSourceId] }),
  });
  const offered = libraries.filter((l) => l[chosenAs] || !l.missing);
  const chosen = offered.filter((l) => l[chosenAs]);

  return (
    <fieldset className="flex flex-col gap-3">
      <legend className="mb-2 text-sm text-muted-foreground">{legend}</legend>
      <ChipGroup
        type="multiple"
        className="flex flex-wrap gap-2"
        value={chosen.map((l) => l.key)}
        onValueChange={(keys) => save.mutate(offered.filter((l) => keys.includes(l.key)).map((l) => l.key))}
      >
        {offered.map((l) => (
          <Chip key={l.key} value={l.key}>
            {titleOf(l)}
          </Chip>
        ))}
      </ChipGroup>
      {chosen.length === 0 && (
        <Text size="sm" tone="muted">
          {noneChosen}
        </Text>
      )}
      {chosen
        .filter((l) => l.missing)
        .map((l) => (
          <Alert key={l.key} variant="warning">
            {titleOf(l)} is no longer on the server, or you can't access it any more. Its shows aren't being {outcome}. Deselect it if you don't need it.
          </Alert>
        ))}
      {save.isError && <Alert variant="destructive">{save.error.message}</Alert>}
    </fieldset>
  );
}
