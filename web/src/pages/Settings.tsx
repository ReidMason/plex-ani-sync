import { AniListLink } from "@/components/AniListLink";
import { Maintenance } from "@/components/Maintenance";
import { PageHeader } from "@/components/PageHeader";
import { ScheduledSync } from "@/components/ScheduledSync";
import { Card } from "@/components/ui/card";

export function Settings() {
  return (
    <>
      <PageHeader title="Settings" description="Where your watch progress is tracked. Your AniList list must be public." />
      <Card className="p-5">
        <AniListLink returnTo="settings" />
      </Card>
      <Card className="mt-4 p-5">
        <ScheduledSync />
      </Card>
      <Card className="mt-4 p-5">
        <Maintenance />
      </Card>
    </>
  );
}
