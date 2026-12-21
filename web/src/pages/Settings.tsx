import type { ReactNode } from "react";

import { Card, CardContent, CardDescription, CardHeader, CardTitle, PageHeader } from "@reidmason/ui";

import { AniListLink } from "@/components/AniListLink";
import { Maintenance } from "@/components/Maintenance";
import { ScheduledSync } from "@/components/ScheduledSync";

function SettingsCard({ title, description, children }: { title: string; description?: string; children: ReactNode }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle asChild>
          <h2>{title}</h2>
        </CardTitle>
        {description && <CardDescription>{description}</CardDescription>}
      </CardHeader>
      <CardContent>{children}</CardContent>
    </Card>
  );
}

export function Settings() {
  return (
    <div className="flex max-w-3xl flex-col gap-6">
      <PageHeader title="Settings" description="Where your watch progress is tracked, and how often it syncs." />
      <SettingsCard title="AniList account" description="Your AniList list must be public so Plex Ani Sync can read it.">
        <AniListLink returnTo="settings" />
      </SettingsCard>
      <SettingsCard title="Scheduled sync">
        <ScheduledSync />
      </SettingsCard>
      <Maintenance />
    </div>
  );
}
