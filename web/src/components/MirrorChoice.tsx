import { Alert, RadioGroup, RadioItem, Text } from "@reidmason/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useId } from "react";

import { type ListedMediaSource, type MirrorDirection, setMirrorDirection } from "@/api";
import { MirrorLibraryPicker } from "@/components/LibraryPicker";

const choices: { direction: MirrorDirection; label: string; description: string }[] = [
  { direction: "off", label: "Off", description: "Mirror doesn't read or change this server." },
  { direction: "both_ways", label: "Both ways", description: "What you watch or mark unwatched here is marked the same on other servers, and the other way round." },
  { direction: "copy_from", label: "Copy from only", description: "What you watch or mark unwatched here is marked the same on other servers. Mirror never changes this one." },
  { direction: "copy_to", label: "Copy to only", description: "What you watch or mark unwatched on other servers is marked the same here, even if you played it here since. What you watch only here stays here." },
];

export function MirrorChoice({ source }: { source: ListedMediaSource }) {
  const queryClient = useQueryClient();
  const labelId = useId();
  const warningId = useId();
  const mutationKey = ["mirror-direction", source.id];
  const save = useMutation({
    mutationKey,
    // Arrow keys save each choice they pass, so these must arrive in order.
    scope: { id: mutationKey.join(" ") },
    mutationFn: (direction: MirrorDirection) => setMirrorDirection(source.id, direction),
    onMutate: (direction) => {
      queryClient.setQueryData<ListedMediaSource[]>(["media-sources"], (list) =>
        list?.map((s) => (s.id === source.id ? { ...s, mirrorDirection: direction } : s)),
      );
    },
    onSettled: () => {
      if (queryClient.isMutating({ mutationKey }) === 1) return queryClient.invalidateQueries({ queryKey: ["media-sources"] });
    },
  });

  return (
    <div className="flex flex-col gap-3">
      <p id={labelId} className="text-sm text-muted-foreground">
        Mirror
      </p>
      <RadioGroup
        aria-labelledby={labelId}
        aria-describedby={warningId}
        value={source.mirrorDirection}
        onValueChange={(direction) => save.mutate(direction as MirrorDirection)}
      >
        {choices.map(({ direction, label, description }) => (
          <RadioItem key={direction} value={direction} label={label} description={description} />
        ))}
      </RadioGroup>
      <Text id={warningId} size="sm" tone="muted">
        Every server in Mirror should be signed in as the same person, or their watch histories will mix.
      </Text>
      {save.isError && <Alert variant="destructive">{save.error.message}</Alert>}
      {source.mirrorDirection !== "off" && !source.needsSignIn && <MirrorLibraryPicker mediaSourceId={source.id} />}
    </div>
  );
}
