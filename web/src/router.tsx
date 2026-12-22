import { Navigate, Outlet, createRootRoute, createRoute, createRouter, useLocation } from "@tanstack/react-router";
import { useEffect, useState } from "react";

import { useQuery } from "@tanstack/react-query";

import { Unauthenticated, aniListStatusQuery, plexIsLinked, scheduleQuery, useMe, useMediaSources } from "@/api";
import { AppShell } from "@/components/AppShell";
import { Spinner, Text } from "@reidmason/ui";
import { Anime } from "@/pages/Anime";
import { AuditLog } from "@/pages/AuditLog";
import { MediaSources } from "@/pages/MediaSources";
import { Overview } from "@/pages/Overview";
import { Settings } from "@/pages/Settings";
import { Sync } from "@/pages/Sync";
import { SetupAniList, SetupPlex, SetupServers } from "@/pages/Setup";

function Splash({ children, loading }: { children: string; loading?: boolean }) {
  const [visible, setVisible] = useState(!loading);
  useEffect(() => {
    if (!loading) return;
    const timer = setTimeout(() => setVisible(true), 400);
    return () => clearTimeout(timer);
  }, [loading]);

  return (
    <main className="flex min-h-screen items-center justify-center gap-3 text-muted-foreground">
      {visible && (
        <>
          {loading && <Spinner size="lg" label="Loading" />}
          <Text>{children}</Text>
        </>
      )}
    </main>
  );
}

const rootRoute = createRootRoute({ component: Gate });
const overviewRoute = createRoute({ getParentRoute: () => rootRoute, path: "/", component: () => <Page page="overview" /> });
const mappingsRoute = createRoute({ getParentRoute: () => rootRoute, path: "/mappings", component: Anime });
const mediaSourcesRoute = createRoute({ getParentRoute: () => rootRoute, path: "/media-sources", component: () => <Page page="media-sources" /> });
const setupPlexRoute = createRoute({ getParentRoute: () => rootRoute, path: "/setup/plex", component: () => <Page page="setup-plex" /> });
const setupServersRoute = createRoute({ getParentRoute: () => rootRoute, path: "/setup/servers", component: () => <Page page="setup-servers" /> });
const syncRoute = createRoute({ getParentRoute: () => rootRoute, path: "/sync", component: Sync });
const auditRoute = createRoute({ getParentRoute: () => rootRoute, path: "/audit", component: AuditLog });
const settingsRoute = createRoute({ getParentRoute: () => rootRoute, path: "/settings", component: Settings });
const setupAniListRoute = createRoute({ getParentRoute: () => rootRoute, path: "/setup/anilist", component: SetupAniList });

export const router = createRouter({
  routeTree: rootRoute.addChildren([overviewRoute, mappingsRoute, syncRoute, auditRoute, mediaSourcesRoute, settingsRoute, setupPlexRoute, setupServersRoute, setupAniListRoute]),
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}

type PageName = "overview" | "media-sources" | "setup-plex" | "setup-servers";

function Gate() {
  const me = useMe();
  const sources = useMediaSources(me.isSuccess);
  const { pathname } = useLocation();
  const unauthenticated = me.error instanceof Unauthenticated;
  const onSettings = pathname === "/settings";
  const schedule = useQuery({ ...scheduleQuery, enabled: onSettings, retry: false, retryOnMount: false });
  const aniList = useQuery({ ...aniListStatusQuery, enabled: onSettings, retry: false, retryOnMount: false });
  const [pageDataSettled, setPageDataSettled] = useState(false);
  const pageDataPending = onSettings && !pageDataSettled && (schedule.isPending || aniList.isPending);
  const settledNow = onSettings && !schedule.isPending && !aniList.isPending;
  useEffect(() => {
    if (settledNow) setPageDataSettled(true);
  }, [settledNow]);

  useEffect(() => {
    if (unauthenticated) window.location.assign("/auth/login");
  }, [unauthenticated]);

  if (me.isError) return <Splash>{unauthenticated ? "Signing in…" : "Server is unreachable"}</Splash>;
  if (sources.isError) return <Splash>Could not load media sources</Splash>;
  if (!me.isSuccess || !sources.isSuccess || pageDataPending) return <Splash loading>Loading</Splash>;

  const linked = plexIsLinked(me.data);
  const setupStep = linked ? "/setup/servers" : "/setup/plex";
  const inSetup = pathname.startsWith("/setup");
  const onAniListStep = linked && pathname === "/setup/anilist";
  const mayStayWithoutSources = pathname === setupStep || pathname === "/media-sources";
  if (sources.data.length === 0 ? !mayStayWithoutSources : inSetup && pathname !== setupStep && !onAniListStep) {
    return <Navigate to={setupStep} replace />;
  }

  return inSetup ? <Outlet /> : <AppShell me={me.data} />;
}

function Page({ page }: { page: PageName }) {
  const me = useMe().data;
  const sources = useMediaSources(false).data;
  if (!me || !sources) return null;
  switch (page) {
    case "overview":
      return <Overview me={me} sources={sources} />;
    case "media-sources":
      return <MediaSources me={me} sources={sources} />;
    case "setup-plex":
      return <SetupPlex />;
    case "setup-servers":
      return <SetupServers sources={sources} />;
  }
}
