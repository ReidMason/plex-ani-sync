import { useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";

export class Unauthenticated extends Error {}

export interface Me {
  displayName: string;
  version: string;
  plex?: { username?: string; needsReSignIn: boolean };
}

export interface MediaSource {
  id: number;
  url: string;
  kind: "plex";
}

export interface Library {
  key: string;
  title: string;
  selected: boolean;
}

interface AnimeEpisode {
  number: number;
  title: string;
  watched: boolean;
  lastWatchedAt: string | null;
}

interface AnimeMapping {
  season: number;
  firstEpisode: number;
  lastEpisode: number | null;
  anilistId: number;
  entryFirstEpisode: number;
  entryLastEpisode: number | null;
}

export interface AnimeShow {
  mediaSourceId: number;
  title: string;
  status: "mapped" | "needs_review" | "unmapped";
  reason: string;
  externalIds: Record<string, string>;
  mappings: AnimeMapping[];
  seasons: { number: number; episodes: AnimeEpisode[] }[];
}

interface Pin {
  id: number;
  code: string;
  authUrl: string;
}

const addServerErrors: Record<string, string> = {
  invalid_url: "Enter an http or https address, such as 192.168.1.5:32400",
  unreachable: "Could not reach that server. Check the address and that Plex is running",
  not_plex_server: "That address answered, but it is not a Plex server",
  no_access: "That server rejected your Plex account. Make sure you have access to it",
  already_added: "That server is already added",
  plex_not_linked: "Sign in to Plex first",
};

async function fetchMe(): Promise<Me> {
  const res = await fetch("/api/me");
  if (res.status === 401) throw new Unauthenticated();
  if (!res.ok) throw new Error(`current user failed: ${res.status}`);
  return res.json();
}

async function fetchMediaSources(): Promise<MediaSource[]> {
  const res = await fetch("/api/media-sources");
  if (!res.ok) throw new Error(`listing media sources failed: ${res.status}`);
  return res.json();
}

export async function removeMediaSource(id: number): Promise<void> {
  const res = await fetch(`/api/media-sources/${id}`, { method: "DELETE" });
  if (!res.ok) throw new Error(`Removing the server failed (${res.status})`);
}

export async function addMediaSource(url: string): Promise<MediaSource> {
  const res = await fetch("/api/media-sources", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ url }),
  });
  if (res.ok) return res.json();
  const { error } = await res.json().catch(() => ({ error: "" }));
  throw new Error(addServerErrors[error] ?? `Adding the server failed (${res.status})`);
}

export async function createPin(): Promise<Pin> {
  const res = await fetch("/api/plex/pins", { method: "POST" });
  if (!res.ok) throw new Error(`creating plex pin failed: ${res.status}`);
  return res.json();
}

export async function pollPin(pin: Pin, signal: AbortSignal): Promise<"pending" | "linked"> {
  const res = await fetch(`/api/plex/pins/${pin.id}/poll?code=${encodeURIComponent(pin.code)}`, {
    method: "POST",
    signal,
  });
  if (!res.ok) throw new Error(`polling plex pin failed: ${res.status}`);
  return (await res.json()).status;
}

const aniListErrors: Record<string, string> = {
  invalid_username: "Enter your AniList username",
  user_not_found: "AniList has no user with that name. Check the spelling",
  private_list: "That anime list is private. Make it public in your AniList settings, then try again",
  anilist_unavailable: "Could not reach AniList. Try again shortly",
};

export async function linkAniList(username: string): Promise<void> {
  const res = await fetch("/api/trackers/anilist", {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ username }),
  });
  if (res.ok) return;
  const body = await res.json().catch(() => ({ error: "" }));
  if (body.error === "throttled") throw new Error(`AniList is busy. Try again at ${new Date(body.until).toLocaleTimeString()}`);
  throw new Error(aniListErrors[body.error] ?? `Linking AniList failed (${res.status})`);
}

export async function unlinkAniList(): Promise<void> {
  const res = await fetch("/api/trackers/anilist", { method: "DELETE" });
  if (!res.ok) throw new Error(`Removing AniList failed (${res.status})`);
}

export type AniListStatus = { username: string | null; authorised: boolean; authorisationAvailable: boolean; previousUsername: string | null };

export function useAniListStatus() {
  return useQuery({
    queryKey: ["anilist"],
    queryFn: async (): Promise<AniListStatus> => {
      const res = await fetch("/api/trackers/anilist");
      if (!res.ok) throw new Error(`Could not load AniList (${res.status})`);
      return res.json();
    },
  });
}

export interface DiscoveredServer {
  id: string;
  name: string;
  owned: boolean;
  mediaSourceId: number | null;
  reachableUrl: string | null;
}

export function useDiscoveredServers() {
  return useQuery({
    queryKey: ["discovered-servers"],
    queryFn: async (): Promise<DiscoveredServer[]> => {
      const res = await fetch("/api/plex/servers");
      if (!res.ok) throw new Error(`Could not list Plex servers (${res.status})`);
      return res.json();
    },
    retry: false,
  });
}

export function useMe() {
  return useQuery({ queryKey: ["me"], queryFn: fetchMe, retry: false });
}

export function useMediaSources(enabled: boolean) {
  return useQuery({ queryKey: ["media-sources"], queryFn: fetchMediaSources, enabled });
}

export function plexIsLinked(me: Me): boolean {
  return !!me.plex && !me.plex.needsReSignIn;
}

export function useLibraries(mediaSourceId: number) {
  return useQuery({
    queryKey: ["libraries", mediaSourceId],
    queryFn: async (): Promise<Library[]> => {
      const res = await fetch(`/api/media-sources/${mediaSourceId}/libraries`);
      if (!res.ok) throw new Error(`Could not load libraries (${res.status})`);
      return res.json();
    },
  });
}

export function useHasAnimeLibraries(): boolean | undefined {
  const sources = useMediaSources(true);
  const libraries = useQueries({
    queries: (sources.data ?? []).map((source) => ({
      queryKey: ["libraries", source.id],
      queryFn: async (): Promise<Library[]> => {
        const res = await fetch(`/api/media-sources/${source.id}/libraries`);
        if (!res.ok) throw new Error(`Could not load libraries (${res.status})`);
        return res.json();
      },
    })),
  });
  if (!sources.isSuccess || libraries.some((q) => !q.isSuccess)) return undefined;
  return libraries.some((q) => q.data?.some((l) => l.selected));
}

export async function setAnimeLibraries(mediaSourceId: number, keys: string[]): Promise<void> {
  const res = await fetch(`/api/media-sources/${mediaSourceId}/anime-libraries`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ keys }),
  });
  if (!res.ok) throw new Error(`Saving libraries failed (${res.status})`);
}

export function useAnime() {
  return useQuery({
    queryKey: ["anime"],
    queryFn: async (): Promise<AnimeShow[]> => {
      const res = await fetch("/api/anime");
      if (!res.ok) throw new Error(`Could not load anime (${res.status})`);
      return res.json();
    },
  });
}

interface PlanState {
  status: string;
  progress: number;
}

export interface SyncPlan {
  changes: {
    anilistId: number;
    seasons: number[];
    title: string;
    current: PlanState | null;
    proposed: PlanState;
    reason: string;
  }[];
  skipped: { title: string; status: "needs_review" | "unmapped"; reason: string }[];
}

export interface StoredSyncPlan extends SyncPlan {
  computedAt: string;
  trigger: "scheduled" | "manual";
  outcome: "succeeded" | "failed";
  mode: ScheduleMode;
  written: number;
  failed: { anilistId: number; title: string; reason: string }[];
  notice?: "not_authorised";
}

export function useStoredSyncPlan() {
  return useQuery({
    queryKey: ["sync-plan"],
    queryFn: async (): Promise<StoredSyncPlan | null> => {
      const res = await fetch("/api/sync/plan");
      if (res.status === 404) return null;
      if (!res.ok) throw new Error(`Could not load the sync plan (${res.status})`);
      return res.json();
    },
  });
}

const syncErrors: Record<string, string> = {
  anilist_not_linked: "Link your AniList username in Settings first",
  sync_in_progress: "A sync is already running",
  user_not_found: "AniList has no user with your linked name. Check it in Settings",
  private_list: "Your AniList list is private. Make it public, then try again",
  anilist_unavailable: "Could not reach AniList. Try again shortly",
};

export async function syncNow(): Promise<SyncPlan> {
  const res = await fetch("/api/sync", { method: "POST" });
  if (res.ok) return res.json();
  const body = await res.json().catch(() => ({ error: "" }));
  if (body.error === "throttled") throw new Error(`AniList is busy. Try again at ${new Date(body.until).toLocaleTimeString()}`);
  throw new Error(syncErrors[body.error] ?? `Sync failed (${res.status})`);
}

export interface ApplyItem {
  anilistId: number;
  status: string;
  progress: number;
}

export interface ApplyResult {
  anilistId: number;
  result: "synced" | "failed" | "not_attempted";
  reason?: string;
}

const applyErrors: Record<string, string> = {
  anilist_not_authorised: "Authorise AniList to sync changes",
  sync_in_progress: "A sync is already running",
  invalid_status: "That status is not valid on AniList",
  invalid_progress: "That progress is outside the episodes AniList has for this entry",
  invalid_items: "Nothing valid to sync",
};

export async function applySync(items: ApplyItem[]): Promise<{ results: ApplyResult[]; until?: string }> {
  const res = await fetch("/api/sync/apply", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ items }),
  });
  if (res.ok) return res.json();
  const body = await res.json().catch(() => ({ error: "" }));
  throw new Error(applyErrors[body.error] ?? `Sync failed (${res.status})`);
}

interface AuditState {
  status: string;
  progress: number;
}

export interface AuditRecord {
  id: number;
  anilistId: number;
  title: string;
  trigger: "manual" | "scheduled";
  createdAt: string;
  before: AuditState | null;
  after: AuditState;
  outcome: "succeeded" | "failed" | "not_attempted";
}

export function useAuditRecords() {
  return useQuery({
    queryKey: ["audit-records"],
    queryFn: async (): Promise<AuditRecord[]> => {
      const res = await fetch("/api/audit-records");
      if (!res.ok) throw new Error(`listing audit records failed: ${res.status}`);
      return res.json();
    },
  });
}

export type ScheduleMode = "dry_run" | "apply";
export type Schedule = { enabled: boolean; mode: ScheduleMode; timezone: string; nextRunAt?: string };

export function useSchedule() {
  return useQuery({
    queryKey: ["schedule"],
    queryFn: async (): Promise<Schedule> => {
      const res = await fetch("/api/schedule");
      if (!res.ok) throw new Error(`Could not load the schedule (${res.status})`);
      return res.json();
    },
  });
}

export async function saveSchedule(enabled: boolean, mode: ScheduleMode): Promise<void> {
  const res = await fetch("/api/schedule", {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ enabled, mode }),
  });
  if (!res.ok) throw new Error(`Saving the schedule failed (${res.status})`);
}

export interface ActivityEvent {
  type: "started" | "reading_plex" | "reading_anilist" | "change_written" | "change_failed" | "finished" | "failed";
  at: string;
  trigger?: "scheduled" | "manual";
  mode?: "dry_run" | "apply";
  title?: string;
  changes?: number;
  written?: number;
  failed?: number;
  reason?: string;
  until?: string;
}

export function useRunActivity(): ActivityEvent[] {
  const queryClient = useQueryClient();
  const [events, setEvents] = useState<ActivityEvent[]>([]);
  useEffect(() => {
    const source = new EventSource("/api/sync/activity");
    source.onmessage = (m) => {
      const e: ActivityEvent = JSON.parse(m.data);
      setEvents((prev) => (e.type === "started" ? [e] : [...prev, e]));
      if (e.type === "finished" || e.type === "failed") {
        void queryClient.invalidateQueries({ queryKey: ["sync-plan"] });
        void queryClient.invalidateQueries({ queryKey: ["audit-records"] });
      }
    };
    return () => source.close();
  }, [queryClient]);
  return events;
}

export type MaintenanceAction = "anilist-metadata" | "sync-caches" | "mapping-dataset" | "sync-plan";

const maintenanceRequests: Record<MaintenanceAction, { method: string; url: string; failure: string }> = {
  "anilist-metadata": { method: "DELETE", url: "/api/maintenance/anilist-metadata", failure: "Clearing the AniList metadata failed" },
  "sync-caches": { method: "DELETE", url: "/api/maintenance/sync-caches", failure: "Clearing the sync caches failed" },
  "mapping-dataset": { method: "POST", url: "/api/maintenance/mapping-dataset/refresh", failure: "Refreshing the mapping dataset failed" },
  "sync-plan": { method: "DELETE", url: "/api/sync/plan", failure: "Clearing the sync plan failed" },
};

export async function runMaintenance(action: MaintenanceAction): Promise<void> {
  const { method, url, failure } = maintenanceRequests[action];
  const res = await fetch(url, { method });
  if (!res.ok) throw new Error(`${failure} (${res.status})`);
}
