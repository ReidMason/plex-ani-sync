import { Alert, InlineCode } from "@reidmason/ui";

export function AniListSetupNotice() {
  return (
    <Alert variant="info">
      AniList authorisation isn't set up on this server, so your list can only be read. Ask the operator to set{" "}
      <InlineCode>ANILIST_CLIENT_ID</InlineCode> and <InlineCode>ANILIST_CLIENT_SECRET</InlineCode>. The README explains how to register the
      AniList client.
    </Alert>
  );
}
