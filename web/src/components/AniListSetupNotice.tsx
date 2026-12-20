import { Alert } from "@reidmason/ui";

export function AniListSetupNotice({ className = "" }: { className?: string }) {
  return (
    <Alert variant="info" className={className}>
      AniList authorisation isn't set up on this server, so your list can only be read. Ask the operator to set{" "}
      <code>ANILIST_CLIENT_ID</code> and <code>ANILIST_CLIENT_SECRET</code>. The README explains how to register the AniList client.
    </Alert>
  );
}
