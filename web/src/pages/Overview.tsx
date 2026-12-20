import { Link } from "@tanstack/react-router";

import { type MediaSource, type Me, useAniListStatus } from "@/api";
import { AniListSetupNotice } from "@/components/AniListSetupNotice";
import { ReSignInBanner } from "@/components/ReSignInBanner";
import { SyncActivity } from "@/components/SyncActivity";
import { Button, Card, List, ListItem, ListItemBody, ListItemLeading, PageHeader, StatusDot } from "@reidmason/ui";

export function Overview({ me, sources }: { me: Me; sources: MediaSource[] }) {
  const needsSignIn = me.plex?.needsReSignIn;
  const aniList = useAniListStatus().data;
  return (
    <>
      <PageHeader title="Overview" description="Where your watch history comes from." />
      <ReSignInBanner me={me} />
      {aniList && !aniList.authorisationAvailable && <AniListSetupNotice className="mb-8" />}
      <div className="grid gap-4 sm:grid-cols-2">
        <Card className="gap-3 p-5">
          <h2 className="text-sm font-medium text-muted-foreground">Plex account</h2>
          <p className="text-xl font-semibold">{me.plex?.username ?? "Linked"}</p>
          <p className="flex items-center gap-2 text-sm">
            <span className={`size-2 rounded-full ${needsSignIn ? "bg-destructive" : "bg-success"}`} aria-hidden="true" />
            {needsSignIn ? "Needs sign-in" : "Connected"}
          </p>
        </Card>
        <Card className="gap-3 p-5">
          <h2 className="text-sm font-medium text-muted-foreground">Media sources</h2>
          <p className="text-xl font-semibold">
            {sources.length} {sources.length === 1 ? "server" : "servers"}
          </p>
          <Link to="/media-sources" className="text-sm text-primary hover:underline">
            Manage servers
          </Link>
        </Card>
      </div>
      <List className="mt-4" empty="No media sources yet.">
        {sources.map((s) => (
          <ListItem key={s.id}>
            <ListItemLeading>
              <StatusDot variant={needsSignIn ? "warning" : "success"} role="img" aria-label={needsSignIn ? "Needs sign-in" : "Connected"} />
            </ListItemLeading>
            <ListItemBody className="truncate font-mono text-sm">{s.url}</ListItemBody>
          </ListItem>
        ))}
      </List>
      <SyncActivity />
      <div className="mt-8 flex items-center justify-between gap-4 border-t border-border pt-6">
        <p className="text-sm text-muted-foreground">Changed accounts or servers? Walk through setup again.</p>
        <Button variant="outline" asChild>
          <Link to="/setup/plex">Run setup again</Link>
        </Button>
      </div>
    </>
  );
}
