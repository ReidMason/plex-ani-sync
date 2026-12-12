import type { AuditRecord } from "@/api";

const statusLabels: Record<string, string> = {
  CURRENT: "Watching",
  COMPLETED: "Completed",
  PLANNING: "Planning",
  PAUSED: "Paused",
  DROPPED: "Dropped",
  REPEATING: "Repeating",
};

function statusLabel(status: string): string {
  return statusLabels[status] ?? "Unknown";
}

export interface AuditChange {
  kind: "added" | "status" | "progress";
  text: string;
}

export function describeChanges({ before, after }: Pick<AuditRecord, "before" | "after">): AuditChange[] {
  if (!before) return [{ kind: "added", text: `Added to list as ${statusLabel(after.status)} at ${after.progress}` }];
  const changes: AuditChange[] = [];
  if (before.status !== after.status) changes.push({ kind: "status", text: `${statusLabel(before.status)} → ${statusLabel(after.status)}` });
  if (before.progress !== after.progress) changes.push({ kind: "progress", text: `Progress ${before.progress} → ${after.progress}` });
  return changes;
}
