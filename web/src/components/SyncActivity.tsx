import { Link } from "@tanstack/react-router";

import { type ActivityEvent, type StoredSyncPlan, useAuditRecords, useRunActivity, useSchedule, useStoredSyncPlan } from "@/api";
import { Card, CardContent, Heading, List, ListItem, ListItemBody, ListItemTrailing, Separator, StatusDot, Text } from "@reidmason/ui";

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
  const detail =
    plan.mode === "apply"
      ? `${plan.written} written${plan.failed.length > 0 ? `, ${plan.failed.length} failed` : ""}`
      : `${plan.changes.length} changes planned`;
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
    <Card>
      <CardContent className="flex flex-col gap-3">
        <Heading level={2} size={4}>
          Sync activity
        </Heading>
        {live ? (
          <Text size="sm" className="flex items-center gap-2">
            <StatusDot variant="success" pulse aria-hidden="true" />
            {live}
          </Text>
        ) : (
          <Text size="sm">{lastRunSummary(plan)}</Text>
        )}
        {schedule && (
          <Text size="sm" tone="muted">
            {schedule.enabled && schedule.nextRunAt
              ? `Next scheduled run ${new Date(schedule.nextRunAt).toLocaleString()}`
              : "Scheduled sync is off"}
          </Text>
        )}
        <Separator />
        <div className="flex items-center justify-between gap-4">
          <Heading level={3} size={4}>
            Recent changes
          </Heading>
          <Link to="/audit" className="text-sm text-primary hover:underline">
            View audit log
          </Link>
        </div>
        <List
          empty={
            <Text size="sm" tone="muted">
              Nothing has been synced yet.
            </Text>
          }
        >
          {recent.map((r) => (
            <ListItem key={r.id} className="justify-between">
              <ListItemBody>{r.title || `AniList #${r.anilistId}`}</ListItemBody>
              <ListItemTrailing>
                <Text as="span" size="sm" tone={r.outcome === "failed" ? "destructive" : "muted"}>
                  {r.before ? `${r.before.progress}` : "new"} to {r.after.progress}
                  {r.outcome === "failed" ? " · failed" : ""}
                </Text>
              </ListItemTrailing>
            </ListItem>
          ))}
        </List>
      </CardContent>
    </Card>
  );
}
