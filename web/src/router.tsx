import { Navigate, Outlet, createRootRoute, createRoute, createRouter, useLocation } from "@tanstack/react-router";
import { useEffect, useState } from "react";

import { Unauthenticated, plexIsLinked, useMe, useMediaSources } from "@/api";
import { AppShell } from "@/components/AppShell";
import { type Kind, kindNames } from "@/components/MediaSourceKind";
import { Spinner, Text } from "@reidmason/ui";
import { ChooseKind, ConnectServer } from "@/pages/AddMediaSource";
import { Anime } from "@/pages/Anime";
import { AuditLog } from "@/pages/AuditLog";
import { Backups } from "@/pages/Backups";
import { MediaSources } from "@/pages/MediaSources";
import { Mirror } from "@/pages/Mirror";
import { Overview } from "@/pages/Overview";
import { Restore } from "@/pages/Restore";
import { Settings } from "@/pages/Settings";
import { Sync } from "@/pages/Sync";
import { SetupAniList, SetupAnimeLibraries, SetupChooseKind, SetupConnect, SetupServers } from "@/pages/Setup";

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

function kindSearch({ kind }: Record<string, unknown>): { kind?: Kind } {
  return typeof kind === "string" && kind in kindNames ? { kind: kind as Kind } : {};
}

function backupSearch({ backup }: Record<string, unknown>): { backup?: number } {
  return typeof backup === "number" ? { backup } : {};
}

const rootRoute = createRootRoute({ component: Gate });
const overviewRoute = createRoute({ getParentRoute: () => rootRoute, path: "/", component: () => <Page page="overview" /> });
const mappingsRoute = createRoute({ getParentRoute: () => rootRoute, path: "/mappings", component: Anime });
const mediaSourcesRoute = createRoute({ getParentRoute: () => rootRoute, path: "/media-sources", component: () => <Page page="media-sources" /> });
const addMediaSourceRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/media-sources/add",
  validateSearch: kindSearch,
  component: AddMediaSource,
});
const setupConnectRoute = createRoute({ getParentRoute: () => rootRoute, path: "/setup/connect", validateSearch: kindSearch, component: SetupConnectPage });
const setupServersRoute = createRoute({ getParentRoute: () => rootRoute, path: "/setup/servers", component: () => <Page page="setup-servers" /> });
const syncRoute = createRoute({ getParentRoute: () => rootRoute, path: "/sync", component: Sync });
const mirrorRoute = createRoute({ getParentRoute: () => rootRoute, path: "/mirror", component: Mirror });
const backupsRoute = createRoute({ getParentRoute: () => rootRoute, path: "/backups", component: Backups });
const restoreRoute = createRoute({ getParentRoute: () => rootRoute, path: "/backups/restore", validateSearch: backupSearch, component: RestorePage });
const auditRoute = createRoute({ getParentRoute: () => rootRoute, path: "/audit", component: AuditLog });
const settingsRoute = createRoute({ getParentRoute: () => rootRoute, path: "/settings", component: Settings });
const setupAniListRoute = createRoute({ getParentRoute: () => rootRoute, path: "/setup/anilist", component: SetupAniList });

export const router = createRouter({
  routeTree: rootRoute.addChildren([overviewRoute, mappingsRoute, syncRoute, mirrorRoute, backupsRoute, restoreRoute, auditRoute, mediaSourcesRoute, addMediaSourceRoute, settingsRoute, setupConnectRoute, setupServersRoute, setupAniListRoute]),
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}

type PageName = "overview" | "media-sources" | "setup-servers";

function Gate() {
  const me = useMe();
  const sources = useMediaSources(true);
  const { pathname } = useLocation();
  const unauthenticated = me.error instanceof Unauthenticated;
  useEffect(() => {
    if (unauthenticated) window.location.assign("/auth/login");
  }, [unauthenticated]);

  if (me.isError) return <Splash>{unauthenticated ? "Signing in…" : "Server is unreachable"}</Splash>;
  if (sources.isError) return <Splash>Could not load media sources</Splash>;
  if (!me.isSuccess || !sources.isSuccess) {
    return pathname.startsWith("/setup") ? <Splash loading>Loading</Splash> : <AppShell me={me.data} />;
  }

  const connected = plexIsLinked(me.data) || sources.data.some((s) => s.kind === "jellyfin");
  const setupStep = connected ? "/setup/servers" : "/setup/connect";
  const inSetup = pathname.startsWith("/setup");
  const onAniListStep = connected && pathname === "/setup/anilist";
  const mayStayWithoutSources = pathname === setupStep || pathname.startsWith("/backups") || pathname.startsWith("/media-sources");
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
    case "setup-servers":
      return plexIsLinked(me) ? <SetupServers sources={sources} /> : <SetupAnimeLibraries me={me} sources={sources} />;
  }
}

function AddMediaSource() {
  const { kind } = addMediaSourceRoute.useSearch();
  const me = useMe().data;
  const sources = useMediaSources(false).data;
  if (!me || !sources) return null;
  return kind ? <ConnectServer key={kind} kind={kind} me={me} sources={sources} /> : <ChooseKind />;
}

function RestorePage() {
  const { backup } = restoreRoute.useSearch();
  return <Restore backupId={backup} />;
}

function SetupConnectPage() {
  const { kind } = setupConnectRoute.useSearch();
  return kind ? <SetupConnect kind={kind} /> : <SetupChooseKind />;
}
