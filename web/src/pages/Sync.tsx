import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useMemo, useState } from "react";

import {
  type ApplyResult,
  type SyncPlan,
  applySync,
  syncNow,
  useAniListStatus,
  useHasAnimeLibraries,
  useStoredSyncPlan,
} from "@/api";
import {
  Alert,
  Badge,
  BulkHeader,
  Button,
  Card,
  Chip,
  ChipGroup,
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
  Heading,
  List,
  ListItem,
  PageHeader,
  SearchInput,
  useBulkSelection,
} from "@reidmason/ui";

type Change = SyncPlan["changes"][number];

function seasonLabel({ seasons, runs }: Pick<Change, "seasons" | "runs">) {
  const name = (n: number) => (n === 0 ? "Specials" : `Season ${n}`);
  if (!runs) return seasons.map(name).join(", ");
  return runs
    .map((r) => {
      if (!r.partial) return name(r.season);
      return `${name(r.season)} ep ${r.first === r.last ? r.first : `${r.first}–${r.last}`}`;
    })
    .join(", ");
}

function relativeTime(date: Date) {
  const seconds = Math.round((date.getTime() - Date.now()) / 1000);
  const formatter = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" });
  for (const [unit, size] of [
    ["day", 86400],
    ["hour", 3600],
    ["minute", 60],
  ] as const) {
    if (Math.abs(seconds) >= size) return formatter.format(Math.round(seconds / size), unit);
  }
  return "just now";
}

const statusLabels: Record<string, string> = {
  CURRENT: "Watching",
  COMPLETED: "Completed",
  DROPPED: "Dropped",
  PAUSED: "On hold",
  PLANNING: "Planning",
  REPEATING: "Rewatching",
};

function State({ state, proposed }: { state: Change["current"]; proposed?: boolean }) {
  if (!state) return <Badge size="sm">Not on list</Badge>;
  return (
    <Badge size="sm" variant={proposed ? "primary" : "neutral"}>
      {statusLabels[state.status] ?? state.status}, {state.progress} {state.progress === 1 ? "episode" : "episodes"}
    </Badge>
  );
}

function Plan({ plan, authorised, needsAuthorisation }: { plan: SyncPlan; authorised: boolean; needsAuthorisation: boolean }) {
  const [outcomes, setOutcomes] = useState<Record<number, ApplyResult>>({});
  const [retryAt, setRetryAt] = useState<Date | null>(null);
  const apply = useMutation({
    mutationFn: (targets: Change[]) =>
      applySync(targets.map((c) => ({ anilistId: c.anilistId, status: c.proposed.status, progress: c.proposed.progress }))),
    onSuccess: ({ results, until }) => {
      setOutcomes((prev) => ({ ...prev, ...Object.fromEntries(results.map((r) => [r.anilistId, r])) }));
      setRetryAt(until ? new Date(until) : null);
      for (const r of results) {
        if (r.result !== "not_attempted" && selection.isSelected(String(r.anilistId))) selection.toggle(String(r.anilistId));
      }
    },
  });
  const busy = apply.isPending;
  const error = apply.error?.message ?? null;
  const [query, setQuery] = useState("");
  const matches = (title: string) => title.toLowerCase().includes(query.trim().toLowerCase());
  const [listing, setListing] = useState<"all" | "new" | "existing">("all");
  const [status, setStatus] = useState<string | null>(null);
  const statuses = [...new Set(plan.changes.map((c) => c.proposed.status))];
  const filtered = query.trim() !== "" || listing !== "all" || status !== null;
  const changes = plan.changes.filter(
    (c) =>
      outcomes[c.anilistId]?.result !== "synced" &&
      matches(c.title) &&
      (listing === "all" || (listing === "new") === (c.current === null)) &&
      (status === null || c.proposed.status === status),
  );
  const ids = useMemo(() => changes.map((c) => String(c.anilistId)), [changes]);
  const selection = useBulkSelection(ids);
  const skipped = plan.skipped.filter((s) => matches(s.title));
  function sync(targets: Change[]) {
    apply.mutate(targets);
  }

  return (
    <div className="flex flex-col gap-6">
      <SearchInput aria-label="Search shows" placeholder="Search shows" value={query} onChange={(e) => setQuery(e.target.value)} />
      {plan.changes.length > 0 && (
        <div className="-mt-3 flex flex-wrap items-center gap-2">
          <ChipGroup
            type="single"
            aria-label="Show"
            value={listing}
            onValueChange={(value) => setListing((value as typeof listing | undefined) ?? "all")}
          >
            <Chip value="all">All</Chip>
            <Chip value="new">New to list</Chip>
            <Chip value="existing">Already on list</Chip>
          </ChipGroup>
          {statuses.length > 1 && (
            <>
              <span aria-hidden className="mx-1 h-4 border-l border-border" />
              <ChipGroup type="single" aria-label="Status" value={status ?? undefined} onValueChange={(value) => setStatus(value ?? null)}>
                {statuses.map((st) => (
                  <Chip key={st} value={st}>
                    Becomes {(statusLabels[st] ?? st).toLowerCase()}
                  </Chip>
                ))}
              </ChipGroup>
            </>
          )}
        </div>
      )}
      <section className="flex flex-col gap-2">
        <div className="flex items-center justify-between gap-4">
          <Heading level={2} size={3}>Changes ({changes.length})</Heading>
          {changes.length > 0 && (
            <Button size="sm" disabled={!authorised || busy} loading={busy} onClick={() => sync(changes)}>
              Sync all ({changes.length})
            </Button>
          )}
        </div>
        {needsAuthorisation && (
          <Alert variant="warning">
            Syncing is disabled until you <a href="/auth/anilist/start?return=settings">authorise AniList</a>.
          </Alert>
        )}
        {error && <Alert variant="destructive">{error}</Alert>}
        {changes.length === 0 ? (
          <p className="text-muted-foreground">
            {filtered ? "No changes match your search or filters." : "Nothing to change. AniList already matches Plex."}
          </p>
        ) : (
          <List
            header={
              <BulkHeader selection={selection}>
                <Button
                  size="sm"
                  variant="outline"
                  disabled={!authorised || busy}
                  loading={busy}
                  onClick={() => sync(changes.filter((c) => selection.isSelected(String(c.anilistId))))}
                >
                  Sync selected
                </Button>
              </BulkHeader>
            }
          >
            {changes.map((c) => {
              const outcome = outcomes[c.anilistId];
              return (
                <ListItem
                  key={c.anilistId}
                  className="items-start"
                  selected={selection.isSelected(String(c.anilistId))}
                  onSelectedChange={() => selection.toggle(String(c.anilistId))}
                  selectLabel={`Select ${c.title}`}
                >
                  <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                    <p className="font-medium">
                      {c.title}
                      <span className="font-normal text-muted-foreground">
                        {" · "}
                        <a
                          href={`https://anilist.co/anime/${c.anilistId}`}
                          target="_blank"
                          rel="noreferrer"
                          className="hover:text-primary hover:underline"
                        >
                          {seasonLabel(c)} ↗
                        </a>
                      </span>
                    </p>
                    <p className="flex flex-wrap items-center gap-2">
                      <State state={c.current} />
                      <span aria-hidden className="text-muted-foreground">
                        →
                      </span>
                      <State state={c.proposed} proposed />
                    </p>
                    {outcome?.result === "failed" && <Alert variant="destructive">Failed: {outcome.reason}</Alert>}
                    {outcome?.result === "not_attempted" && (
                      <Alert variant="warning">
                        Not sent because AniList is busy.{" "}
                        {retryAt ? `Try again after ${retryAt.toLocaleTimeString()}.` : "Try again shortly."}
                      </Alert>
                    )}
                  </div>
                  <Button size="sm" variant="outline" disabled={!authorised || busy} onClick={() => sync([c])}>
                    Sync
                  </Button>
                </ListItem>
              );
            })}
          </List>
        )}
      </section>
      {skipped.length > 0 && (
        <Collapsible>
          <CollapsibleTrigger>Skipped ({skipped.length})</CollapsibleTrigger>
          <CollapsibleContent>
            <List>
              {skipped.map((s, i) => (
                <ListItem key={`${s.title}-${i}`} className="flex-col items-start gap-1">
                  <p className="font-medium">{s.title}</p>
                  <Alert variant="destructive">{s.reason}</Alert>
                </ListItem>
              ))}
            </List>
          </CollapsibleContent>
        </Collapsible>
      )}
    </div>
  );
}

export function Sync() {
  const queryClient = useQueryClient();
  const sync = useMutation({ mutationFn: syncNow, onSuccess: () => queryClient.invalidateQueries({ queryKey: ["sync-plan"] }) });
  const stored = useStoredSyncPlan();
  const status = useAniListStatus();
  const hasAnimeLibraries = useHasAnimeLibraries();
  const noAnimeLibraries = hasAnimeLibraries === false;

  return (
    <>
      <PageHeader title="Sync" description="Build a plan of what would change on AniList, then choose which changes to sync." />
      <Card className="mb-6 gap-3 p-4">
        <div className="flex items-center justify-between gap-4">
          <div className="flex flex-col gap-0.5">
            <Heading level={2} size={3}>Sync plan</Heading>
            {stored.data ? (
              <p className="text-sm text-muted-foreground" title={new Date(stored.data.computedAt).toLocaleString()}>
                Built {relativeTime(new Date(stored.data.computedAt))} · {stored.data.trigger} · {stored.data.changes.length} to
                change, {stored.data.skipped.length} skipped
              </p>
            ) : (
              stored.isSuccess && (
                <p className="text-sm text-muted-foreground">No plan yet. Build one to see what would change on AniList.</p>
              )
            )}
          </div>
          <Button
            variant={stored.data ? "outline" : "primary"}
            disabled={noAnimeLibraries}
            loading={sync.isPending}
            onClick={() => sync.mutate()}
          >
            {stored.data ? "Refresh plan" : "Build sync plan"}
          </Button>
        </div>
        {noAnimeLibraries ? (
          <Alert variant="warning">
            No Plex libraries are marked as anime, so there is nothing to plan.{" "}
            <Link to="/media-sources">Choose anime libraries</Link>
          </Alert>
        ) : (
          <p className="text-xs text-muted-foreground">
            Building a plan only reads AniList. Nothing is written until you sync a change below.
          </p>
        )}
      </Card>
      {stored.data?.notice === "not_authorised" && (
        <Alert variant="warning" className="mb-4">
          The last scheduled sync could not write to AniList because it is not authorised, so it only refreshed this preview.{" "}
          <Link to="/settings">Authorise AniList</Link>
        </Alert>
      )}
      {stored.data && (stored.data.written > 0 || stored.data.failed.length > 0) && (
        <Alert variant={stored.data.failed.length > 0 ? "warning" : "success"} className="mb-4">
          Wrote {stored.data.written} changes to AniList.
          {stored.data.failed.length > 0 && ` Failed: ${stored.data.failed.map((f) => f.title).join(", ")}.`}
        </Alert>
      )}
      {sync.isError && <Alert variant="destructive">{sync.error.message}</Alert>}
      {stored.data && (
        <Plan
          key={stored.data.computedAt}
          plan={stored.data}
          authorised={status.data?.authorised ?? false}
          needsAuthorisation={status.isSuccess && !status.data.authorised}
        />
      )}
    </>
  );
}
