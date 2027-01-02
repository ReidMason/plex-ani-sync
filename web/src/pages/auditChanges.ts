import type { AuditRecord } from "@/api";
import { differingFields, entryFieldLabels, entryFieldText, statusLabel } from "@/entryValues";

export interface AuditChange {
  kind: "added" | "deleted" | "status" | "progress" | "detail";
  text: string;
}

/** Notes can be long, so they are only said to have changed. */
function detailChanges({ before, after }: NonNullable<AuditRecord["details"]>): AuditChange[] {
  if (!before || !after) return [];
  return differingFields(before, after)
    .filter((field) => field !== "status" && field !== "progress")
    .map((field) => ({
      kind: "detail",
      text: field === "notes" ? "Notes changed" : `${entryFieldLabels[field]} ${entryFieldText(before, field)} → ${entryFieldText(after, field)}`,
    }));
}

export function describeChanges({ before, after, details }: Pick<AuditRecord, "before" | "after" | "details">): AuditChange[] {
  if (!after) return [{ kind: "deleted", text: before ? `Deleted from list, was ${statusLabel(before.status)} at ${before.progress}` : "Deleted from list" }];
  if (!before) return [{ kind: "added", text: `Added to list as ${statusLabel(after.status)} at ${after.progress}` }];
  const changes: AuditChange[] = [];
  if (before.status !== after.status) changes.push({ kind: "status", text: `${statusLabel(before.status)} → ${statusLabel(after.status)}` });
  if (before.progress !== after.progress) changes.push({ kind: "progress", text: `Progress ${before.progress} → ${after.progress}` });
  return details ? [...changes, ...detailChanges(details)] : changes;
}
