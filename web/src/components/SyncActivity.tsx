import { Link } from "@tanstack/react-router";

import { type ActivityEvent, type StoredSyncPlan, useAuditRecords, useRunActivity, useSchedule, useStoredSyncPlan } from "@/api";
import { Card } from "@/components/ui/card";

const progressLabels: Record<string, string> = {
  started: "Starting",
  reading_plex: "Reading Plex",
  reading_anilist: "Reading AniList",
  change_written: "Writing changes",
  change_failed: "Writing changes",
};

const modeLabels = { dry_run: "Dry run", apply: "Apply" };
const triggerLabels = { scheduled: "Scheduled", manual: "Manual" };
const recentCount = 5;

function liveSummary(events: ActivityEvent[]) {
  const last = events.at(-1);
  if (!last || last.type === "finished" || last.type === "failed") return null;
  const trigger = events[0]?.trigger;
  const written = events.filter((e) => e.type === "change_written").length;
  const failed = events.filter((e) => e.type === "change_failed").length;
  const counts = written + failed > 0 ? ` (${written} written${failed > 0 ? `, ${failed} failed` : ""})` : "";
  return `${trigger ? `${triggerLabels[trigger]} run: ` : ""}${progressLabels[last.type]}${counts}`;
}

function lastRunSummary(plan: StoredSyncPlan | null | undefined) {
  if (!plan) return "No sync has run yet.";
  const outcome = plan.outcome === "failed" ? "Failed" : "Succeeded";
  const detail = plan.mode === "apply" ? `${plan.written} written${plan.failed.length > 0 ? `, ${plan.failed.length} failed` : ""}` : `${plan.changes.length} changes planned`;
  return `${triggerLabels[plan.trigger]} · ${modeLabels[plan.mode]} · ${outcome} · ${detail} · ${new Date(plan.computedAt).toLocaleString()}`;
}

export function SyncActivity() {
  const events = useRunActivity();
  const plan = useStoredSyncPlan().data;
  const schedule = useSchedule().data;
  const records = useAuditRecords();
  const live = liveSummary(events);
  const recent = records.data?.slice(0, recentCount) ?? [];

  return (
    <Card className="mt-4 gap-3 p-5">
      <h2 className="text-sm font-medium text-muted-foreground">Sync activity</h2>
      {live ? (
        <p className="flex items-center gap-2 text-sm">
          <span className="size-2 animate-pulse rounded-full bg-success" aria-hidden="true" />
          {live}
        </p>
      ) : (
        <p className="text-sm">{lastRunSummary(plan)}</p>
      )}
      {schedule && (
        <p className="text-sm text-muted-foreground">
          {schedule.enabled && schedule.nextRunAt ? `Next scheduled run ${new Date(schedule.nextRunAt).toLocaleString()}` : "Scheduled sync is off"}
        </p>
      )}
      <div className="border-t border-border pt-3">
        <div className="mb-2 flex items-center justify-between">
          <h3 className="text-sm font-medium">Recent changes</h3>
          <Link to="/audit" className="text-sm text-primary hover:underline">
            View audit log
          </Link>
        </div>
        {recent.length === 0 ? (
          <p className="text-sm text-muted-foreground">Nothing has been synced yet.</p>
        ) : (
          <ul className="flex flex-col gap-1 text-sm">
            {recent.map((r) => (
              <li key={r.id} className="flex justify-between gap-4">
                <span>{r.title || `AniList #${r.anilistId}`}</span>
                <span className={r.outcome === "failed" ? "text-destructive" : "text-muted-foreground"}>
                  {r.before ? `${r.before.progress}` : "new"} to {r.after.progress}
                  {r.outcome === "failed" ? " · failed" : ""}
                </span>
              </li>
            ))}
          </ul>
        )}
      </div>
    </Card>
  );
}
