import { Heading, PageHeader, Separator, Text } from "@reidmason/ui";

import { AniListLink } from "@/components/AniListLink";
import { Maintenance } from "@/components/Maintenance";
import { ScheduledSync } from "@/components/ScheduledSync";

export function Settings() {
  return (
    <>
      <PageHeader title="Settings" description="Where your watch progress is tracked, and how often it syncs." />
      <section className="flex flex-col gap-3">
        <Heading level={2}>AniList account</Heading>
        <Text tone="muted" size="sm">
          Your AniList list must be public so Plex Ani Sync can read it.
        </Text>
        <AniListLink returnTo="settings" />
      </section>
      <Separator className="my-8" />
      <section className="flex flex-col gap-3">
        <Heading level={2}>Scheduled sync</Heading>
        <ScheduledSync />
      </section>
      <Separator className="my-8" />
      <section className="flex flex-col gap-3">
        <Heading level={2}>Danger zone</Heading>
        <Text tone="muted" size="sm">
          Clear stored data when something looks out of date. Everything here is rebuilt on demand.
        </Text>
        <Maintenance />
      </section>
    </>
  );
}
