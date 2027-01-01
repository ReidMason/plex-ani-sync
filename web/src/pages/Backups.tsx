import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useEffect, useRef } from "react";

import {
  type Backup,
  backupFileURL,
  deleteBackup,
  makeBackups,
  setDailyBackups,
  uploadBackup,
  useAniListStatus,
  useBackupStatus,
  useBackups,
  useDailyBackups,
  useMediaSources,
  useRestorePlan,
} from "@/api";
import { AppLink } from "@/components/AppLink";
import { MediaSourceKind, kindNames } from "@/components/MediaSourceKind";
import { type RecordColumn, RecordTable } from "@/components/RecordTable";
import { Time } from "@/components/Time";
import { countOf } from "@/format";
import { refreshSignIn } from "@/refresh";
import { Alert, Badge, Button, Card, CardContent, ConfirmDialog, DialogTrigger, Heading, PageHeader, Text, Toggle } from "@reidmason/ui";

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
    cell: ({ origin }) => <Origin {...origin} />,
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
    cell: (b) => <Holds backup={b} />,
  },
  {
    label: "Actions",
    cell: (b) => (
      <div className="flex flex-wrap items-start gap-2">
        {b.origin.kind !== "anilist" && (
          <Button asChild variant="outline" size="sm">
            <Link to="/backups/restore" search={{ backup: b.id }}>
              Restore
            </Link>
          </Button>
        )}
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

function Origin({ kind, address }: Backup["origin"]) {
  return (
    <div className="flex min-w-0 flex-col items-start gap-1">
      <MediaSourceKind kind={kind} />
      <span className="min-w-48 font-mono text-sm break-all">{address}</span>
    </div>
  );
}

function Holds({ backup: { items, origin, incompleteReason } }: { backup: Backup }) {
  return (
    <div className="flex flex-col items-start gap-1">
      <span className="whitespace-nowrap">{origin.kind === "anilist" ? countOf(items, "entry", "entries") : countOf(items, "episode")}</span>
      {incompleteReason && (
        <>
          <Badge variant="warning">Incomplete</Badge>
          <Text as="span" size="sm" tone="muted" className="min-w-48 whitespace-normal">
            {incompleteReason}
          </Text>
        </>
      )}
    </div>
  );
}

function DeleteBackup({ backup }: { backup: Backup }) {
  const ofAniList = backup.origin.kind === "anilist";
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
            The backup of {kindNames[backup.origin.kind]} {ofAniList ? "for" : "at"} <span className="font-mono break-all">{backup.origin.address}</span> made on{" "}
            {new Date(backup.madeAt).toLocaleString()} will be lost for good. The {ofAniList ? "list" : "server"} itself stays as it is.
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

interface BackUpOneProps {
  origin: Backup["origin"];
  name: string;
  disabled: boolean;
  onBackUp: () => void;
  failure?: { reason: string; failedAt?: string };
  fix?: ReactNode;
  children?: ReactNode;
}

function BackUpOne({ origin, name, disabled, onBackUp, failure, fix, children }: BackUpOneProps) {
  return (
    <li className="flex flex-col gap-2 py-3 last:pb-0">
      <div className="flex items-center justify-between gap-4">
        <Origin {...origin} />
        <Button variant="outline" size="sm" aria-label={`Back up ${name}`} disabled={disabled} onClick={onBackUp}>
          Back up
        </Button>
      </div>
      {children}
      {failure && (
        <Alert variant="warning">
          <span>
            The last backup
            {failure.failedAt && (
              <>
                , tried <Time value={failure.failedAt} />,
              </>
            )}{" "}
            was not made. {failure.reason}. {fix}
          </span>
        </Alert>
      )}
    </li>
  );
}

function BackUpNow() {
  const queryClient = useQueryClient();
  const sources = useMediaSources(true).data ?? [];
  const aniList = useAniListStatus().data;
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
  const aniListFailure = running ? undefined : status.data?.failedTrackers.find((f) => f.kind === "anilist");

  if (sources.length === 0 && !aniList?.username) {
    return (
      <Text tone="muted">
        There is nothing to back up. <AppLink to="/media-sources/add">Add a server</AppLink> or <AppLink to="/settings">link AniList</AppLink>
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
            <Text tone="muted">Saves what is watched in every show library, and your AniList anime list. Backing up only reads them.</Text>
          </div>
          <Button disabled={disabled} loading={running} onClick={() => make.mutate({})}>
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
              <BackUpOne
                key={source.id}
                origin={{ kind: source.kind, address: source.url }}
                name={source.url}
                disabled={disabled}
                onBackUp={() => make.mutate({ mediaSourceId: source.id })}
                failure={failed}
                fix={failed?.needsSignIn && source.needsSignIn && <AppLink to="/media-sources">Sign in again</AppLink>}
              />
            );
          })}
          {aniList?.username && (
            <BackUpOne
              origin={{ kind: "anilist", address: aniList.username }}
              name="AniList"
              disabled={disabled}
              onBackUp={() => make.mutate({ tracker: "anilist" })}
              failure={aniListFailure}
            >
              {!aniList.authorised && (
                <Text size="sm" tone="muted">
                  Not authorised, so only what is public will be saved. <AppLink to="/settings">Authorise AniList</AppLink>
                </Text>
              )}
            </BackUpOne>
          )}
        </ul>
      </CardContent>
    </Card>
  );
}

function DailyBackups() {
  const queryClient = useQueryClient();
  const daily = useDailyBackups();
  const save = useMutation({
    mutationFn: setDailyBackups,
    onSettled: () => queryClient.invalidateQueries({ queryKey: ["daily-backups"] }),
  });

  return (
    <Card size="sm">
      <CardContent className="flex flex-col gap-4">
        <div className="flex min-w-0 flex-col gap-0.5">
          <Heading level={2} size={3}>
            Daily backups
          </Heading>
          <Text tone="muted">
            Backs up everything after midnight{daily.data && ` (${daily.data.timezone})`}, before that day's scheduled sync. What failed or was missed is tried
            again every hour. Daily backups, and those made before a Restore, are deleted after 30 days, but the newest of each server and list is always
            kept, and so is the newest that isn't incomplete.
          </Text>
        </div>
        {daily.data && (
          <label className="flex w-fit cursor-pointer items-center gap-3 text-sm has-[:disabled]:cursor-not-allowed">
            <Toggle
              checked={save.isPending ? save.variables : daily.data.enabled}
              disabled={save.isPending}
              onCheckedChange={(enabled) => save.mutate(enabled)}
            />
            Make daily backups
          </label>
        )}
        {daily.isError && <Alert variant="destructive">{daily.error.message}</Alert>}
        {save.isError && <Alert variant="destructive">{save.error.message}</Alert>}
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
      <PageHeader title="Backups" description="Copies of what you've watched and of your AniList list, kept in case either is lost." />
      <BackUpNow />
      <DailyBackups />
      <UploadBackup />
      <StoredRestorePlan />
      <RecordTable name="Backups" records={useBackups()} columns={columns} empty="No backups yet." loadError="Could not load your backups" />
    </div>
  );
}
