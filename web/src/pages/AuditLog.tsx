import { type AuditRecord, useAuditRecords } from "@/api";
import { MirrorRecords } from "@/pages/MirrorRecords";
import { type RecordColumn, RecordTable } from "@/components/RecordTable";
import { Time } from "@/components/Time";
import { describeChanges } from "@/pages/auditChanges";
import { Badge, PageHeader, Tabs, TabsContent, TabsList, TabsTrigger, Text } from "@reidmason/ui";

const outcomeLabels = {
  succeeded: "Succeeded",
  failed: "Failed",
  not_attempted: "Not attempted",
};

const outcomeVariants = {
  succeeded: "success",
  failed: "destructive",
  not_attempted: "neutral",
} as const;

const showTitle = (r: AuditRecord) => r.title || `AniList #${r.anilistId}`;

const changeText = (r: AuditRecord) =>
  describeChanges(r)
    .map((c) => c.text)
    .join(" ");

const compareBy = (value: (r: AuditRecord) => string) => (a: AuditRecord, b: AuditRecord) => value(a).localeCompare(value(b));

const columns: RecordColumn<AuditRecord>[] = [
  {
    label: "When",
    compare: compareBy((r) => r.createdAt),
    cell: (r) => <Time value={r.createdAt} />,
    className: "whitespace-nowrap",
  },
  {
    label: "Show",
    compare: compareBy((r) => showTitle(r).toLowerCase()),
    cell: (r) => (
      <>
        <span className="font-medium">{showTitle(r)}</span>
        <Text as="span" tone="muted">
          {" "}
          · {r.trigger === "manual" ? "Manual" : "Scheduled"}
        </Text>
      </>
    ),
  },
  {
    label: "Change",
    compare: compareBy(changeText),
    cell: (r) => (
      <ul className="flex flex-wrap items-center gap-2">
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
    ),
  },
  {
    label: "Outcome",
    compare: compareBy((r) => outcomeLabels[r.outcome]),
    cell: (r) => <Badge variant={outcomeVariants[r.outcome]}>{outcomeLabels[r.outcome]}</Badge>,
  },
];

function AuditRecords() {
  return (
    <RecordTable
      name="AniList changes"
      records={useAuditRecords()}
      columns={columns}
      empty="Nothing has been synced yet."
      loadError="Could not load the audit log"
    />
  );
}

export function AuditLog() {
  return (
    <>
      <PageHeader title="Audit log" description="Every change written, or attempted, on your AniList list and media servers." />
      <Tabs defaultValue="anilist">
        <TabsList>
          <TabsTrigger value="anilist">AniList</TabsTrigger>
          <TabsTrigger value="mirror">Media servers</TabsTrigger>
        </TabsList>
        <TabsContent value="anilist">
          <AuditRecords />
        </TabsContent>
        <TabsContent value="mirror">
          <MirrorRecords />
        </TabsContent>
      </Tabs>
    </>
  );
}
