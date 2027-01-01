import type { UseQueryResult } from "@tanstack/react-query";
import { type ReactNode, useState } from "react";

import { AutoHeight } from "@/components/AutoHeight";
import {
  Alert,
  Skeleton,
  SortableHead,
  type SortDirection,
  Table,
  TableBody,
  TableCell,
  TableEmpty,
  TableHead,
  TableHeader,
  TableRow,
} from "@reidmason/ui";

const rowFade = "motion-safe:animate-[swap-in_350ms_cubic-bezier(0.22,1,0.36,1)_both]";

export interface RecordColumn<T> {
  label: string;
  /** Without this, the column can't be sorted by. */
  compare?: (a: T, b: T) => number;
  cell: (record: T) => ReactNode;
  className?: string;
}

interface RecordTableProps<T> {
  name: string;
  records: UseQueryResult<T[]>;
  columns: RecordColumn<T>[];
  empty: string;
  loadError: string;
}

/** Shows records in the order given until the user sorts them. */
export function RecordTable<T extends { id: number }>({ name, records, columns, empty, loadError }: RecordTableProps<T>) {
  const [sort, setSort] = useState<{ label: string; direction: SortDirection } | null>(null);

  const toggleSort = (label: string) =>
    setSort((current) => ({ label, direction: current?.label === label && current.direction === "ascending" ? "descending" : "ascending" }));

  const sorted = (data: T[]) => {
    const column = columns.find(({ label }) => label === sort?.label);
    const compare = column?.compare;
    if (!compare) return data;
    const order = sort?.direction === "descending" ? -1 : 1;
    return [...data].sort((a, b) => order * compare(a, b));
  };

  if (records.isError) return <Alert variant="destructive">{loadError}</Alert>;
  return (
    <AutoHeight>
      <Table aria-label={name}>
        <TableHeader>
          <TableRow>
            {columns.map(({ label, compare }) =>
              compare ? (
                <SortableHead key={label} sort={sort?.label === label ? sort.direction : undefined} onSort={() => toggleSort(label)}>
                  {label}
                </SortableHead>
              ) : (
                <TableHead key={label}>{label}</TableHead>
              ),
            )}
          </TableRow>
        </TableHeader>
        <TableBody>
          {records.isPending && (
            <TableRow>
              <TableCell colSpan={columns.length}>
                <div role="status" aria-label={`Loading ${name}`}>
                  <Skeleton className="h-5 w-full" />
                </div>
              </TableCell>
            </TableRow>
          )}
          {records.data?.length === 0 && <TableEmpty colSpan={columns.length}>{empty}</TableEmpty>}
          {sorted(records.data ?? []).map((record) => (
            <TableRow key={record.id} className={rowFade}>
              {columns.map(({ label, cell, className }) => (
                <TableCell key={label} className={className}>
                  {cell(record)}
                </TableCell>
              ))}
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </AutoHeight>
  );
}
