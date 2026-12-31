import type { ReactNode } from "react";

import type { UnavailableMediaSource } from "@/api";
import { Alert } from "@reidmason/ui";

export function UnavailableWarning({ sources, children }: { sources: UnavailableMediaSource[]; children?: ReactNode }) {
  if (sources.length === 0) return null;
  return (
    <Alert variant="warning">
      Could not read {sources.map((s) => s.url).join(", ")}. {children}
    </Alert>
  );
}
