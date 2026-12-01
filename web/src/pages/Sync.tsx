import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";

import { type ApplyResult, type SyncPlan, applySync, syncNow, useAniListStatus, useHasAnimeLibraries, useStoredSyncPlan } from "@/api";
import { PageHeader } from "@/components/PageHeader";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";

function seasonLabel(seasons: number[]) {
  const name = (n: number) => (n === 0 ? "Specials" : `Season ${n}`);
  return seasons.map(name).join(", ");
}

type Change = SyncPlan["changes"][number];

function relativeTime(date: Date) {
  const seconds = Math.round((date.getTime() - Date.now()) / 1000);
  const formatter = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" });
  for (const [unit, size] of [["day", 86400], ["hour", 3600], ["minute", 60]] as const) {
    if (Math.abs(seconds) >= size) return formatter.format(Math.round(seconds / size), unit);
  }
  return "just now";
}

function State({ state }: { state: Change["current"] }) {
  return state ? (
    <span>
      {state.status} <span className="text-muted-foreground">at</span> {state.progress}
    </span>
  ) : (
    <span className="text-muted-foreground">Not on list</span>
  );
}

function Plan({ plan, authorised, needsAuthorisation }: { plan: SyncPlan; authorised: boolean; needsAuthorisation: boolean }) {
  const [outcomes, setOutcomes] = useState<Record<number, ApplyResult>>({});
  const [busy, setBusy] = useState(false);
  const [selected, setSelected] = useState<Set<number>>(new Set());
  const [error, setError] = useState<string | null>(null);
  const [retryAt, setRetryAt] = useState<Date | null>(null);
  const changes = plan.changes.filter((c) => outcomes[c.anilistId]?.result !== "synced");
  const selectedCount = changes.filter((c) => selected.has(c.anilistId)).length;
  const allSelected = changes.length > 0 && selectedCount === changes.length;

  function toggle(id: number) {
    setSelected((prev) => {
      const next = new Set(prev);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  }

  function toggleAll() {
    setSelected(allSelected ? new Set() : new Set(changes.map((c) => c.anilistId)));
  }

  async function sync(targets: Change[]) {
    setBusy(true);
    setError(null);
    try {
      const { results, until } = await applySync(
        targets.map((c) => ({ anilistId: c.anilistId, status: c.proposed.status, progress: c.proposed.progress })),
      );
      setRetryAt(until ? new Date(until) : null);
      setOutcomes((prev) => {
        const next = { ...prev };
        for (const r of results) next[r.anilistId] = r;
        return next;
      });
      setSelected((prev) => {
        const next = new Set(prev);
        for (const r of results) if (r.result !== "not_attempted") next.delete(r.anilistId);
        return next;
      });
    } catch (e) {
      setError(e instanceof Error ? e.message : "Sync failed");
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col gap-6">
      <section className="flex flex-col gap-2">
        <div className="flex items-center justify-between gap-4">
          <h2 className="font-display text-lg font-semibold">2. Changes ({changes.length})</h2>
          {changes.length > 0 && (
            <div className="flex items-center gap-4">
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
                {busy ? "Syncing" : `Sync selected (${selectedCount})`}
              </Button>
              <Button size="sm" disabled={!authorised || busy} onClick={() => sync(changes)}>
                Sync all ({changes.length})
              </Button>
            </div>
          )}
        </div>
        {needsAuthorisation && (
          <p className="rounded-md border p-3 text-sm">
            Syncing is disabled until you <a className="text-primary hover:underline" href="/auth/anilist/start?return=settings">authorise AniList</a>.
          </p>
        )}
        {error && <p className="text-sm text-destructive">{error}</p>}
        {changes.length === 0 ? (
          <p className="text-muted-foreground">Nothing to change.</p>
        ) : (
          <Card className="gap-0 py-0">
            <ul className="divide-y divide-border">
              {changes.map((c) => {
                const outcome = outcomes[c.anilistId];
                return (
                  <li key={c.anilistId} className="flex items-start gap-4 px-4 py-3">
                    <input
                      type="checkbox"
                      className="mt-1"
                      aria-label={`Select ${c.title}`}
                      checked={selected.has(c.anilistId)}
                      disabled={!authorised || busy}
                      onChange={() => toggle(c.anilistId)}
                    />
                    <div className="flex flex-1 flex-col gap-1">
                      <p className="font-medium">
                        {c.title}
                        <span className="font-normal text-muted-foreground"> · {seasonLabel(c.seasons)}</span>
                      </p>
                      <p className="flex items-center gap-2 text-sm">
                        <State state={c.current} />
                        <span aria-hidden className="text-muted-foreground">→</span>
                        <State state={c.proposed} />
                      </p>
                      <p className="text-sm text-muted-foreground">{c.reason}</p>
                      {outcome?.result === "failed" && <p className="text-sm text-destructive">Failed: {outcome.reason}</p>}
                      {outcome?.result === "not_attempted" && (
                        <p className="text-sm text-muted-foreground">Not sent because AniList is busy.{" "}
                          {retryAt ? `Try again after ${retryAt.toLocaleTimeString()}.` : "Try again shortly."}
                        </p>
                      )}
                    </div>
                    <Button size="sm" disabled={!authorised || busy} onClick={() => sync([c])}>
                      Sync
                    </Button>
                  </li>
                );
              })}
            </ul>
          </Card>
        )}
      </section>
      {plan.skipped.length > 0 && (
        <details className="group flex flex-col gap-2">
          <summary className="cursor-pointer font-display text-lg font-semibold">Skipped ({plan.skipped.length})</summary>
          <Card className="mt-2 gap-0 py-0">
            <ul className="divide-y divide-border">
              {plan.skipped.map((s, i) => (
                <li key={`${s.title}-${i}`} className="flex flex-col gap-1 px-4 py-3">
                  <p className="font-medium">{s.title}</p>
                  <p className="text-sm text-muted-foreground">{s.reason}</p>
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
      <section className="mb-6 flex flex-col gap-2">
        <h2 className="font-display text-lg font-semibold">1. Sync plan</h2>
        <div className="flex items-center gap-4">
          <Button variant={stored.data ? "outline" : "default"} disabled={sync.isPending || noAnimeLibraries} onClick={() => sync.mutate()}>
            {sync.isPending ? "Building plan…" : stored.data ? "Refresh plan" : "Build sync plan"}
          </Button>
          {stored.data ? (
            <p className="text-sm text-muted-foreground" title={new Date(stored.data.computedAt).toLocaleString()}>
              Plan built {relativeTime(new Date(stored.data.computedAt))} · {stored.data.trigger}
            </p>
          ) : (
            stored.isSuccess && (
              <p className="text-sm text-muted-foreground">No sync plan yet. Build one to see what would change on AniList.</p>
            )
          )}
        </div>
        {noAnimeLibraries && (
          <p className="rounded-md border p-3 text-sm">
            No Plex libraries are marked as anime, so there is nothing to plan.{" "}
            <Link to="/media-sources" className="text-primary hover:underline">
              Choose anime libraries
            </Link>
          </p>
        )}
        <p className="text-sm text-muted-foreground">Building a plan only reads AniList. Nothing is written until you sync a change below.</p>
      </section>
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
