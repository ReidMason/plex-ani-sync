import { Link } from "@tanstack/react-router";

import { type MediaSource, type Me, useAniListStatus, useStoredSyncPlan } from "@/api";
import { AppLink } from "@/components/AppLink";
import { AniListSetupNotice } from "@/components/AniListSetupNotice";
import { ReSignInBanner } from "@/components/ReSignInBanner";
import { SyncActivity, SyncStatus } from "@/components/SyncActivity";
import { UnavailableWarning } from "@/components/UnavailableWarning";
import {
  Button,
  Card,
  CardContent,
  Heading,
  List,
  ListItem,
  ListItemBody,
  PageHeader,
  Separator,
  StatusDot,
  Text,
} from "@reidmason/ui";

export function Overview({ me, sources }: { me: Me; sources: MediaSource[] }) {
  const needsSignIn = me.plex?.needsReSignIn;
  const plexStatus = needsSignIn ? "Needs sign-in" : "Connected";
  const aniList = useAniListStatus().data;
  const plan = useStoredSyncPlan().data;
  return (
    <>
      <PageHeader title="Overview" description="Sync status, recent changes and connected Plex servers." />
      <ReSignInBanner me={me} />
      {aniList && !aniList.authorisationAvailable && <AniListSetupNotice />}
      {plan && (
        <UnavailableWarning sources={plan.unavailableMediaSources}>The latest sync plan only covers your other media sources.</UnavailableWarning>
      )}
      <SyncStatus />
      <Card>
        <CardContent className="flex flex-col gap-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Heading level={2} size={4}>
              Plex
            </Heading>
            <AppLink to="/media-sources">Manage servers</AppLink>
          </div>
          <Text size="sm" className="flex items-center gap-2">
            <StatusDot
              variant={needsSignIn ? "warning" : "success"}
              role="img"
              aria-label={plexStatus}
            />
            {me.plex?.username ?? "Linked"} · {plexStatus}
          </Text>
          <List empty="No media sources yet.">
            {sources.map((s) => (
              <ListItem key={s.id}>
                <ListItemBody className="font-mono text-sm break-all">{s.url}</ListItemBody>
              </ListItem>
            ))}
          </List>
        </CardContent>
      </Card>
      <SyncActivity />
      <Separator />
      <div className="flex flex-wrap items-center justify-between gap-4">
        <Text size="sm" tone="muted">
          Changed accounts or servers? Walk through setup again.
        </Text>
        <Button variant="outline" asChild>
          <Link to="/setup/plex">Run setup again</Link>
        </Button>
      </div>
    </>
  );
}
