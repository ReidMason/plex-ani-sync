import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";

import { type ApplyResult, type SyncPlan, applySync, syncNow, useAniListStatus, useStoredSyncPlan } from "@/api";
import { PageHeader } from "@/components/PageHeader";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";

function seasonLabel(seasons: number[]) {
  const name = (n: number) => (n === 0 ? "Specials" : `Season ${n}`);
  return seasons.map(name).join(", ");
}

type Change = SyncPlan["changes"][number];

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
          <h2 className="font-display text-lg font-semibold">Changes ({changes.length})</h2>
          {changes.length > 0 && (
            <div className="flex items-center gap-4">
              <label className="flex items-center gap-2 text-sm">
                <input type="checkbox" checked={allSelected} disabled={!authorised || busy} onChange={toggleAll} />
                Select all
              </label>
              <Button
                size="sm"
                disabled={!authorised || busy || selectedCount === 0}
                onClick={() => sync(changes.filter((c) => selected.has(c.anilistId)))}
              >
                {busy ? "Syncing" : `Sync selected (${selectedCount})`}
              </Button>
            </div>
          )}
        </div>
        {needsAuthorisation && (
          <p className="text-sm text-muted-foreground">
            Syncing is disabled until you <a className="underline" href="/auth/anilist/start?return=settings">authorise AniList</a>.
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
                      <p className="text-sm">
                        {c.current ? `${c.current.status} at ${c.current.progress}` : "Not on list"} to {c.proposed.status} at{" "}
                        {c.proposed.progress}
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
        <section className="flex flex-col gap-2">
          <h2 className="font-display text-lg font-semibold">Skipped ({plan.skipped.length})</h2>
          <Card className="gap-0 py-0">
            <ul className="divide-y divide-border">
              {plan.skipped.map((s, i) => (
                <li key={`${s.title}-${i}`} className="flex flex-col gap-1 px-4 py-3">
                  <p className="font-medium">{s.title}</p>
                  <p className="text-sm text-muted-foreground">{s.reason}</p>
                </li>
              ))}
            </ul>
          </Card>
        </section>
      )}
    </div>
  );
}

export function Sync() {
  const queryClient = useQueryClient();
  const sync = useMutation({ mutationFn: syncNow, onSuccess: () => queryClient.invalidateQueries({ queryKey: ["sync-plan"] }) });
  const stored = useStoredSyncPlan();
  const status = useAniListStatus();

  return (
    <>
      <PageHeader title="Sync" description="Preview what your AniList list would look like if it matched Plex, then sync changes to AniList." />
      <div className="mb-6 flex items-center gap-4">
        <Button disabled={sync.isPending} onClick={() => sync.mutate()}>
          {sync.isPending ? "Syncing" : "Sync now"}
        </Button>
        {stored.data && (
          <p className="text-sm text-muted-foreground">
            Computed {new Date(stored.data.computedAt).toLocaleString()} by a {stored.data.trigger} sync
          </p>
        )}
      </div>
      {stored.data?.notice === "not_authorised" && (
        <p className="mb-4 rounded-md border p-3 text-sm">
          The last scheduled sync could not write to AniList because it is not authorised, so it only refreshed this preview.{" "}
          <Link to="/settings" className="text-primary hover:underline">
            Authorise AniList
          </Link>
        </p>
      )}
      {stored.data && stored.data.trigger === "scheduled" && stored.data.mode === "apply" && (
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
