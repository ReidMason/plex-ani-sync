import { AppLink } from "@/components/AppLink";
import { AutoHeight } from "@/components/AutoHeight";
import { Time } from "@/components/Time";
import { changeNoun } from "@/format";

import { type ActivityEvent, type StoredSyncPlan, useAuditRecords, useRunActivity, useSchedule, useStoredSyncPlan } from "@/api";
import { Badge, Card, CardContent, Heading, List, ListItem, ListItemBody, ListItemTrailing, Separator, Skeleton, StatusDot, SwapFade, Text } from "@reidmason/ui";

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

function lastRunBadge(plan: StoredSyncPlan | null | undefined) {
  if (!plan) return <Badge variant="neutral">Not run yet</Badge>;
  return plan.outcome === "failed" ? (
    <Badge variant="destructive" dot>
      Failed
    </Badge>
  ) : (
    <Badge variant="success" dot>
      Succeeded
    </Badge>
  );
}

function lastRunDetail(plan: StoredSyncPlan) {
  const detail =
    plan.mode === "apply"
      ? `${plan.written} written${plan.failed.length > 0 ? `, ${plan.failed.length} failed` : ""}`
      : `${plan.changes.length} changes planned`;
  return `${triggerLabels[plan.trigger]} · ${modeLabels[plan.mode]} · ${detail}`;
}

export function SyncStatus() {
  const events = useRunActivity();
  const storedPlan = useStoredSyncPlan();
  const plan = storedPlan.data;
  const schedule = useSchedule().data;
  const live = liveSummary(events);
  const pending = plan && plan.mode === "dry_run" ? plan.changes.length : 0;

  return (
    <section aria-label="Sync status">
      <Card>
        <AutoHeight>
        {storedPlan.isPending ? (
          <CardContent role="status" aria-label="Loading sync status" className="flex flex-col gap-3">
            <Skeleton className="h-6 w-48" />
            <Skeleton className="h-5 w-72" />
          </CardContent>
        ) : (
        <SwapFade swapKey="ready">
        <CardContent className="flex flex-col gap-3">
          <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
            {lastRunBadge(plan)}
            {schedule && (
              <Text size="sm" tone="muted">
                {schedule.enabled && schedule.nextRunAt ? (
                  <>
                    Next run <Time value={schedule.nextRunAt} />
                  </>
                ) : (
                  "Scheduled sync is off"
                )}
              </Text>
            )}
            {pending > 0 && (
              <AppLink to="/sync">{pending} pending {changeNoun(pending)}</AppLink>
            )}
          </div>
          {live ? (
            <Text size="sm" className="flex items-center gap-2">
              <StatusDot variant="success" pulse aria-hidden="true" />
              {live}
            </Text>
          ) : (
            plan && (
              <Text size="sm" tone="muted">
                {lastRunDetail(plan)} · <Time value={plan.computedAt} />
              </Text>
            )
          )}
        </CardContent>
        </SwapFade>
        )}
        </AutoHeight>
      </Card>
    </section>
  );
}

export function SyncActivity() {
  const records = useAuditRecords();
  const recent = records.data?.slice(0, recentCount) ?? [];

  return (
    <Card>
      <CardContent className="flex flex-col gap-3">
        <Heading level={2} size={4}>
          Sync activity
        </Heading>
        <Separator />
        <div className="flex items-center justify-between gap-4">
          <Heading level={3} size={4}>
            Recent changes
          </Heading>
          <AppLink to="/audit">View audit log</AppLink>
        </div>
        <AutoHeight>
        {records.isPending ? (
          <div role="status" aria-label="Loading recent changes" className="flex flex-col gap-2">
            <Skeleton className="h-11 w-full" />
            <Skeleton className="h-11 w-full" />
            <Skeleton className="h-11 w-full" />
          </div>
        ) : (
        <SwapFade swapKey="ready">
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
        </SwapFade>
        )}
        </AutoHeight>
      </CardContent>
    </Card>
  );
}
