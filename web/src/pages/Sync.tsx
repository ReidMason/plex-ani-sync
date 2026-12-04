import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useReducer, useState } from "react";

import {
  type ApplyResult,
  type SyncPlan,
  applySync,
  syncNow,
  useAniListStatus,
  useHasAnimeLibraries,
  useStoredSyncPlan,
} from "@/api";
import { PageHeader } from "@/components/PageHeader";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";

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

function Chip({ active, onClick, children }: { active: boolean; onClick: () => void; children: ReactNode }) {
  return (
    <button
      type="button"
      aria-pressed={active}
      onClick={onClick}
      className={`rounded-full border px-3 py-1 text-xs transition-colors ${
        active
          ? "border-primary/40 bg-primary/10 font-medium text-foreground"
          : "border-border text-muted-foreground hover:bg-accent"
      }`}
    >
      {children}
    </button>
  );
}

function State({ state, proposed }: { state: Change["current"]; proposed?: boolean }) {
  const chip = "rounded border px-1.5 py-0.5 text-xs";
  if (!state) return <span className={`${chip} border-dashed border-border text-muted-foreground`}>Not on list</span>;
  return (
    <span
      className={`${chip} ${proposed ? "border-primary/40 bg-primary/10 font-medium" : "border-border text-muted-foreground"}`}
    >
      {statusLabels[state.status] ?? state.status}, {state.progress} {state.progress === 1 ? "episode" : "episodes"}
    </span>
  );
}

interface PlanState {
  outcomes: Record<number, ApplyResult>;
  selected: Set<number>;
  retryAt: Date | null;
}

type PlanAction =
  | { type: "toggle"; id: number }
  | { type: "select"; ids: number[] }
  | { type: "applied"; results: ApplyResult[]; until?: string };

function planReducer(state: PlanState, action: PlanAction): PlanState {
  switch (action.type) {
    case "toggle": {
      const selected = new Set(state.selected);
      if (!selected.delete(action.id)) selected.add(action.id);
      return { ...state, selected };
    }
    case "select":
      return { ...state, selected: new Set(action.ids) };
    case "applied": {
      const outcomes = { ...state.outcomes };
      const selected = new Set(state.selected);
      for (const r of action.results) {
        outcomes[r.anilistId] = r;
        if (r.result !== "not_attempted") selected.delete(r.anilistId);
      }
      return { outcomes, selected, retryAt: action.until ? new Date(action.until) : null };
    }
  }
}

function Plan({ plan, authorised, needsAuthorisation }: { plan: SyncPlan; authorised: boolean; needsAuthorisation: boolean }) {
  const [{ outcomes, selected, retryAt }, dispatch] = useReducer(planReducer, {
    outcomes: {},
    selected: new Set<number>(),
    retryAt: null,
  });
  const apply = useMutation({
    mutationFn: (targets: Change[]) =>
      applySync(targets.map((c) => ({ anilistId: c.anilistId, status: c.proposed.status, progress: c.proposed.progress }))),
    onSuccess: ({ results, until }) => dispatch({ type: "applied", results, until }),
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
  const skipped = plan.skipped.filter((s) => matches(s.title));
  const selectedCount = changes.filter((c) => selected.has(c.anilistId)).length;
  const allSelected = changes.length > 0 && selectedCount === changes.length;

  function toggle(id: number) {
    dispatch({ type: "toggle", id });
  }

  function toggleAll() {
    dispatch({ type: "select", ids: allSelected ? [] : changes.map((c) => c.anilistId) });
  }

  function sync(targets: Change[]) {
    apply.mutate(targets);
  }

  return (
    <div className="flex flex-col gap-6">
      <Input
        type="search"
        aria-label="Search shows"
        placeholder="Search shows"
        value={query}
        onChange={(e) => setQuery(e.target.value)}
      />
      {plan.changes.length > 0 && (
        <div className="-mt-3 flex flex-wrap items-center gap-2">
          <Chip active={listing === "all"} onClick={() => setListing("all")}>
            All
          </Chip>
          <Chip active={listing === "new"} onClick={() => setListing(listing === "new" ? "all" : "new")}>
            New to list
          </Chip>
          <Chip active={listing === "existing"} onClick={() => setListing(listing === "existing" ? "all" : "existing")}>
            Already on list
          </Chip>
          {statuses.length > 1 && <span aria-hidden className="mx-1 h-4 border-l border-border" />}
          {statuses.length > 1 &&
            statuses.map((st) => (
              <Chip key={st} active={status === st} onClick={() => setStatus(status === st ? null : st)}>
                Becomes {(statusLabels[st] ?? st).toLowerCase()}
              </Chip>
            ))}
        </div>
      )}
      <section className="flex flex-col gap-2">
        <div className="flex items-center justify-between gap-4">
          <h2 className="text-lg font-semibold">Changes ({changes.length})</h2>
          {changes.length > 0 && (
            <div className="flex items-center gap-3">
              <label className="flex items-center gap-2 text-sm">
                <input type="checkbox" checked={allSelected} disabled={!authorised || busy} onChange={toggleAll} />
                Select all
              </label>
              <Button
                size="sm"
                variant="outline"
                disabled={!authorised || busy || selectedCount === 0}
                onClick={() => sync(changes.filter((c) => selected.has(c.anilistId)))}
              >
                {busy ? "Syncing…" : `Sync selected (${selectedCount})`}
              </Button>
              <Button size="sm" disabled={!authorised || busy} onClick={() => sync(changes)}>
                Sync all ({changes.length})
              </Button>
            </div>
          )}
        </div>
        {needsAuthorisation && (
          <p className="rounded-md border p-3 text-sm">
            Syncing is disabled until you{" "}
            <a className="text-primary hover:underline" href="/auth/anilist/start?return=settings">
              authorise AniList
            </a>
            .
          </p>
        )}
        {error && <p className="text-sm text-destructive">{error}</p>}
        {changes.length === 0 ? (
          <p className="text-muted-foreground">
            {filtered ? "No changes match your search or filters." : "Nothing to change. AniList already matches Plex."}
          </p>
        ) : (
          <Card className="gap-0 py-0">
            <ul className="divide-y divide-border">
              {changes.map((c) => {
                const outcome = outcomes[c.anilistId];
                return (
                  <li key={c.anilistId} className="flex items-start gap-4 px-4 py-3">
                    <input
                      type="checkbox"
                      className="mt-1.5"
                      aria-label={`Select ${c.title}`}
                      checked={selected.has(c.anilistId)}
                      disabled={!authorised || busy}
                      onChange={() => toggle(c.anilistId)}
                    />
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
                      {outcome?.result === "failed" && <p className="text-sm text-destructive">Failed: {outcome.reason}</p>}
                      {outcome?.result === "not_attempted" && (
                        <p className="text-sm text-muted-foreground">
                          Not sent because AniList is busy.{" "}
                          {retryAt ? `Try again after ${retryAt.toLocaleTimeString()}.` : "Try again shortly."}
                        </p>
                      )}
                    </div>
                    <Button size="sm" variant="outline" disabled={!authorised || busy} onClick={() => sync([c])}>
                      Sync
                    </Button>
                  </li>
                );
              })}
            </ul>
          </Card>
        )}
      </section>
      {skipped.length > 0 && (
        <details>
          <summary className="cursor-pointer text-lg font-semibold">Skipped ({skipped.length})</summary>
          <Card className="mt-2 gap-0 py-0">
            <ul className="divide-y divide-border">
              {skipped.map((s, i) => (
                <li key={`${s.title}-${i}`} className="flex flex-col gap-1 px-4 py-3">
                  <p className="font-medium">{s.title}</p>
                  <p className="text-sm text-destructive">{s.reason}</p>
                </li>
              ))}
            </ul>
          </Card>
        </details>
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
            <h2 className="text-lg font-semibold">Sync plan</h2>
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
            variant={stored.data ? "outline" : "default"}
            disabled={sync.isPending || noAnimeLibraries}
            onClick={() => sync.mutate()}
          >
            {sync.isPending ? "Building plan…" : stored.data ? "Refresh plan" : "Build sync plan"}
          </Button>
        </div>
        {noAnimeLibraries ? (
          <p className="rounded-md border p-3 text-sm">
            No Plex libraries are marked as anime, so there is nothing to plan.{" "}
            <Link to="/media-sources" className="text-primary hover:underline">
              Choose anime libraries
            </Link>
          </p>
        ) : (
          <p className="text-xs text-muted-foreground">
            Building a plan only reads AniList. Nothing is written until you sync a change below.
          </p>
        )}
      </Card>
      {stored.data?.notice === "not_authorised" && (
        <p className="mb-4 rounded-md border p-3 text-sm">
          The last scheduled sync could not write to AniList because it is not authorised, so it only refreshed this preview.{" "}
          <Link to="/settings" className="text-primary hover:underline">
            Authorise AniList
          </Link>
        </p>
      )}
      {stored.data && (stored.data.written > 0 || stored.data.failed.length > 0) && (
        <p className="mb-4 text-sm text-muted-foreground">
          Wrote {stored.data.written} changes to AniList.
          {stored.data.failed.length > 0 && ` Failed: ${stored.data.failed.map((f) => f.title).join(", ")}.`}
        </p>
      )}
      {sync.isError && <p className="text-destructive">{sync.error.message}</p>}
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
