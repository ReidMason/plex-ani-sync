import { useMutation, useQueryClient } from "@tanstack/react-query";

import { type MaintenanceAction, runMaintenance } from "@/api";
import { Button, Card, CardDescription, CardHeader, CardRow, CardTitle, ConfirmDialog, DialogTrigger, Heading, Text, toast } from "@reidmason/ui";

const actions: {
  action: MaintenanceAction;
  title: string;
  description: string;
  label: string;
  done: string;
}[] = [
  {
    action: "anilist-metadata",
    title: "AniList metadata",
    description:
      "Episode totals and titles are kept for 24 hours. Clearing them refetches everything on the next sync, which is slower for a large library.",
    label: "Clear metadata",
    done: "AniList metadata cleared",
  },
  {
    action: "sync-caches",
    title: "Plex shows and AniList list",
    description: "Both are kept for 5 minutes. Clearing them makes the next sync read your Plex libraries and AniList list again.",
    label: "Clear caches",
    done: "Plex shows and AniList list cleared",
  },
  {
    action: "mapping-dataset",
    title: "Mapping dataset",
    description: "Refreshed automatically every 24 hours. Download it again now and wait for it to apply.",
    label: "Refresh now",
    done: "Mapping dataset refreshed",
  },
  {
    action: "sync-plan",
    title: "Stored sync plan",
    description: "Deletes your latest sync plan. Run a sync to compute a new one.",
    label: "Clear plan",
    done: "Sync plan cleared",
  },
];

function MaintenanceRow({ action, title, description, label, done }: (typeof actions)[number]) {
  const queryClient = useQueryClient();
  const run = useMutation({
    mutationFn: () => runMaintenance(action),
    onSuccess: () => toast.success(done),
    onError: (error) => toast.error(error.message),
    onSettled: () => queryClient.invalidateQueries(),
  });

  return (
    <CardRow className="items-start">
      <div className="flex flex-col gap-1">
        <Heading level={3} size={4}>
          {title}
        </Heading>
        <Text size="sm" tone="muted">
          {description}
        </Text>
      </div>
      <ConfirmDialog
        tone="destructive"
        title={`${label}?`}
        description={description}
        confirmLabel="Confirm"
        onOpenChange={(open) => open && run.reset()}
        // the failure is reported by the error toast; confirming must not throw
        onConfirm={() => run.mutateAsync().catch(() => {})}
        trigger={
          <DialogTrigger asChild>
            <Button size="sm" variant="destructive" className="shrink-0">
              {label}
            </Button>
          </DialogTrigger>
        }
      />
    </CardRow>
  );
}

export function Maintenance() {
  return (
    <Card variant="danger">
      <CardHeader className="p-(--card-pad)">
        <CardTitle asChild>
          <h2>Danger zone</h2>
        </CardTitle>
        <CardDescription>Clear stored data when something looks out of date. Everything here is rebuilt on demand.</CardDescription>
      </CardHeader>
      {actions.map((a) => (
        <MaintenanceRow key={a.action} {...a} />
      ))}
    </Card>
  );
}
