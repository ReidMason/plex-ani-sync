import { useMutation, useQueryClient } from "@tanstack/react-query";

import { type MaintenanceAction, runMaintenance } from "@/api";
import { Button, ConfirmDialog, DialogTrigger } from "@reidmason/ui";

const actions: { action: MaintenanceAction; title: string; description: string; label: string; done: string }[] = [
  {
    action: "anilist-metadata",
    title: "AniList metadata",
    description: "Episode totals and titles are kept for 24 hours. Clearing them refetches everything on the next sync, which is slower for a large library.",
    label: "Clear metadata",
    done: "Cleared",
  },
  {
    action: "sync-caches",
    title: "Plex shows and AniList list",
    description: "Both are kept for 5 minutes. Clearing them makes the next sync read your Plex libraries and AniList list again.",
    label: "Clear caches",
    done: "Cleared",
  },
  {
    action: "mapping-dataset",
    title: "Mapping dataset",
    description: "Refreshed automatically every 24 hours. Download it again now and wait for it to apply.",
    label: "Refresh now",
    done: "Refreshed",
  },
  {
    action: "sync-plan",
    title: "Sync plan",
    description: "Deletes your latest sync plan. Run a sync to compute a new one.",
    label: "Clear plan",
    done: "Cleared",
  },
];

function MaintenanceRow({ action, title, description, label, done }: (typeof actions)[number]) {
  const queryClient = useQueryClient();
  const run = useMutation({
    mutationFn: () => runMaintenance(action),
    onSettled: () => queryClient.invalidateQueries(),
  });

  return (
    <div className="flex items-start justify-between gap-4 px-4 py-4">
      <div>
        <h3 className="text-sm font-medium">{title}</h3>
        <p className="text-sm text-muted-foreground">{description}</p>
        {run.isError && <p className="text-sm text-destructive">{run.error.message}</p>}
        {run.isSuccess && <p className="text-sm text-muted-foreground">{done}</p>}
      </div>
      <ConfirmDialog
        tone="destructive"
        title={`${label}?`}
        description={description}
        confirmLabel="Confirm"
        onOpenChange={(open) => open && run.reset()}
        onConfirm={() => run.mutateAsync().catch(() => {})}
        trigger={
          <DialogTrigger asChild>
            <Button size="sm" variant="outline" className="shrink-0 border-destructive/50 text-destructive hover:bg-destructive/10">
              {label}
            </Button>
          </DialogTrigger>
        }
      />
    </div>
  );
}

export function Maintenance() {
  return (
    <div className="divide-y divide-destructive/30 rounded-xl border border-destructive/40">
      {actions.map((a) => (
        <MaintenanceRow key={a.action} {...a} />
      ))}
    </div>
  );
}
