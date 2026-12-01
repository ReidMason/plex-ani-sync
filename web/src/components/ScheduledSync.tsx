import { useMutation, useQueryClient } from "@tanstack/react-query";

import { type ScheduleMode, saveSchedule, useSchedule } from "@/api";

const modes: { value: ScheduleMode; label: string; description: string }[] = [
  { value: "dry_run", label: "Dry run", description: "Refresh the preview only" },
  { value: "apply", label: "Apply", description: "Also write changes to AniList" },
];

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
      <div role="radiogroup" aria-label="Scheduled sync mode" className="inline-flex w-fit rounded-md border p-0.5">
        {modes.map(({ value, label, description }) => (
          <button
            key={value}
            type="button"
            role="radio"
            aria-checked={mode === value}
            disabled={save.isPending}
            onClick={() => save.mutate({ enabled, mode: value })}
            className={`rounded-sm px-3 py-1.5 text-left text-sm transition-colors ${mode === value ? "bg-primary text-primary-foreground" : "text-muted-foreground hover:text-foreground"}`}
          >
            <span className="block font-medium">{label}</span>
            <span className="block text-xs opacity-80">{description}</span>
          </button>
        ))}
      </div>
      <p className="text-xs text-muted-foreground">Apply needs AniList to be authorised, otherwise it behaves as a dry run.</p>
      {save.error && <p className="text-sm text-destructive">{save.error.message}</p>}
    </div>
  );
}
