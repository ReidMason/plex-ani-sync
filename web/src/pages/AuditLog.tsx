import { useState } from "react";

import { type AuditRecord, useAuditRecords } from "@/api";
import { AutoHeight } from "@/components/AutoHeight";
import { Time } from "@/components/Time";
import { describeChanges } from "@/pages/auditChanges";
import {
  Alert,
  Badge,
  PageHeader,
  Skeleton,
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

const rowFade = "motion-safe:animate-[swap-in_350ms_cubic-bezier(0.22,1,0.36,1)_both]";

const showTitle = (r: AuditRecord) => r.title || `AniList #${r.anilistId}`;

const changeText = (r: AuditRecord) =>
  describeChanges(r)
    .map((c) => c.text)
    .join(" ");

const sortValues = {
  when: (r: AuditRecord) => r.createdAt,
  show: (r: AuditRecord) => showTitle(r).toLowerCase(),
  change: changeText,
  outcome: (r: AuditRecord) => outcomeLabels[r.outcome],
};

type SortKey = keyof typeof sortValues;

const columns: { key: SortKey; label: string }[] = [
  { key: "when", label: "When" },
  { key: "show", label: "Show" },
  { key: "change", label: "Change" },
  { key: "outcome", label: "Outcome" },
];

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
      {!records.isError && (
        <AutoHeight>
        <Table aria-label="Audit log">
          <TableHeader>
            <TableRow>
              {columns.map(({ key, label }) => (
                <SortableHead key={key} sort={directionOf(key)} onSort={() => toggleSort(key)}>
                  {label}
                </SortableHead>
              ))}
            </TableRow>
          </TableHeader>
          <TableBody>
            {records.isPending && (
              <TableRow>
                <TableCell colSpan={columns.length}>
                  <div role="status" aria-label="Loading audit log">
                    <Skeleton className="h-5 w-full" />
                  </div>
                </TableCell>
              </TableRow>
            )}
            {records.data?.length === 0 && (
              <TableEmpty colSpan={columns.length}>Nothing has been synced yet.</TableEmpty>
            )}
            {sorted(records.data ?? []).map((r) => (
              <TableRow key={r.id} className={rowFade}>
                <TableCell className="whitespace-nowrap"><Time value={r.createdAt} /></TableCell>
                <TableCell>
                  <span className="font-medium">{showTitle(r)}</span>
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
        </AutoHeight>
      )}
    </>
  );
}
