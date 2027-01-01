import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useEffect, useRef } from "react";

import {
  type Backup,
  type MediaSource,
  backupFileURL,
  deleteBackup,
  makeBackups,
  uploadBackup,
  useBackupStatus,
  useBackups,
  useMediaSources,
  useRestorePlan,
} from "@/api";
import { AppLink } from "@/components/AppLink";
import { MediaSourceKind, kindNames } from "@/components/MediaSourceKind";
import { type RecordColumn, RecordTable } from "@/components/RecordTable";
import { Time } from "@/components/Time";
import { countOf } from "@/format";
import { refreshSignIn } from "@/refresh";
import { Alert, Button, Card, CardContent, ConfirmDialog, DialogTrigger, Heading, PageHeader, Text } from "@reidmason/ui";

const triggers: Record<Backup["trigger"], string> = {
  manual: "By hand",
  daily: "Daily",
  before_restore: "Before a Restore",
  uploaded: "Uploaded",
};

const columns: RecordColumn<Backup>[] = [
  {
    label: "When",
    compare: (a, b) => a.madeAt.localeCompare(b.madeAt) || a.id - b.id,
    cell: (b) => <Time value={b.madeAt} />,
    className: "whitespace-nowrap",
  },
  {
    label: "Backup of",
    compare: (a, b) => a.origin.address.localeCompare(b.origin.address),
    cell: ({ origin }) => <Server kind={origin.kind} url={origin.address} />,
  },
  {
    label: "Made",
    compare: (a, b) => triggers[a.trigger].localeCompare(triggers[b.trigger]),
    cell: (b) => triggers[b.trigger],
    className: "whitespace-nowrap",
  },
  {
    label: "Holds",
    compare: (a, b) => a.items - b.items,
    cell: (b) => countOf(b.items, "episode"),
    className: "whitespace-nowrap",
  },
  {
    label: "Actions",
    cell: (b) => (
      <div className="flex flex-wrap items-start gap-2">
        <Button asChild variant="outline" size="sm">
          <Link to="/backups/restore" search={{ backup: b.id }}>
            Restore
          </Link>
        </Button>
        <Button variant="outline" size="sm" asChild>
          <a href={backupFileURL(b.id)} download>
            Download
          </a>
        </Button>
        <DeleteBackup backup={b} />
      </div>
    ),
  },
];

function Server({ kind, url }: Pick<MediaSource, "kind" | "url">) {
  return (
    <div className="flex min-w-0 flex-col items-start gap-1">
      <MediaSourceKind kind={kind} />
      <span className="min-w-48 font-mono text-sm break-all">{url}</span>
    </div>
  );
}

function DeleteBackup({ backup }: { backup: Backup }) {
  const queryClient = useQueryClient();
  const remove = useMutation({
    mutationFn: () => deleteBackup(backup.id),
    onSettled: () => queryClient.invalidateQueries({ queryKey: ["backups"] }),
  });

  return (
    <div className="flex flex-col items-start gap-1">
      <ConfirmDialog
        tone="destructive"
        title="Delete this backup?"
        description={
          <>
            The backup of {kindNames[backup.origin.kind]} at <span className="font-mono break-all">{backup.origin.address}</span> made on{" "}
            {new Date(backup.madeAt).toLocaleString()} will be lost for good. The server itself stays as it is.
          </>
        }
        confirmLabel="Delete backup"
        // the failure is shown in the row; confirming must not throw
        onConfirm={() => remove.mutateAsync().catch(() => {})}
        trigger={
          <DialogTrigger asChild>
            <Button variant="outline" size="sm" disabled={remove.isPending}>
              Delete
            </Button>
          </DialogTrigger>
        }
      />
      {remove.isError && (
        <Text as="span" role="alert" size="sm" className="text-destructive">
          {remove.error.message}
        </Text>
      )}
    </div>
  );
}

/** Loads what a run made once it ends, when this page didn't start it. */
function useRefreshWhenRunEnds(running: boolean | undefined) {
  const queryClient = useQueryClient();
  const wasRunning = useRef(false);
  useEffect(() => {
    if (wasRunning.current && running === false) {
      void queryClient.invalidateQueries({ queryKey: ["backups"] });
      refreshSignIn(queryClient);
    }
    wasRunning.current = running ?? wasRunning.current;
  }, [running, queryClient]);
}

function BackUpNow() {
  const queryClient = useQueryClient();
  const sources = useMediaSources(true).data ?? [];
  const status = useBackupStatus();
  const make = useMutation({
    mutationFn: makeBackups,
    onSettled: () => {
      refreshSignIn(queryClient);
      return Promise.all(["backups", "backup-status"].map((key) => queryClient.invalidateQueries({ queryKey: [key] })));
    },
  });
  useRefreshWhenRunEnds(status.data && !!status.data.run);
  const running = make.isPending || !!status.data?.run;
  const disabled = running || status.isPending;
  const failures = running ? [] : (status.data?.unavailableMediaSources ?? []);

  if (sources.length === 0) {
    return (
      <Text tone="muted">
        There is nothing to back up. <AppLink to="/media-sources/add">Add a server</AppLink>
      </Text>
    );
  }
  return (
    <Card size="sm">
      <CardContent className="flex flex-col gap-4">
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-3">
          <div className="flex min-w-0 flex-col gap-0.5">
            <Heading level={2} size={3}>
              Back up now
            </Heading>
            <Text tone="muted">Saves what is watched in every show library. Backing up only reads your servers.</Text>
          </div>
          <Button disabled={disabled} loading={running} onClick={() => make.mutate(undefined)}>
            Back up all
          </Button>
        </div>
        {running && (
          <Text role="status" size="sm">
            Backing up. You can leave this page and it will carry on.
          </Text>
        )}
        {make.isError && <Alert variant="destructive">{make.error.message}</Alert>}
        {status.isError && <Alert variant="destructive">{status.error.message}</Alert>}
        <ul className="flex flex-col divide-y border-t">
          {sources.map((source) => {
            const failed = failures.find((f) => f.id === source.id);
            return (
              <li key={source.id} className="flex flex-col gap-2 py-3 last:pb-0">
                <div className="flex items-center justify-between gap-4">
                  <Server kind={source.kind} url={source.url} />
                  <Button variant="outline" size="sm" aria-label={`Back up ${source.url}`} disabled={disabled} onClick={() => make.mutate(source.id)}>
                    Back up
                  </Button>
                </div>
                {failed && (
                  <Alert variant="warning">
                    <span>
                      The last backup was not made. {failed.reason}.{" "}
                      {failed.needsSignIn && source.needsSignIn && <AppLink to="/media-sources">Sign in again</AppLink>}
                    </span>
                  </Alert>
                )}
              </li>
            );
          })}
        </ul>
      </CardContent>
    </Card>
  );
}

function StoredRestorePlan() {
  const plan = useRestorePlan().data;
  if (!plan) return null;
  return (
    <Text tone="muted">
      A restore plan was made <Time value={plan.madeAt} />. <AppLink to="/backups/restore">View the restore plan</AppLink>
    </Text>
  );
}

function UploadBackup() {
  const queryClient = useQueryClient();
  const input = useRef<HTMLInputElement>(null);
  const upload = useMutation({
    mutationFn: uploadBackup,
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["backups"] }),
  });

  return (
    <Card size="sm">
      <CardContent className="flex flex-col gap-4">
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-3">
          <div className="flex min-w-0 flex-col gap-0.5">
            <Heading level={2} size={3}>
              Backup files
            </Heading>
            <Text tone="muted">
              Download a backup to keep it somewhere else, and upload it here to get it back. Downloaded files aren't encrypted. They hold no passwords or
              sign-ins, but anyone who has one can read everything in the backup.
            </Text>
          </div>
          <input
            ref={input}
            type="file"
            aria-label="Backup file"
            accept=".gz,application/gzip"
            className="hidden"
            onChange={({ currentTarget }) => {
              const file = currentTarget.files?.[0];
              if (file) upload.mutate(file);
              // choosing the same file again must upload it again
              currentTarget.value = "";
            }}
          />
          <Button variant="outline" loading={upload.isPending} disabled={upload.isPending} onClick={() => input.current?.click()}>
            Upload a backup
          </Button>
        </div>
        {upload.isError && <Alert variant="destructive">{upload.error.message}</Alert>}
      </CardContent>
    </Card>
  );
}

export function Backups() {
  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="Backups" description="Copies of what you've watched, kept in case a server loses it." />
      <BackUpNow />
      <UploadBackup />
      <StoredRestorePlan />
      <RecordTable name="Backups" records={useBackups()} columns={columns} empty="No backups yet." loadError="Could not load your backups" />
    </div>
  );
}
