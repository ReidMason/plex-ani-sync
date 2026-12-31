import type { ReactNode } from "react";

import type { UnavailableMediaSource } from "@/api";
import { AppLink } from "@/components/AppLink";
import { Alert } from "@reidmason/ui";

const urlsOf = (sources: UnavailableMediaSource[]) => sources.map((s) => s.url).join(", ");

export function UnavailableWarning({ sources, children }: { sources: UnavailableMediaSource[]; children?: ReactNode }) {
  if (sources.length === 0) return null;
  const expired = sources.filter((s) => s.needsSignIn);
  const unreadable = sources.filter((s) => !s.needsSignIn);
  return (
    <Alert variant="warning">
      {unreadable.length > 0 && <span>Could not read {urlsOf(unreadable)}. </span>}
      {expired.length > 0 && (
        <span>
          Could not read {urlsOf(expired)} because the sign-in has expired. <AppLink to="/media-sources">Sign in again</AppLink>.{" "}
        </span>
      )}
      {children}
    </Alert>
  );
}
