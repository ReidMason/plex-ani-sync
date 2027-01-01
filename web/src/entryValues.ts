import type { EntryField, EntryValues, FuzzyDate } from "@/api";

const statusLabels: Record<string, string> = {
  CURRENT: "Watching",
  COMPLETED: "Completed",
  PLANNING: "Planning",
  PAUSED: "Paused",
  DROPPED: "Dropped",
  REPEATING: "Repeating",
};

export const statusLabel = (status: string) => statusLabels[status] ?? "Unknown";

export const entryFieldLabels: Record<EntryField, string> = {
  status: "Status",
  progress: "Progress",
  score: "Score",
  rewatches: "Rewatches",
  priority: "Priority",
  private: "Private",
  hiddenFromStatusLists: "Hidden from status lists",
  notes: "Notes",
  customLists: "Custom lists",
  advancedScores: "Advanced scores",
  startedAt: "Started",
  completedAt: "Finished",
};

const entryFields = Object.keys(entryFieldLabels) as EntryField[];

const nothing = "none";
const twoDigits = (n?: number) => (n === undefined ? "??" : String(n).padStart(2, "0"));

function dateText(date?: FuzzyDate) {
  if (!date) return nothing;
  const parts = [date.year === undefined ? "????" : String(date.year)];
  if (date.month !== undefined || date.day !== undefined) parts.push(twoDigits(date.month));
  if (date.day !== undefined) parts.push(twoDigits(date.day));
  return parts.join("-");
}

export function entryFieldText(values: EntryValues, field: EntryField): string {
  switch (field) {
    case "status":
      return statusLabel(values.status);
    case "progress":
      return String(values.progress);
    case "score":
      return values.score ? `${values.score} of 100` : nothing;
    case "private":
    case "hiddenFromStatusLists":
      return values[field] ? "Yes" : "No";
    case "customLists":
      return values.customLists?.join(", ") || nothing;
    case "advancedScores":
      return (
        Object.entries(values.advancedScores ?? {})
          .map(([name, score]) => `${name} ${score}`)
          .join(", ") || nothing
      );
    case "startedAt":
    case "completedAt":
      return dateText(values[field]);
    default:
      return String(values[field] || nothing);
  }
}

const isHeld = (values: EntryValues, field: EntryField) => field === "status" || field === "progress" || Boolean(values[field]);

/** The fields that say something, as most entries have little more than a status and progress. */
export const heldFields = (values: EntryValues) => entryFields.filter((field) => isHeld(values, field));

export const differingFields = (a: EntryValues, b: EntryValues) => entryFields.filter((field) => entryFieldText(a, field) !== entryFieldText(b, field));
