import { useState } from "react";

import { type AuditRecord, useAuditRecords } from "@/api";
import { Time } from "@/components/Time";
import { describeChanges } from "@/pages/auditChanges";
import {
  Alert,
  Badge,
  PageHeader,
  SortableHead,
  type SortDirection,
  Table,
  TableBody,
  TableCell,
  TableEmpty,
  TableHeader,
  TableRow,
  Text,
} from "@reidmason/ui";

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

const changeText = (r: AuditRecord) =>
  describeChanges(r)
    .map((c) => c.text)
    .join(" ");

const sortValues = {
  when: (r: AuditRecord) => r.createdAt,
  show: (r: AuditRecord) => (r.title || `AniList #${r.anilistId}`).toLowerCase(),
  change: changeText,
  outcome: (r: AuditRecord) => outcomeLabels[r.outcome],
};

type SortKey = keyof typeof sortValues;

export function AuditLog() {
  const records = useAuditRecords();
  const [sort, setSort] = useState<{ key: SortKey; direction: SortDirection } | null>(null);

  const toggleSort = (key: SortKey) =>
    setSort((current) => ({ key, direction: current?.key === key && current.direction === "ascending" ? "descending" : "ascending" }));
  const directionOf = (key: SortKey) => (sort?.key === key ? sort.direction : undefined);

  const sorted = (data: AuditRecord[]) => {
    if (!sort) return data;
    const value = sortValues[sort.key];
    const order = sort.direction === "ascending" ? 1 : -1;
    return [...data].sort((a, b) => order * value(a).localeCompare(value(b)));
  };

  return (
    <>
      <PageHeader title="Audit log" description="Every change written, or attempted, on your AniList list." />
      {records.isError && <Alert variant="destructive">Could not load the audit log</Alert>}
      {records.isSuccess && (
        <Table aria-label="Audit log">
          <TableHeader>
            <TableRow>
              <SortableHead sort={directionOf("when")} onSort={() => toggleSort("when")}>
                When
              </SortableHead>
              <SortableHead sort={directionOf("show")} onSort={() => toggleSort("show")}>
                Show
              </SortableHead>
              <SortableHead sort={directionOf("change")} onSort={() => toggleSort("change")}>
                Change
              </SortableHead>
              <SortableHead sort={directionOf("outcome")} onSort={() => toggleSort("outcome")}>
                Outcome
              </SortableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {records.data.length === 0 && (
              <TableEmpty colSpan={4}>Nothing has been synced yet.</TableEmpty>
            )}
            {sorted(records.data).map((r) => (
              <TableRow key={r.id}>
                <TableCell className="whitespace-nowrap"><Time value={r.createdAt} /></TableCell>
                <TableCell>
                  <span className="font-medium">{r.title || `AniList #${r.anilistId}`}</span>
                  <Text as="span" tone="muted">
                    {" "}
                    · {r.trigger === "manual" ? "Manual" : "Scheduled"}
                  </Text>
                </TableCell>
                <TableCell>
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
                </TableCell>
                <TableCell>
                  <Badge variant={outcomeVariants[r.outcome]}>{outcomeLabels[r.outcome]}</Badge>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </>
  );
}
