import { useMutation, useQueryClient } from "@tanstack/react-query";

import { type ScheduleMode, saveSchedule, useSchedule } from "@/api";
import { Button } from "@/components/ui/button";

export function ScheduledSync() {
  const queryClient = useQueryClient();
  const schedule = useSchedule();
  const save = useMutation({
    mutationFn: ({ enabled, mode }: { enabled: boolean; mode: ScheduleMode }) => saveSchedule(enabled, mode),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["schedule"] }),
  });
  if (!schedule.data) return null;
  const { enabled, mode, timezone } = schedule.data;

  return (
    <div className="flex flex-col gap-3">
      <div>
        <h2 className="font-medium">Scheduled sync</h2>
        <p className="text-sm text-muted-foreground">
          Runs every day at midnight ({timezone}) and replaces your sync plan. Enabling it waits for the next midnight.
        </p>
      </div>
      <label className="flex items-center gap-2 text-sm">
        <input type="checkbox" checked={enabled} disabled={save.isPending} onChange={(e) => save.mutate({ enabled: e.target.checked, mode })} />
        Enable scheduled sync
      </label>
      <div className="flex gap-2">
        <Button size="sm" variant={mode === "dry_run" ? "default" : "outline"} disabled={save.isPending} onClick={() => save.mutate({ enabled, mode: "dry_run" })}>
          Dry run
        </Button>
        <Button size="sm" variant={mode === "apply" ? "default" : "outline"} disabled={save.isPending} onClick={() => save.mutate({ enabled, mode: "apply" })}>
          Apply
        </Button>
      </div>
      <p className="text-xs text-muted-foreground">Dry run only refreshes the preview. Apply also writes every change to AniList and needs AniList to be authorised, otherwise it behaves as a dry run.</p>
      {save.error && <p className="text-sm text-destructive">{save.error.message}</p>}
    </div>
  );
}
