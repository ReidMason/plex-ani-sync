import { useAuditRecords } from "@/api";
import { PageHeader } from "@/components/PageHeader";
import { Card } from "@/components/ui/card";

const outcomeLabels = { succeeded: "Succeeded", failed: "Failed", not_attempted: "Not attempted" };

export function AuditLog() {
  const records = useAuditRecords();

  return (
    <>
      <PageHeader title="Audit log" description="Every change written, or attempted, on your AniList list." />
      {records.isError && <p className="text-destructive">Could not load the audit log</p>}
      {records.isSuccess && records.data.length === 0 && <p className="text-muted-foreground">Nothing has been synced yet.</p>}
      {records.isSuccess && records.data.length > 0 && (
        <Card className="gap-0 py-0">
          <ul className="divide-y divide-border">
            {records.data.map((r) => (
              <li key={r.id} className="flex flex-col gap-1 px-4 py-3">
                <p className="font-medium">
                  {r.title || `AniList #${r.anilistId}`}
                  <span className="font-normal text-muted-foreground"> · {r.trigger === "manual" ? "Manual" : "Scheduled"}</span>
                </p>
                <p className="text-sm">
                  {r.before ? `${r.before.status} at ${r.before.progress}` : "Not on list"} to {r.after.status} at {r.after.progress}
                </p>
                <p className={`text-sm ${r.outcome === "failed" ? "text-destructive" : "text-muted-foreground"}`}>
                  {outcomeLabels[r.outcome]} · {new Date(r.createdAt).toLocaleString()}
                </p>
              </li>
            ))}
          </ul>
        </Card>
      )}
    </>
  );
}
