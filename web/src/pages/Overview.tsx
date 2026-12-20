import { Link } from "@tanstack/react-router";

import { type MediaSource, type Me, useAniListStatus } from "@/api";
import { AniListSetupNotice } from "@/components/AniListSetupNotice";
import { ReSignInBanner } from "@/components/ReSignInBanner";
import { SyncActivity } from "@/components/SyncActivity";
import {
  Button,
  Card,
  CardContent,
  Heading,
  List,
  ListItem,
  ListItemBody,
  ListItemLeading,
  PageHeader,
  Separator,
  StatusDot,
  Text,
} from "@reidmason/ui";

export function Overview({ me, sources }: { me: Me; sources: MediaSource[] }) {
  const needsSignIn = me.plex?.needsReSignIn;
  const aniList = useAniListStatus().data;
  return (
    <>
      <PageHeader title="Overview" description="Where your watch history comes from." />
      <ReSignInBanner me={me} />
      {aniList && !aniList.authorisationAvailable && <AniListSetupNotice />}
      <div className="grid gap-4 sm:grid-cols-2">
        <Card>
          <CardContent className="flex flex-col gap-2">
            <Heading level={2} size={4}>
              Plex account
            </Heading>
            <Text size="lead">{me.plex?.username ?? "Linked"}</Text>
            <Text size="sm" className="flex items-center gap-2">
              <StatusDot variant={needsSignIn ? "warning" : "success"} aria-hidden="true" />
              {needsSignIn ? "Needs sign-in" : "Connected"}
            </Text>
          </CardContent>
        </Card>
        <Card>
          <CardContent className="flex flex-col gap-2">
            <Heading level={2} size={4}>
              Media sources
            </Heading>
            <Text size="lead">
              {sources.length} {sources.length === 1 ? "server" : "servers"}
            </Text>
            <Link to="/media-sources" className="text-sm text-primary hover:underline">
              Manage servers
            </Link>
          </CardContent>
        </Card>
      </div>
      <List empty="No media sources yet.">
        {sources.map((s) => (
          <ListItem key={s.id}>
            <ListItemLeading>
              <StatusDot
                variant={needsSignIn ? "warning" : "success"}
                role="img"
                aria-label={needsSignIn ? "Needs sign-in" : "Connected"}
              />
            </ListItemLeading>
            <ListItemBody className="font-mono text-sm break-all">{s.url}</ListItemBody>
          </ListItem>
        ))}
      </List>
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
