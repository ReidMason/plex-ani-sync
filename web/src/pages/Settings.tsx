import type { ReactNode } from "react";

import { Heading, PageHeader, Separator, Text } from "@reidmason/ui";

import { AniListLink } from "@/components/AniListLink";
import { Maintenance } from "@/components/Maintenance";
import { ScheduledSync } from "@/components/ScheduledSync";

function Section({ title, description, children }: { title: string; description?: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-3">
      <Heading level={2}>{title}</Heading>
      {description && (
        <Text tone="muted" size="sm">
          {description}
        </Text>
      )}
      {children}
    </section>
  );
}

export function Settings() {
  return (
    <>
      <PageHeader title="Settings" description="Where your watch progress is tracked, and how often it syncs." />
      <Section title="AniList account" description="Your AniList list must be public so Plex Ani Sync can read it.">
        <AniListLink returnTo="settings" />
      </Section>
      <Separator />
      <Section title="Scheduled sync">
        <ScheduledSync />
      </Section>
      <Separator />
      <Section title="Danger zone" description="Clear stored data when something looks out of date. Everything here is rebuilt on demand.">
        <Maintenance />
      </Section>
    </>
  );
}
