import { Link } from "@tanstack/react-router";

import { type MediaSource, type Me, plexInUse, useAniListStatus, useStoredSyncPlan } from "@/api";
import { AppLink } from "@/components/AppLink";
import { AniListSetupNotice } from "@/components/AniListSetupNotice";
import { MediaSourceKind } from "@/components/MediaSourceKind";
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
  ListItemTrailing,
  PageHeader,
  Separator,
  StatusDot,
  Text,
} from "@reidmason/ui";

export function Overview({ me, sources }: { me: Me; sources: MediaSource[] }) {
  const plex = plexInUse(me, sources);
  const needsSignIn = plex?.needsReSignIn;
  const plexStatus = needsSignIn ? "Needs sign-in" : "Connected";
  const aniList = useAniListStatus().data;
  const plan = useStoredSyncPlan().data;
  return (
    <>
      <PageHeader title="Overview" description="Sync status, recent changes and connected media servers." />
      <ReSignInBanner plex={plex} />
      {aniList && !aniList.authorisationAvailable && <AniListSetupNotice />}
      {plan && (
        <UnavailableWarning sources={plan.unavailableMediaSources}>The latest sync plan only covers your other media sources.</UnavailableWarning>
      )}
      <SyncStatus />
      <Card>
        <CardContent className="flex flex-col gap-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Heading level={2} size={4}>
              Media sources
            </Heading>
            <AppLink to="/media-sources">Manage servers</AppLink>
          </div>
          {plex && (
            <Text size="sm" className="flex items-center gap-2">
              <StatusDot variant={needsSignIn ? "warning" : "success"} role="img" aria-label={plexStatus} />
              Plex · {plex.username ?? "Linked"} · {plexStatus}
            </Text>
          )}
          <List empty="No media sources yet.">
            {sources.map((s) => (
              <ListItem key={s.id}>
                <ListItemBody className="font-mono text-sm break-all">{s.url}</ListItemBody>
                <ListItemTrailing>
                  <MediaSourceKind kind={s.kind} />
                </ListItemTrailing>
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
          <Link to="/setup/connect">Run setup again</Link>
        </Button>
      </div>
    </>
  );
}
