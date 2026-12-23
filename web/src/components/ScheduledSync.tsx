import { Alert, SegmentedControl, Skeleton, SwapFade, Text, Toggle } from "@reidmason/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";

import { type Schedule, type ScheduleMode, saveSchedule, useSchedule } from "@/api";

const modes: { value: ScheduleMode; label: string; description: string }[] = [
  { value: "dry_run", label: "Dry run", description: "Refresh the preview only" },
  { value: "apply", label: "Apply", description: "Also write changes to AniList" },
];

export function ScheduledSync() {
  const queryClient = useQueryClient();
  const schedule = useSchedule();
  const save = useMutation({
    mutationFn: ({ enabled, mode }: { enabled: boolean; mode: ScheduleMode }) => saveSchedule(enabled, mode),
    onMutate: ({ enabled, mode }) => {
      queryClient.setQueryData<Schedule>(["schedule"], (current) => current && { ...current, enabled, mode });
    },
    onSettled: () => queryClient.invalidateQueries({ queryKey: ["schedule"] }),
  });
  const loading = !schedule.data;
  const { enabled = false, mode = "dry_run", timezone } = schedule.data ?? {};

  return (
    <div className="flex flex-col gap-3">
      <Text as="div" tone="muted">
        Runs every day at midnight ({timezone ?? <Skeleton className="inline-block h-4 w-10 align-middle" />}) and replaces your sync plan. Enabling it waits for the next midnight.
      </Text>
      <label className="flex w-fit cursor-pointer items-center gap-3 text-sm has-[:disabled]:cursor-not-allowed">
        {loading ? <Skeleton className="h-6 w-11 rounded-full" /> : <SwapFade swapKey="ready"><Toggle checked={enabled} onCheckedChange={(checked) => save.mutate({ enabled: checked, mode })} /></SwapFade>}
        Enable scheduled sync
      </label>
      {loading ? (
        <div role="status" aria-label="Loading schedule" className="flex flex-col gap-3">
          <Skeleton className="h-9 w-40" />
          <Skeleton className="h-6 w-56" />
        </div>
      ) : (
      <SwapFade swapKey="ready" className="flex flex-col gap-3">
      <SegmentedControl
        aria-label="Scheduled sync mode"
        className="w-fit"
        value={mode}
        disabled={!enabled}
        onValueChange={(value) => save.mutate({ enabled, mode: value as ScheduleMode })}
        options={[
          { value: "dry_run", label: "Dry run" },
          { value: "apply", label: "Apply" },
        ]}
      />
      <Text>{modes.find((m) => m.value === mode)?.description}</Text>
      </SwapFade>
      )}
      <Text size="xs" tone="muted">
        Apply needs AniList to be authorised, otherwise it behaves as a dry run.
      </Text>
      {save.error && <Alert variant="destructive">{save.error.message}</Alert>}
    </div>
  );
}
