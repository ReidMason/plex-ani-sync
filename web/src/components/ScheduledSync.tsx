import { Alert } from "@reidmason/ui";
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
      <p className="text-sm text-muted-foreground">
        Runs every day at midnight ({timezone}) and replaces your sync plan. Enabling it waits for the next midnight.
      </p>
      <label className="flex w-fit cursor-pointer items-center gap-3 text-sm has-[:disabled]:cursor-not-allowed has-[:disabled]:opacity-50">
        <button
          type="button"
          role="switch"
          aria-checked={enabled}
          disabled={save.isPending}
          onClick={() => save.mutate({ enabled: !enabled, mode })}
          className={`relative h-6 w-11 shrink-0 cursor-pointer rounded-full transition-colors disabled:cursor-not-allowed ${enabled ? "bg-primary" : "bg-input"}`}
        >
          <span
            className={`absolute left-0.5 top-0.5 size-5 rounded-full bg-white transition-transform ${enabled ? "translate-x-5" : ""}`}
          />
        </button>
        Enable scheduled sync
      </label>
      <div role="radiogroup" aria-label="Scheduled sync mode" className="inline-flex w-fit gap-1 rounded-lg bg-muted p-1">
        {modes.map(({ value, label, description }) => (
          <button
            key={value}
            type="button"
            role="radio"
            aria-checked={mode === value}
            disabled={save.isPending}
            onClick={() => save.mutate({ enabled, mode: value })}
            className={`cursor-pointer rounded-md px-3 py-1.5 text-left disabled:cursor-not-allowed text-sm transition-colors ${mode === value ? "bg-primary text-primary-foreground" : "text-muted-foreground hover:text-foreground"}`}
          >
            <span className="block font-medium">{label}</span>
            <span className="block text-xs opacity-80">{description}</span>
          </button>
        ))}
      </div>
      <p className="text-xs text-muted-foreground">Apply needs AniList to be authorised, otherwise it behaves as a dry run.</p>
      {save.error && <Alert variant="destructive">{save.error.message}</Alert>}
    </div>
  );
}
