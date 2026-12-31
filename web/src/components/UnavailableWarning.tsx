import type { ReactNode } from "react";

import { type UnavailableMediaSource, useMediaSources } from "@/api";
import { AppLink } from "@/components/AppLink";
import { Alert } from "@reidmason/ui";

const urlsOf = (sources: UnavailableMediaSource[]) => sources.map((s) => s.url).join(", ");

export function UnavailableWarning({ sources, children }: { sources: UnavailableMediaSource[]; children?: ReactNode }) {
  const current = useMediaSources(true).data ?? [];
  if (sources.length === 0) return null;
  const stillExpired = (s: UnavailableMediaSource) => s.needsSignIn && current.some((c) => c.id === s.id && c.needsSignIn);
  const expired = sources.filter(stillExpired);
  const unreadable = sources.filter((s) => !stillExpired(s));
  return (
    <Alert variant="warning">
      {unreadable.length > 0 && `Could not read ${urlsOf(unreadable)}. `}
      {expired.length > 0 && (
        <span>
          Could not read {urlsOf(expired)} because the sign-in has expired. <AppLink to="/media-sources">Sign in again</AppLink>.{" "}
        </span>
      )}
      {children}
    </Alert>
  );
}
