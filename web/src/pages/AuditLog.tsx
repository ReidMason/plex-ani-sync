import { useAuditRecords } from "@/api";
import { describeChanges } from "@/pages/auditChanges";
import { PageHeader } from "@/components/PageHeader";
import { Alert, Card } from "@reidmason/ui";

const outcomeLabels = { succeeded: "Succeeded", failed: "Failed", not_attempted: "Not attempted" };

export function AuditLog() {
  const records = useAuditRecords();

  return (
    <>
      <PageHeader title="Audit log" description="Every change written, or attempted, on your AniList list." />
      {records.isError && <Alert variant="destructive">Could not load the audit log</Alert>}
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
                <ul className="flex flex-wrap gap-2 text-sm">
                  {describeChanges(r).map((c) => (
                    <li key={c.kind} className={c.kind === "progress" ? "" : "rounded-md bg-primary/10 px-2 py-0.5 font-medium text-primary"}>
                      {c.text}
                    </li>
                  ))}
                </ul>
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
