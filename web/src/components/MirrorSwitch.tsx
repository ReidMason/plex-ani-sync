import { Alert, Text, Toggle } from "@reidmason/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useId } from "react";

import { type ListedMediaSource, setIncludedInMirror } from "@/api";
import { MirrorLibraryPicker } from "@/components/LibraryPicker";

export function MirrorSwitch({ source }: { source: ListedMediaSource }) {
  const queryClient = useQueryClient();
  const warningId = useId();
  const save = useMutation({
    mutationFn: (included: boolean) => setIncludedInMirror(source.id, included),
    onMutate: (included) => {
      queryClient.setQueryData<ListedMediaSource[]>(["media-sources"], (list) =>
        list?.map((s) => (s.id === source.id ? { ...s, includedInMirror: included } : s)),
      );
    },
    onSettled: () => queryClient.invalidateQueries({ queryKey: ["media-sources"] }),
  });

  return (
    <div className="flex flex-col gap-2">
      <label className="flex w-fit cursor-pointer items-center gap-3 text-sm">
        <Toggle checked={source.includedInMirror} onCheckedChange={(included) => save.mutate(included)} aria-describedby={warningId} />
        Include in Mirror
      </label>
      <Text id={warningId} size="sm" tone="muted">
        Mirror marks episodes watched on one included server as played on the others. Every included server should be signed in as the same person, or
        their watch histories will mix.
      </Text>
      {save.isError && <Alert variant="destructive">{save.error.message}</Alert>}
      {source.includedInMirror && !source.needsSignIn && <MirrorLibraryPicker mediaSourceId={source.id} />}
    </div>
  );
}
