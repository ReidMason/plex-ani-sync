import { useAuditRecords } from "@/api";
import { describeChanges } from "@/pages/auditChanges";
import { Alert, Badge, List, ListItem, ListItemBody, PageHeader, Text } from "@reidmason/ui";

const outcomeLabels = {
  succeeded: "Succeeded",
  failed: "Failed",
  not_attempted: "Not attempted",
};

export function AuditLog() {
  const records = useAuditRecords();

  return (
    <>
      <PageHeader title="Audit log" description="Every change written, or attempted, on your AniList list." />
      {records.isError && <Alert variant="destructive">Could not load the audit log</Alert>}
      {records.isSuccess && (
        <List empty={<Text tone="muted">Nothing has been synced yet.</Text>}>
          {records.data.map((r) => (
            <ListItem key={r.id}>
              <ListItemBody className="gap-1">
                <Text as="div" className="font-medium">
                  {r.title || `AniList #${r.anilistId}`}
                  <Text as="span" tone="muted" className="font-normal">
                    {" "}
                    · {r.trigger === "manual" ? "Manual" : "Scheduled"}
                  </Text>
                </Text>
                <ul className="flex flex-wrap items-center gap-2 text-sm">
                  {describeChanges(r).map((c) => (
                    <li key={c.kind}>
                      {c.kind === "progress" ? (
                        c.text
                      ) : (
                        <Badge variant="primary" appearance="subtle">
                          {c.text}
                        </Badge>
                      )}
                    </li>
                  ))}
                </ul>
                <Text size="sm" tone={r.outcome === "failed" ? "destructive" : "muted"}>
                  {outcomeLabels[r.outcome]} · {new Date(r.createdAt).toLocaleString()}
                </Text>
              </ListItemBody>
            </ListItem>
          ))}
        </List>
      )}
    </>
  );
}
