import { AniListLink } from "@/components/AniListLink";
import { Maintenance } from "@/components/Maintenance";
import { PageHeader } from "@/components/PageHeader";
import { ScheduledSync } from "@/components/ScheduledSync";
import { SettingsSection } from "@/components/SettingsSection";

export function Settings() {
  return (
    <>
      <PageHeader title="Settings" description="Where your watch progress is tracked, and how often it syncs." />
      <SettingsSection title="AniList account" description="Your AniList list must be public so Plex Ani Sync can read it.">
        <AniListLink returnTo="settings" />
      </SettingsSection>
      <SettingsSection title="Scheduled sync">
        <ScheduledSync />
      </SettingsSection>
      <SettingsSection
        title="Danger zone"
        danger
        description="Clear stored data when something looks out of date. Everything here is rebuilt on demand."
      >
        <Maintenance />
      </SettingsSection>
    </>
  );
}
