import { useMutation } from "@tanstack/react-query";
import { useState } from "react";

import { type ApplyResult, type SyncPlan, applySync, syncNow, useAniListStatus } from "@/api";
import { PageHeader } from "@/components/PageHeader";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";

function seasonLabel(seasons: number[]) {
  const name = (n: number) => (n === 0 ? "Specials" : `Season ${n}`);
  return seasons.map(name).join(", ");
}

type Change = SyncPlan["changes"][number];

function Plan({ plan, authorised }: { plan: SyncPlan; authorised: boolean }) {
  const [outcomes, setOutcomes] = useState<Record<number, ApplyResult>>({});
  const [busy, setBusy] = useState<number | null>(null);
  const [error, setError] = useState<string | null>(null);
  const changes = plan.changes.filter((c) => outcomes[c.anilistId]?.result !== "synced");

  async function syncOne(c: Change) {
    setBusy(c.anilistId);
    setError(null);
    try {
      const [result] = await applySync([{ anilistId: c.anilistId, status: c.proposed.status, progress: c.proposed.progress }]);
      setOutcomes((prev) => ({ ...prev, [c.anilistId]: result }));
    } catch (e) {
      setError(e instanceof Error ? e.message : "Sync failed");
    } finally {
      setBusy(null);
    }
  }

  return (
    <div className="flex flex-col gap-6">
      <section className="flex flex-col gap-2">
        <h2 className="font-display text-lg font-semibold">Changes ({changes.length})</h2>
        {!authorised && (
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
                  <li key={c.anilistId} className="flex items-start justify-between gap-4 px-4 py-3">
                    <div className="flex flex-col gap-1">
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
                        <p className="text-sm text-muted-foreground">Not sent because AniList is busy. Try again shortly.</p>
                      )}
                    </div>
                    <Button size="sm" disabled={!authorised || busy !== null} onClick={() => syncOne(c)}>
                      {busy === c.anilistId ? "Syncing" : "Sync"}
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
  const sync = useMutation({ mutationFn: syncNow });
  const status = useAniListStatus();

  return (
    <>
      <PageHeader title="Sync" description="Preview what your AniList list would look like if it matched Plex, then sync changes to AniList." />
      <div className="mb-6">
        <Button disabled={sync.isPending} onClick={() => sync.mutate()}>
          {sync.isPending ? "Syncing" : "Sync now"}
        </Button>
      </div>
      {sync.isError && <p className="text-destructive">{sync.error.message}</p>}
      {sync.isSuccess && <Plan key={sync.submittedAt} plan={sync.data} authorised={status.data?.authorised ?? false} />}
    </>
  );
}
