import { Alert, Checkbox, Spinner, Text } from "@reidmason/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";

import { setAnimeLibraries, useLibraries } from "@/api";

export function LibraryPicker({ mediaSourceId }: { mediaSourceId: number }) {
  const queryClient = useQueryClient();
  const libraries = useLibraries(mediaSourceId);
  const save = useMutation({
    mutationFn: (keys: string[]) => setAnimeLibraries(mediaSourceId, keys),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["libraries", mediaSourceId],
      });
      queryClient.removeQueries({ queryKey: ["anime"] });
    },
  });

  if (libraries.isPending)
    return (
      <Text size="sm" tone="muted" className="flex items-center gap-2">
        <Spinner label="Loading libraries" />
        Loading libraries…
      </Text>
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
    <fieldset disabled={save.isPending} className="flex flex-col gap-2">
      <legend className="mb-1 text-sm text-muted-foreground">Libraries that contain anime</legend>
      {libraries.data.map((l) => (
        <Checkbox key={l.key} label={l.title} checked={l.selected} onCheckedChange={(checked) => toggle(l.key, checked === true)} />
      ))}
      {save.isError && <Alert variant="destructive">{save.error.message}</Alert>}
    </fieldset>
  );
}
