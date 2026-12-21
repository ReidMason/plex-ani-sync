import { Tooltip } from "@reidmason/ui";

const units = [
  ["year", 31536000],
  ["month", 2592000],
  ["day", 86400],
  ["hour", 3600],
  ["minute", 60],
] as const;

function relativeTime(date: Date, now = Date.now()) {
  const seconds = Math.round((date.getTime() - now) / 1000);
  const formatter = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" });
  for (const [unit, size] of units) {
    if (Math.abs(seconds) >= size) return formatter.format(Math.round(seconds / size), unit);
  }
  return "just now";
}

export function Time({ value }: { value: string }) {
  const date = new Date(value);
  return (
    <Tooltip content={date.toLocaleString()}>
      <time dateTime={value} tabIndex={0}>
        {relativeTime(date)}
      </time>
    </Tooltip>
  );
}
