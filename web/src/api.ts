import { type QueryClient, useMutation, useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";

import { refreshSignIn } from "@/refresh";

export class Unauthenticated extends Error {}
class AlreadyRemoved extends Error {}
export class QuickConnectDisabled extends Error {}

export interface Me {
  displayName: string;
  version: string;
  plex?: { username?: string; needsReSignIn: boolean };
}

export interface MediaSource {
  id: number;
  url: string;
  kind: "plex" | "jellyfin";
}

export interface MediaSourceStatus extends MediaSource {
  needsSignIn: boolean;
}

/** Which way watches go between a server and the others in Mirror. */
export type MirrorDirection = "off" | "both_ways" | "copy_from" | "copy_to";

export interface ListedMediaSource extends MediaSourceStatus {
  mirrorDirection: MirrorDirection;
}

export interface Library {
  key: string;
  title: string;
  selected: boolean;
  mirrored: boolean;
  missing: boolean;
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
  mediaSources: MediaSource[];
  title: string;
  status: "mapped" | "needs_review" | "unmapped";
  reason: string;
  externalIds: Record<string, string>;
  mappings: AnimeMapping[];
  seasons: { number: number; episodes: AnimeEpisode[] }[];
}

interface AnimeList {
  shows: AnimeShow[];
  unavailableMediaSources: MediaSourceStatus[];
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

const jellyfinErrors: Record<string, string> = {
  not_found: "That server is no longer one of your media sources. Reload the page",
  invalid_url: "Enter an http or https address, such as 192.168.1.5:8096",
  unreachable: "Could not reach that server. Check the address and that Jellyfin is running",
  not_jellyfin_server: "That address answered, but not as a Jellyfin server. If it redirects, enter the address it leads to",
  jellyfin_too_old: "That server is older than Jellyfin 12.0. Upgrade it, then try again",
  jellyfin_setup_unfinished: "That Jellyfin server hasn't been set up yet. Finish its setup, then try again",
  wrong_credentials: "Jellyfin rejected that username or password",
  quick_connect_disabled: "Quick Connect is turned off on that server. Use a password instead",
  quick_connect_expired: "That code has expired. Get a new one to try again",
  no_access: "Jellyfin refused that user. Check the user is enabled and allowed to connect from here",
  already_added: "That server is already added",
};

interface RequestOptions {
  method?: string;
  body?: unknown;
  /** Sent as it is, instead of a body. */
  file?: Blob;
  signal?: AbortSignal;
  failure: string;
  explain?: (res: Response) => Promise<Error>;
}

async function request(url: string, { method, body, file, signal, failure, explain }: RequestOptions): Promise<Response> {
  const res = await fetch(url, {
    method,
    signal,
    ...(file && { headers: { "Content-Type": "application/gzip" }, body: file }),
    ...(body !== undefined && { headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }),
  });
  if (res.ok) return res;
  throw explain ? await explain(res) : new Error(`${failure} (${res.status})`);
}

async function requestJSON<T>(url: string, options: RequestOptions): Promise<T> {
  return (await request(url, options)).json();
}

function explainWith(errors: Record<string, string>, failure: string, { throttled = false } = {}) {
  return async (res: Response) => {
    const body = await res.json().catch(() => ({ error: "" }));
    if (throttled && body.error === "throttled") return new Error(`AniList is busy. Try again at ${new Date(body.until).toLocaleTimeString()}`);
    return new Error(errors[body.error] ?? `${failure} (${res.status})`);
  };
}

async function fetchMe(): Promise<Me> {
  const failure = "Current user failed";
  return requestJSON("/api/me", {
    failure,
    explain: async (res) => (res.status === 401 ? new Unauthenticated() : new Error(`${failure} (${res.status})`)),
  });
}

function fetchMediaSources(): Promise<ListedMediaSource[]> {
  return requestJSON("/api/media-sources", { failure: "Listing media sources failed" });
}

export async function removeMediaSource(id: number): Promise<void> {
  await request(`/api/media-sources/${id}`, {
    method: "DELETE",
    failure: "Removing the server failed",
    explain: async (res) => (res.status === 404 ? new AlreadyRemoved() : new Error(`Removing the server failed (${res.status})`)),
  }).catch((err: unknown) => {
    if (!(err instanceof AlreadyRemoved)) throw err;
  });
}

export function addMediaSource(url: string): Promise<MediaSource> {
  return requestJSON("/api/media-sources", {
    method: "POST",
    body: { url },
    failure: "Adding the server failed",
    explain: explainWith(addServerErrors, "Adding the server failed"),
  });
}

// A server to add, or the Jellyfin Media Source to sign in to again.
export type JellyfinTarget = { url: string } | { mediaSourceId: number };

const jellyfinPath = "/api/media-sources/jellyfin";

function explainJellyfin(failure: string) {
  return async (res: Response) => {
    const { error } = await res.clone().json().catch(() => ({ error: "" }));
    return error === "quick_connect_disabled" ? new QuickConnectDisabled(jellyfinErrors[error]) : explainWith(jellyfinErrors, failure)(res);
  };
}

function jellyfinRequest<T>(target: JellyfinTarget, action: string, failure: string, options: { body?: object; signal?: AbortSignal; explain?: RequestOptions["explain"] } = {}) {
  const isNew = "url" in target;
  return requestJSON<T>(`${isNew ? jellyfinPath : `${jellyfinPath}/${target.mediaSourceId}`}${action}`, {
    method: "POST",
    explain: explainJellyfin(failure),
    ...options,
    body: isNew ? { url: target.url, ...options.body } : options.body,
    failure,
  });
}

export function signInToJellyfin(target: JellyfinTarget, credentials: { username: string; password: string }): Promise<MediaSource> {
  return "url" in target
    ? jellyfinRequest(target, "", "Adding the server failed", { body: credentials })
    : jellyfinRequest(target, "/sign-in", "Signing in failed", { body: credentials });
}

export interface JellyfinServer {
  url: string;
  quickConnectEnabled: boolean;
}

export function checkJellyfinServer(target: JellyfinTarget): Promise<JellyfinServer> {
  return jellyfinRequest(target, "/check", "Checking the server failed");
}

export function startQuickConnect(target: JellyfinTarget): Promise<{ code: string; request: string }> {
  return jellyfinRequest(target, "/quick-connect", "Getting a code failed");
}

class TemporarilyUnreachable extends Error {}

export async function pollQuickConnect(target: JellyfinTarget, request: string, signal: AbortSignal): Promise<"pending" | "approved" | "unreachable"> {
  const failure = "Checking the code failed";
  try {
    const body = await jellyfinRequest<{ status: "pending" | "approved" }>(target, "/quick-connect/poll", failure, {
      body: { request },
      signal,
      explain: async (res) => ([502, 503, 504].includes(res.status) ? new TemporarilyUnreachable() : explainJellyfin(failure)(res)),
    });
    return body.status;
  } catch (err) {
    if (err instanceof TemporarilyUnreachable || err instanceof TypeError) return "unreachable";
    throw err;
  }
}

export function createPin(): Promise<Pin> {
  return requestJSON("/api/plex/pins", { method: "POST", failure: "Creating the Plex pin failed" });
}

export async function pollPin(pin: Pin, signal: AbortSignal): Promise<"pending" | "linked"> {
  const body = await requestJSON<{ status: "pending" | "linked" }>(`/api/plex/pins/${pin.id}/poll?code=${encodeURIComponent(pin.code)}`, {
    method: "POST",
    signal,
    failure: "Polling the Plex pin failed",
  });
  return body.status;
}

const aniListErrors: Record<string, string> = {
  invalid_username: "Enter your AniList username",
  user_not_found: "AniList has no user with that name. Check the spelling",
  private_list: "That anime list is private. Make it public in your AniList settings, then try again",
  anilist_unavailable: "Could not reach AniList. Try again shortly",
};

export async function linkAniList(username: string): Promise<void> {
  await request("/api/trackers/anilist", {
    method: "PUT",
    body: { username },
    failure: "Linking AniList failed",
    explain: explainWith(aniListErrors, "Linking AniList failed", { throttled: true }),
  });
}

export async function unlinkAniList(): Promise<void> {
  await request("/api/trackers/anilist", { method: "DELETE", failure: "Removing AniList failed" });
}

export type AniListStatus = { username: string | null; authorised: boolean; authorisationAvailable: boolean; previousUsername: string | null };

export function useAniListStatus() {
  return useQuery({
    queryKey: ["anilist"],
    queryFn: (): Promise<AniListStatus> => requestJSON("/api/trackers/anilist", { failure: "Could not load AniList" }),
  });
}

export interface ServerConnection {
  url: string;
  local: boolean;
  reachable: boolean;
}

export interface DiscoveredServer {
  id: string;
  name: string;
  owned: boolean;
  mediaSourceId: number | null;
  mediaSourceUrl: string | null;
  connections: ServerConnection[];
  defaultUrl: string | null;
}

export function useDiscoveredServers() {
  return useQuery({
    queryKey: ["discovered-servers"],
    queryFn: (): Promise<DiscoveredServer[]> => requestJSON("/api/plex/servers", { failure: "Could not list Plex servers" }),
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

/** The User's Plex Account, unless it needs sign-in and only Jellyfin is in use, when signing in again would change nothing. */
export function plexInUse(me: Me, sources: MediaSource[]): Me["plex"] {
  const onlyJellyfin = sources.length > 0 && sources.every((s) => s.kind === "jellyfin");
  return me.plex?.needsReSignIn && onlyJellyfin ? undefined : me.plex;
}

function fetchLibraries(mediaSourceId: number): Promise<Library[]> {
  return requestJSON(`/api/media-sources/${mediaSourceId}/libraries`, { failure: "Could not load libraries" });
}

function librariesQuery(queryClient: QueryClient, mediaSourceId: number) {
  return {
    queryKey: ["libraries", mediaSourceId],
    // Reading a server is how the app learns whether it still accepts the sign-in.
    queryFn: () => fetchLibraries(mediaSourceId).finally(() => void queryClient.invalidateQueries({ queryKey: ["media-sources"] })),
  };
}

export function useLibraries(mediaSourceId: number) {
  return useQuery(librariesQuery(useQueryClient(), mediaSourceId));
}

export function useHasAnimeLibraries(): boolean | undefined {
  const queryClient = useQueryClient();
  const sources = useMediaSources(true);
  const libraries = useQueries({ queries: (sources.data ?? []).map((source) => librariesQuery(queryClient, source.id)) });
  if (!sources.isSuccess || libraries.some((q) => !q.isSuccess)) return undefined;
  return libraries.some((q) => q.data?.some((l) => l.selected && !l.missing));
}

export async function setAnimeLibraries(mediaSourceId: number, keys: string[]): Promise<void> {
  await request(`/api/media-sources/${mediaSourceId}/anime-libraries`, {
    method: "PUT",
    body: { keys },
    failure: "Saving libraries failed",
  });
}

export async function setMirrorLibraries(mediaSourceId: number, keys: string[]): Promise<void> {
  await request(`/api/media-sources/${mediaSourceId}/mirror-libraries`, {
    method: "PUT",
    body: { keys },
    failure: "Saving libraries failed",
  });
}

export async function setMirrorDirection(mediaSourceId: number, direction: MirrorDirection): Promise<void> {
  await request(`/api/media-sources/${mediaSourceId}/mirror`, {
    method: "PUT",
    body: { direction },
    failure: "Saving the Mirror choice failed",
  });
}

export interface Webhook {
  /** Null when the stored address can't be read, and then only replacing it helps. */
  url: string | null;
  lastMessageAt: string | null;
}

const webhookKey = (mediaSourceId: number) => ["webhook", mediaSourceId];

export function useWebhook(mediaSourceId: number, { watching }: { watching: boolean }) {
  return useQuery({
    queryKey: webhookKey(mediaSourceId),
    queryFn: (): Promise<Webhook> => requestJSON(`/api/media-sources/${mediaSourceId}/webhook`, { failure: "Could not load the webhook address" }),
    refetchInterval: watching && 5000,
  });
}

export function useReplaceWebhook(mediaSourceId: number) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (): Promise<Webhook> => requestJSON(`/api/media-sources/${mediaSourceId}/webhook`, { method: "POST", failure: "Replacing the address failed" }),
    onMutate: () => queryClient.cancelQueries({ queryKey: webhookKey(mediaSourceId) }),
    onSuccess: (webhook) => queryClient.setQueryData(webhookKey(mediaSourceId), webhook),
  });
}

export function useAnime() {
  const queryClient = useQueryClient();
  return useQuery({
    queryKey: ["anime"],
    queryFn: (): Promise<AnimeList> =>
      requestJSON<AnimeList>("/api/anime", { failure: "Could not load anime" }).finally(() => refreshSignIn(queryClient)),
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
    runs?: { season: number; first: number; last: number; partial: boolean }[];
    title: string;
    current: PlanState | null;
    proposed: PlanState;
    reason: string;
  }[];
  skipped: { title: string; status: "mapped" | "needs_review" | "unmapped"; reason: string }[];
  unavailableMediaSources: MediaSourceStatus[];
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

const runInProgress = "A sync, Mirror, backup or restore is already running";

const syncErrors: Record<string, string> = {
  anilist_not_linked: "Link your AniList username in Settings first",
  sync_in_progress: runInProgress,
  user_not_found: "AniList has no user with your linked name. Check it in Settings",
  private_list: "Your AniList list is private. Make it public, then try again",
  anilist_unavailable: "Could not reach AniList. Try again shortly",
};

export function syncNow(): Promise<SyncPlan> {
  return requestJSON("/api/sync", {
    method: "POST",
    failure: "Sync failed",
    explain: explainWith(syncErrors, "Sync failed", { throttled: true }),
  });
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
  sync_in_progress: runInProgress,
  changes_held_back:
    "Nothing was synced. A newer plan holds back changes to paused or dropped until every media source can be read. Reload the page to see it",
  invalid_status: "That status is not valid on AniList",
  invalid_progress: "That progress is outside the episodes AniList has for this entry",
  invalid_items: "Nothing valid to sync",
};

export function applySync(items: ApplyItem[]): Promise<{ results: ApplyResult[]; until?: string }> {
  return requestJSON("/api/sync/apply", {
    method: "POST",
    body: { items },
    failure: "Sync failed",
    explain: explainWith(applyErrors, "Sync failed"),
  });
}

export interface MirrorEpisode {
  season: number;
  number: number | null;
  /** Set when one file holds several episodes. */
  lastNumber: number | null;
  title: string;
}

export interface MirrorPlanEpisode extends MirrorEpisode {
  itemIds: string[];
  /** The same for a show's episodes on one server that share a file, which are marked together. */
  sharedFile?: number;
  /** Absent in a plan made before Mirror noticed unwatches, which only has plays. */
  markAs?: "watched" | "unwatched";
}

/** Episodes that aren't marked and why, or a whole show when it has none. */
export interface MirrorLeft {
  title: string;
  mediaSource: MediaSource;
  reason: string;
  episodes: MirrorEpisode[];
}

/** What was different about the servers a plan or a run read. */
export interface MirrorServers {
  unavailableMediaSources: MediaSourceStatus[];
  mediaSourcesWithoutLibraries?: MediaSource[];
  /** Left out because another media source in Mirror reaches the same server and account. */
  sameServers?: (MediaSource & { sameAs: MediaSource })[];
}

export interface MirrorPlan extends MirrorServers {
  madeAt: string;
  shows: {
    tvdbId: number;
    title: string;
    mediaSources: (MediaSource & { episodes: MirrorPlanEpisode[] })[];
  }[];
  skipped: MirrorLeft[];
}

/** The last time Mirror ran, or tried to. Counts are of episodes. */
export interface MirrorRun extends MirrorServers {
  ranAt: string;
  trigger: "manual" | "scheduled";
  /** An error code for why it couldn't happen, or "interrupted". */
  failure?: string;
  marked: number;
  unwatched: number;
  /** Played by someone between being read and being marked. */
  notNeeded: number;
  /** Likewise, but marked as unwatched. */
  alreadyUnwatched: number;
  /** To be marked unwatched, but left alone because of a later play. */
  playedSince: number;
  /** Runs from before Mirror marked any episode unwatched don't say which way. */
  failed: (MirrorLeft & { markAs?: MirrorPlanEpisode["markAs"] | "" })[];
  skipped: MirrorLeft[];
}

export function useMirrorPlan() {
  return useQuery({
    queryKey: ["mirror-plan"],
    queryFn: async (): Promise<MirrorPlan | null> => {
      const res = await fetch("/api/mirror/plan");
      if (res.status === 404) return null;
      if (!res.ok) throw new Error(`Could not load the Mirror plan (${res.status})`);
      return res.json();
    },
  });
}

export function useLastMirrorRun() {
  return useQuery({
    queryKey: ["mirror-last-run"],
    queryFn: (): Promise<MirrorRun | null> => requestJSON("/api/mirror/last-run", { failure: "Could not load the last run" }),
  });
}

interface ActiveMirror {
  /** A starting point only reads the servers, once the scheduled or webhook mirror is turned on. */
  kind: "plan" | "mirror" | "starting_point";
  startedAt: string;
}

const runPollMs = 2000;

/** The Mirror plan being made, or the Mirror running, wherever that was started from, or null. */
export function useActiveMirror() {
  return useQuery({
    queryKey: ["mirror-run"],
    queryFn: (): Promise<ActiveMirror | null> => requestJSON("/api/mirror/run", { failure: "Could not check whether Mirror is running" }),
    refetchInterval: ({ state }) => (state.data ? runPollMs : false),
  });
}

interface ScheduledMirror {
  enabled: boolean;
  timezone: string;
  nextRunAt?: string;
  /** Today's run is still to be made, so one that couldn't happen is tried again by the hourly check. */
  willRetry: boolean;
}

export function useScheduledMirror() {
  return useQuery({
    queryKey: ["mirror-schedule"],
    queryFn: (): Promise<ScheduledMirror> => requestJSON("/api/mirror/schedule", { failure: "Could not check whether the scheduled mirror is on" }),
  });
}

export async function setScheduledMirror(enabled: boolean): Promise<void> {
  await request("/api/mirror/schedule", { method: "PUT", body: { enabled }, failure: "Saving failed" });
}

export function useWebhookMirror() {
  return useQuery({
    queryKey: ["mirror-webhooks"],
    queryFn: (): Promise<{ enabled: boolean }> => requestJSON("/api/mirror/webhooks", { failure: "Could not check whether the webhook mirror is on" }),
  });
}

/** The last change from a webhook message that failed, until a later run succeeds for its show. */
export interface WebhookFailure {
  /** Empty, with no episode, when the server that sent the message couldn't be read. */
  showTitle: string;
  episode: MirrorEpisode | null;
  markAs?: MirrorPlanEpisode["markAs"];
  mediaSource: MediaSource;
  reason: string;
  failedAt: string;
}

export function useWebhookFailure() {
  return useQuery({
    queryKey: ["mirror-webhook-failure"],
    queryFn: (): Promise<WebhookFailure | null> =>
      requestJSON("/api/mirror/webhooks/last-failure", { failure: "Could not load the last webhook change that failed" }),
  });
}

export async function setWebhookMirror(enabled: boolean): Promise<void> {
  await request("/api/mirror/webhooks", { method: "PUT", body: { enabled }, failure: "Saving failed" });
}

const mirrorErrors: Record<string, string> = {
  mirror_all_off: "Mirror is off for every media source, so there is no server to copy from or to",
  mirror_nothing_to_copy_from: "There is no server to copy from. Set one to Both ways or Copy from only",
  mirror_nothing_to_copy_to: "There is no different server to copy to. Set another one to Both ways or Copy to only",
  mirror_same_server: "There is no different server to copy to. The media sources in Mirror are all the same server and account, so they count as one",
  too_few_reachable: "The servers Mirror needs to copy from or to could not be read",
  sync_in_progress: runInProgress,
  interrupted: "It was cut short because the app was stopping",
  internal_error: "Something went wrong. The app's log says what",
};

export const mirrorFailure = (code: string) => mirrorErrors[code] ?? mirrorErrors.internal_error;

export class TooFewReachable extends Error {
  constructor(readonly unavailable: MediaSourceStatus[]) {
    super(mirrorErrors.too_few_reachable);
  }
}

function explainMirror(failure: string) {
  return async (res: Response) => {
    const body = await res.clone().json().catch(() => ({}));
    return body.error === "too_few_reachable" ? new TooFewReachable(body.unavailableMediaSources) : explainWith(mirrorErrors, failure)(res);
  };
}

export function makeMirrorPlan(): Promise<MirrorPlan> {
  const failure = "Making the plan failed";
  return requestJSON("/api/mirror/plan", { method: "POST", failure, explain: explainMirror(failure) });
}

/** Changes the servers without asking. */
export function mirrorNow(): Promise<MirrorRun> {
  const failure = "Mirroring failed";
  return requestJSON("/api/mirror/run", { method: "POST", failure, explain: explainMirror(failure) });
}

/** One attempt by Mirror or a restore to mark a file on a server. The server may have been removed since. */
export interface MirrorRecord {
  id: number;
  writtenBy: "mirror" | "restore";
  trigger: "manual" | "scheduled" | "webhook";
  markedAs: "watched" | "unwatched";
  attemptedAt: string;
  showTitle: string;
  episode: MirrorEpisode;
  mediaSource: Pick<MediaSource, "url" | "kind">;
  /** Unconfirmed means the server gave no clear answer, so the episode may or may not have been marked. */
  outcome: "succeeded" | "failed" | "unconfirmed";
  failure?: string;
}

export function useMirrorRecords() {
  return useQuery({
    queryKey: ["mirror-records"],
    queryFn: (): Promise<MirrorRecord[]> => requestJSON("/api/mirror/records", { failure: "Listing media server changes failed" }),
  });
}

/** Each part is left out when the User didn't give it. */
export interface FuzzyDate {
  year?: number;
  month?: number;
  day?: number;
}

/** Everything on an AniList entry that can be written. What is empty is left out. */
export interface EntryValues {
  status: string;
  progress: number;
  /** Out of 100. */
  score?: number;
  rewatches?: number;
  priority?: number;
  private?: boolean;
  hiddenFromStatusLists?: boolean;
  notes?: string;
  customLists?: string[];
  advancedScores?: Record<string, number>;
  startedAt?: FuzzyDate;
  completedAt?: FuzzyDate;
}

export type EntryField = keyof EntryValues;

interface AuditState {
  status: string;
  progress: number;
}

export interface AuditRecord {
  id: number;
  anilistId: number;
  title: string;
  trigger: "manual" | "scheduled" | "restore";
  createdAt: string;
  before: AuditState | null;
  /** Null when the entry was deleted. */
  after: AuditState | null;
  /** Unconfirmed means AniList gave no clear answer, so the entry may or may not have been changed. */
  outcome: "succeeded" | "failed" | "not_attempted" | "unconfirmed";
  /** Only for a restore. */
  details?: { before: EntryValues | null; after: EntryValues | null; failure?: string };
}

export function useAuditRecords() {
  return useQuery({
    queryKey: ["audit-records"],
    queryFn: (): Promise<AuditRecord[]> => requestJSON("/api/audit-records", { failure: "Listing audit records failed" }),
  });
}

export type ScheduleMode = "dry_run" | "apply";
export type Schedule = { enabled: boolean; mode: ScheduleMode; timezone: string; nextRunAt?: string };

export function useSchedule() {
  return useQuery({
    queryKey: ["schedule"],
    queryFn: (): Promise<Schedule> => requestJSON("/api/schedule", { failure: "Could not load the schedule" }),
  });
}

export async function saveSchedule(enabled: boolean, mode: ScheduleMode): Promise<void> {
  await request("/api/schedule", { method: "PUT", body: { enabled, mode }, failure: "Saving the schedule failed" });
}

export interface ActivityEvent {
  type: "started" | "reading_media_sources" | "reading_anilist" | "change_written" | "change_failed" | "finished" | "failed";
  at: string;
  trigger?: "scheduled" | "manual";
  mode?: "dry_run" | "apply";
  title?: string;
  changes?: number;
  written?: number;
  failed?: number;
  reason?: string;
  until?: string;
  unavailableMediaSources?: MediaSourceStatus[];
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
        refreshSignIn(queryClient);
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
  await request(url, { method, failure });
}

export interface Backup {
  id: number;
  madeAt: string;
  trigger: "manual" | "daily" | "before_restore" | "before_mirror" | "uploaded";
  origin: { kind: MediaSource["kind"] | "anilist"; address: string };
  items: number;
  /** Absent for a whole one. */
  incompleteReason?: string;
}

interface FailedBackup extends MediaSourceStatus {
  reason: string;
  failedAt?: string;
}

interface BackupStatus {
  run: { startedAt: string; mediaSourceId?: number; tracker?: string } | null;
  unavailableMediaSources: FailedBackup[];
  failedTrackers: { kind: string; username: string; reason: string; failedAt?: string }[];
}

export function useBackups() {
  return useQuery({
    queryKey: ["backups"],
    queryFn: (): Promise<Backup[]> => requestJSON("/api/backups", { failure: "Could not load your backups" }),
  });
}

/** The run making Backups, wherever it was started from, and why the last one of each Media Source and Tracker failed. */
export function useBackupStatus() {
  return useQuery({
    queryKey: ["backup-status"],
    queryFn: (): Promise<BackupStatus> => requestJSON("/api/backups/status", { failure: "Could not check whether a backup is running" }),
    refetchInterval: ({ state }) => (state.data?.run ? runPollMs : false),
  });
}

interface DailyBackups {
  enabled: boolean;
  timezone: string;
}

export function useDailyBackups() {
  return useQuery({
    queryKey: ["daily-backups"],
    queryFn: (): Promise<DailyBackups> => requestJSON("/api/backups/daily", { failure: "Could not check whether daily backups are on" }),
  });
}

export async function setDailyBackups(enabled: boolean): Promise<void> {
  await request("/api/backups/daily", { method: "PUT", body: { enabled }, failure: "Saving failed" });
}

const backupErrors: Record<string, string> = {
  sync_in_progress: runInProgress,
  no_media_sources: "Add a server or link AniList first",
  not_found: "That server or AniList account is no longer linked. Reload the page",
};

/** Backs up everything without a target. */
export async function makeBackups(target: { mediaSourceId?: number; tracker?: "anilist" } = {}): Promise<void> {
  const failure = "Backing up failed";
  await request("/api/backups", { method: "POST", body: target, failure, explain: explainWith(backupErrors, failure) });
}

const uploadErrors: Record<string, string> = {
  backup_unrecognised: "This file isn't a backup. Choose one downloaded from this page",
  backup_damaged: "This file is damaged or incomplete. Download it again if you still can",
  backup_newer_version: "This backup was made by a newer version. Update, then upload it again",
  backup_unknown_kind: "This is a backup of something this version can't back up. Update, then upload it again",
  backup_invalid: "This file holds values that can't be right, so it isn't safe to restore from",
  body_too_large: "This file is too large to be read",
};

export async function uploadBackup(file: File): Promise<void> {
  const failure = "Uploading the backup failed";
  await request("/api/backups/file", { method: "POST", file, failure, explain: explainWith(uploadErrors, failure) }).catch((err: unknown) => {
    // The server stops reading a file that is too large, which a browser can report as a lost connection.
    throw err instanceof TypeError ? new Error("The upload was cut off. The file may be too large, or the connection was lost") : err;
  });
}

export const backupFileURL = (id: number) => `/api/backups/${id}/file`;

export async function deleteBackup(id: number): Promise<void> {
  const failure = "Deleting the backup failed";
  await request(`/api/backups/${id}`, { method: "DELETE", failure, explain: explainWith({ not_found: "That backup was already deleted" }, failure) });
}

export interface RestoreEpisode extends MirrorEpisode {
  itemId: string;
  /** From the backup for an addition, and from the server for a removal. */
  lastPlayedAt?: string;
  /** Why it was approved but not marked. */
  failure?: string;
}

export interface RestoreShow {
  title: string;
  library: string;
  episodes: RestoreEpisode[];
}

export interface RestoreSkipped {
  title: string;
  library: string;
  reason: string;
  episodes: (MirrorEpisode & { watched: boolean })[];
}

interface PlannedRestore {
  madeAt: string;
  /** It may have been deleted since. */
  backup: Pick<Backup, "id" | "madeAt" | "origin">;
}

export interface ServerRestorePlan extends PlannedRestore {
  mediaSource: {
    target: MediaSource;
    /** Whether the backup was made of the target, at any address. */
    sameServer: boolean;
    /** Whether the backup was made with the account the server is read with now. "separate" when the two servers have no accounts in common to compare. */
    account: "same" | "different" | "unknown" | "separate";
    additions: RestoreShow[];
    removals: RestoreShow[];
    skipped: RestoreSkipped[];
  };
  anilist?: undefined;
}

/** The one change to an AniList entry. */
export interface EntryChange {
  mediaId: number;
  title: string;
  /** Null for an entry to add. */
  current: EntryValues | null;
  /** Null for an entry to delete. */
  restored: EntryValues | null;
  changes: EntryField[];
  /** Those of the changes that lower, clear or overwrite something. */
  removes: EntryField[];
  notRestorable?: string[];
  /** Why it was approved but not restored. */
  failure?: string;
}

export interface AniListRestorePlan extends PlannedRestore {
  anilist: {
    username: string;
    /** Whether the backup was made of the account linked now. */
    account: "same" | "different";
    /** Absent for a whole backup. */
    incompleteReason?: string;
    entries: EntryChange[];
    skipped: { mediaId: number; title: string; reason: string }[];
  };
  mediaSource?: undefined;
}

export type RestorePlan = ServerRestorePlan | AniListRestorePlan;

export function useRestorePlan() {
  return useQuery({
    queryKey: ["restore-plan"],
    queryFn: async (): Promise<RestorePlan | null> => {
      const res = await fetch("/api/restore/plan");
      if (res.status === 404) return null;
      if (!res.ok) throw new Error(`Could not load the restore plan (${res.status})`);
      return res.json();
    },
  });
}

/** The Restore Plan being made or applied, wherever that was started from, or null. */
export function useRestoreRun() {
  return useQuery({
    queryKey: ["restore-run"],
    queryFn: (): Promise<{ kind: "plan" | "apply"; startedAt: string } | null> =>
      requestJSON("/api/restore/run", { failure: "Could not check whether a restore is running" }),
    refetchInterval: ({ state }) => (state.data ? runPollMs : false),
  });
}

export class RestoreTargetUnavailable extends Error {
  constructor(
    message: string,
    readonly unavailable: FailedBackup[],
  ) {
    super(message);
  }
}

const restoreErrors: Record<string, string> = {
  sync_in_progress: runInProgress,
  not_found: "That backup was deleted. Choose another",
  backup_unreadable: "That backup can't be read. It is damaged, or the app's encryption key has changed since",
  backup_not_restorable: "That backup can't be restored to a media server",
  anilist_not_linked: "Link AniList and authorise it first",
  anilist_not_authorised: "AniList isn't authorised, or no longer accepts its authorisation. Authorise it in the settings first",
  restore_target_missing: "The server this backup was made of isn't one of your media sources. On Jellyfin, you must also be signed in as the same user. Choose one of your servers to restore to instead",
};

const explainRestore = (errors: Record<string, string>, targetUnavailable: string, failure: string) => async (res: Response) => {
  const body = await res.clone().json().catch(() => ({}));
  if (body.error === "restore_tracker_unavailable") return new Error(`${targetUnavailable} ${body.failedTracker.reason}.`);
  return body.error === "restore_target_unavailable" ? new RestoreTargetUnavailable(targetUnavailable, body.unavailableMediaSources) : explainWith(errors, failure)(res);
};

/** Restores to the server the backup was made of without a mediaSourceId. */
export function makeRestorePlan(request: { backupId: number; mediaSourceId?: number }): Promise<RestorePlan> {
  const failure = "Making the plan failed";
  return requestJSON("/api/restore/plan", { method: "POST", body: request, failure, explain: explainRestore(restoreErrors, "No plan was made.", failure) });
}

/** Names the plan the User saw, as the same episode can be in another one too. */
export type RestoreApproval = { planMadeAt: string } & ({ additions?: string[]; removals?: string[]; entries?: undefined } | { entries: number[]; removals?: undefined });

/** Counts are of episodes, or of entries on AniList. Failed ones are still in the plan. */
export interface RestoreApplied {
  plan: RestorePlan;
  written: number;
  notNeeded: number;
  failed: number;
}

const applyRestoreErrors: Record<string, string> = {
  sync_in_progress: runInProgress,
  no_plan: "There is no plan to restore from. Make a new one",
  changes_not_in_plan: "Nothing was restored, because the plan has changed since you opened it. Check the plan and try again",
  restore_target_missing: "Nothing was restored, because the server is no longer one of your media sources",
  restore_account_changed: "Nothing was restored, because the Plex account this plan was made with couldn't be confirmed as the one you use now. Make a new plan",
};

const applyAniListRestoreErrors: Record<string, string> = {
  ...applyRestoreErrors,
  anilist_not_linked: "Nothing was restored, because AniList is no longer linked",
  anilist_not_authorised: "Nothing was restored, because AniList isn't authorised, or no longer accepts its authorisation. Authorise it in the settings",
  restore_account_changed: "Nothing was restored, because another AniList account is linked now than this plan was made for. Make a new plan",
};

export function applyRestorePlan(approval: RestoreApproval): Promise<RestoreApplied> {
  const failure = "Restoring failed";
  const explain = approval.entries
    ? explainRestore(applyAniListRestoreErrors, "Nothing was restored, because AniList couldn't be backed up first.", failure)
    : explainRestore(applyRestoreErrors, "Nothing was restored, because the server couldn't be backed up first.", failure);
  return requestJSON("/api/restore/plan/apply", { method: "POST", body: approval, failure, explain });
}
