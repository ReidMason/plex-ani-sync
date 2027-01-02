import { useMutation, useQueryClient } from "@tanstack/react-query";
import { type ReactNode, useState } from "react";

import {
  type ListedMediaSource,
  type MediaSource,
  type MirrorEpisode,
  type MirrorLeft,
  type MirrorPlan,
  type MirrorPlanEpisode,
  type MirrorRun,
  type MirrorServers,
  TooFewReachable,
  makeMirrorPlan,
  mirrorFailure,
  mirrorNow,
  useActiveMirror,
  useLastMirrorRun,
  useMediaSources,
  useMirrorPlan,
  useScheduledMirror,
} from "@/api";
import { AppLink } from "@/components/AppLink";
import { MediaSourceKind, kindNames } from "@/components/MediaSourceKind";
import { ScheduledMirror } from "@/components/ScheduledMirror";
import { Time } from "@/components/Time";
import { UnavailableWarning } from "@/components/UnavailableWarning";
import { WebhookMirror } from "@/components/WebhookMirror";
import { countOf } from "@/format";
import { refreshSignIn } from "@/refresh";
import { useRunFromElsewhere } from "@/useRunFromElsewhere";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
  Alert,
  Badge,
  Button,
  Card,
  CardContent,
  Chip,
  ChipGroup,
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
  Heading,
  List,
  ListItem,
  PageHeader,
  SearchInput,
  Skeleton,
  SwapFade,
  Text,
} from "@reidmason/ui";

type ShowChanges = MirrorPlan["shows"][number];
type ServerChanges = ShowChanges["mediaSources"][number];

function placeOf({ season, number, lastNumber }: MirrorEpisode) {
  if (season === 0) {
    if (number === null) return "Unnumbered special";
    return lastNumber === null ? `Special ${number}` : `Specials ${number} to ${lastNumber}`;
  }
  if (number === null) return `Season ${season}, unnumbered episode`;
  return `Season ${season}, ${lastNumber === null ? `episode ${number}` : `episodes ${number} to ${lastNumber}`}`;
}

const heldBy = ({ number, lastNumber }: MirrorEpisode) => (number === null || lastNumber === null ? 1 : lastNumber - number + 1);

export const episodeCount = (episodes: MirrorEpisode[]) => episodes.reduce((total, e) => total + heldBy(e), 0);

export function Place({ episode }: { episode: MirrorEpisode }) {
  return (
    <>
      <span className="text-muted-foreground">
        {placeOf(episode)}
        {episode.title && ": "}
      </span>
      {episode.title}
    </>
  );
}

const isUnwatch = (episode: MirrorPlanEpisode) => episode.markAs === "unwatched";

const sharingFileWith = (server: ServerChanges, episode: MirrorPlanEpisode) =>
  episode.sharedFile ? server.episodes.filter((e) => e !== episode && e.sharedFile === episode.sharedFile).length : 0;

function Server({ server }: { server: ServerChanges }) {
  return (
    <AccordionItem value={String(server.id)}>
      <AccordionTrigger>
        <span className="flex flex-wrap items-center gap-x-3 gap-y-1 whitespace-normal">
          <MediaSourceKind kind={server.kind} />{" "}
          <span className="min-w-0 font-mono text-sm font-normal break-all">{server.url}</span>{" "}
          <Text as="span" size="sm" tone="muted" className="font-normal">
            {countOf(episodeCount(server.episodes), "episode")}
          </Text>
        </span>
      </AccordionTrigger>
      <AccordionContent>
        <ul className="flex flex-col gap-2 text-sm">
          {server.episodes.map((e) => {
            const others = sharingFileWith(server, e);
            return (
              <li key={e.itemIds.join(" ")}>
                <Place episode={e} />
                {isUnwatch(e) && (
                  <>
                    {" "}
                    <Badge variant="warning">Mark unwatched</Badge>
                  </>
                )}
                {others > 0 && (
                  <Text size="xs" tone="muted">
                    In one file with {countOf(others, "other episode")}, so they are marked together
                  </Text>
                )}
              </li>
            );
          })}
        </ul>
      </AccordionContent>
    </AccordionItem>
  );
}

function ShowsToChange({ shows }: { shows: ShowChanges[] }) {
  if (shows.length === 0) return <Text tone="muted">No shows to change match your search or filter.</Text>;
  const servers = shows.flatMap((show) => show.mediaSources);
  return (
    <div className="flex flex-col gap-3">
      <Heading level={3} size={4}>
        Shows to change ({shows.length})
      </Heading>
      {servers.some((server) => server.episodes.some(isUnwatch)) && (
        <Text size="sm" tone="muted">
          Episodes labelled "Mark unwatched" were marked unwatched on another server. That clears their play dates, play counts and resume positions, so Mirror now backs the server up first.
        </Text>
      )}
      {servers.some((server) => server.kind === "plex" && !server.episodes.every(isUnwatch)) && (
        <Text size="sm" tone="muted">
          Plex will show these episodes as watched on the day they are mirrored. AniList syncs use the real dates instead.
        </Text>
      )}
      <List>
        {shows.map((show) => (
          <ListItem key={show.tvdbId} className="flex-col items-stretch gap-2">
            <Heading level={4} size={4}>
              {show.title}
            </Heading>
            <Accordion type="multiple">
              {show.mediaSources.map((server) => (
                <Server key={server.id} server={server} />
              ))}
            </Accordion>
          </ListItem>
        ))}
      </List>
    </div>
  );
}

function NothingToChange({ plan }: { plan: MirrorPlan }) {
  if (plan.skipped.length > 0) return <Text tone="muted">Nothing to change, apart from what was skipped.</Text>;
  if (plan.mediaSourcesWithoutLibraries) return <Text tone="muted">Nothing to change on the servers that could be compared.</Text>;
  return (
    <Text tone="muted">
      {plan.unavailableMediaSources.length > 0 ? "The servers that could be read are already up to date." : "Every server is already up to date."} There is
      nothing to change.
    </Text>
  );
}

function Left({ title, left, defaultOpen }: { title: string; left: (MirrorLeft | MirrorRun["failed"][number])[]; defaultOpen: boolean }) {
  if (left.length === 0) return null;
  return (
    <Collapsible key={String(defaultOpen)} defaultOpen={defaultOpen}>
      <CollapsibleTrigger>
        {title} ({left.length})
      </CollapsibleTrigger>
      <CollapsibleContent>
        <List>
          {left.map((s, i) => (
            <ListItem key={i} className="flex-col items-start gap-1">
              <Text className="font-medium">
                {s.title}
                {"markAs" in s && s.markAs === "unwatched" && (
                  <>
                    {" "}
                    <Badge variant="warning">Mark unwatched</Badge>
                  </>
                )}
              </Text>
              <Text size="sm" tone="muted" className="break-all">
                {s.mediaSource.url}
              </Text>
              <Text size="sm">{s.reason}</Text>
              {s.episodes.length > 0 && (
                <ul className="flex flex-col gap-1 text-sm">
                  {s.episodes.map((e, n) => (
                    <li key={n}>
                      <Place episode={e} />
                    </li>
                  ))}
                </ul>
              )}
            </ListItem>
          ))}
        </List>
      </CollapsibleContent>
    </Collapsible>
  );
}

function ServerNotices({ servers, children }: { servers: MirrorServers; children: ReactNode }) {
  return (
    <>
      <UnavailableWarning sources={servers.unavailableMediaSources}>{children}</UnavailableWarning>
      {servers.mediaSourcesWithoutLibraries && (
        <Alert variant="warning" className="wrap-anywhere">
          No libraries are mirrored on {servers.mediaSourcesWithoutLibraries.map((s) => s.url).join(", ")}, so there was nothing to compare.{" "}
          <AppLink to="/media-sources">Choose libraries</AppLink>
        </Alert>
      )}
      {servers.sameServers?.map((s) => (
        <Alert key={s.id} variant="info" className="wrap-anywhere">
          {s.url} is the same server and account as {s.sameAs.url}, so they count as one.
        </Alert>
      ))}
    </>
  );
}

const serverName = (server: MediaSource, among: MediaSource[]) =>
  among.some((s) => s.id !== server.id && s.kind === server.kind) ? `${kindNames[server.kind]} (${server.url})` : kindNames[server.kind];

interface ServerFilterProps {
  servers: MediaSource[];
  chosen: MediaSource | null;
  onChoose: (server: MediaSource | null) => void;
}

function ServerFilter({ servers, chosen, onChoose }: ServerFilterProps) {
  if (servers.length < 2 && !chosen) return null;
  return (
    <ChipGroup
      type="single"
      aria-label="Server to change"
      value={chosen ? String(chosen.id) : "all"}
      onValueChange={(value) => onChoose(servers.find((s) => String(s.id) === value) ?? null)}
    >
      <Chip value="all">All</Chip>
      {servers.map((server) => (
        <Chip key={server.id} value={String(server.id)}>
          {serverName(server, servers)}
        </Chip>
      ))}
    </ChipGroup>
  );
}

function Plan({ plan, outdated }: { plan: MirrorPlan; outdated: boolean }) {
  const [query, setQuery] = useState("");
  const [chosen, setChosen] = useState<MediaSource | null>(null);
  const searched = query.trim().toLowerCase();
  const matches = (title: string) => title.toLowerCase().includes(searched);
  const isShown = (server: MediaSource) => !chosen || server.id === chosen.id;
  // A newer plan may not mention the chosen server, which must stay listed to be unchosen.
  const mentioned = [...plan.shows.flatMap((show) => show.mediaSources), ...plan.skipped.map((s) => s.mediaSource), ...(chosen ? [chosen] : [])];
  const servers = [...new Map(mentioned.map((s) => [s.id, s])).values()].sort((a, b) => a.id - b.id);
  const shows = plan.shows
    .filter((show) => matches(show.title))
    .map((show) => ({ ...show, mediaSources: show.mediaSources.filter(isShown) }))
    .filter((show) => show.mediaSources.length > 0);
  return (
    <SwapFade swapKey={plan.madeAt} className="flex flex-col gap-6">
      {!outdated && (
        <>
          <ServerNotices servers={plan}>This plan was made from the other servers.</ServerNotices>
          {plan.shows.length === 0 && <NothingToChange plan={plan} />}
        </>
      )}
      {(plan.shows.length > 0 || plan.skipped.length > 0) && (
        <div className="flex flex-col gap-3">
          <SearchInput aria-label="Search shows" placeholder="Search shows" value={query} onChange={(e) => setQuery(e.target.value)} />
          <ServerFilter servers={servers} chosen={chosen} onChoose={setChosen} />
        </div>
      )}
      {plan.shows.length > 0 && <ShowsToChange shows={shows} />}
      <Left title="Skipped" left={plan.skipped.filter((s) => matches(s.title) && isShown(s.mediaSource))} defaultOpen={searched !== ""} />
    </SwapFade>
  );
}

const leftCount = (left: MirrorLeft[]) => episodeCount(left.flatMap((s) => s.episodes));

function skippedSummary(skipped: MirrorLeft[]) {
  const shows = countOf(skipped.filter((s) => s.episodes.length === 0).length, "show");
  const episodes = leftCount(skipped);
  return `${episodes > 0 ? `${shows} and ${countOf(episodes, "episode")}` : shows} skipped`;
}

function planSummary({ shows, skipped }: MirrorPlan) {
  const proposed = shows.flatMap((show) => show.mediaSources).flatMap((server) => server.episodes);
  const unwatches = episodeCount(proposed.filter(isUnwatch));
  const plays = countOf(episodeCount(proposed) - unwatches, "episode");
  return `${plays} to mark as played, ${unwatches > 0 ? `${unwatches.toLocaleString()} to mark unwatched, ` : ""}${skippedSummary(skipped)}`;
}

const readNothing = ({ failure, marked, unwatched, failed }: MirrorRun) => failure !== undefined && marked + unwatched === 0 && failed.length === 0;

const unlessNone = (count: number, what: string) => (count > 0 ? [`${count.toLocaleString()} ${what}`] : []);

function runSummary({ failure, marked, unwatched, notNeeded, alreadyUnwatched, playedSince, failed, skipped }: MirrorRun) {
  const changes = marked + unwatched + notNeeded + alreadyUnwatched + playedSince + failed.length;
  if (changes === 0 && !failure) return ["nothing to change", ...(skipped.length > 0 ? [skippedSummary(skipped)] : [])].join(", ");
  return [
    `${countOf(marked, "episode")} marked as played`,
    ...unlessNone(unwatched, "marked unwatched"),
    `${leftCount(failed).toLocaleString()} failed`,
    ...unlessNone(notNeeded, "played in the meantime"),
    ...unlessNone(alreadyUnwatched, "marked unwatched in the meantime"),
    ...unlessNone(playedSince, "kept as played again in the meantime"),
    skippedSummary(skipped),
  ].join(", ");
}

const runTriggers = { manual: "Manual", scheduled: "Scheduled" };

function LastRun({ run }: { run: MirrorRun }) {
  const willRetry = useScheduledMirror().data?.willRetry && run.trigger === "scheduled";
  return (
    <SwapFade swapKey={run.ranAt} className="flex flex-col gap-3">
      <Text tone="muted">
        {readNothing(run) ? "Tried" : "Last ran"} <Time value={run.ranAt} /> · {runTriggers[run.trigger]} · {readNothing(run) ? "nothing was marked" : runSummary(run)}
      </Text>
      {run.failure && (
        <Alert variant="destructive">
          {mirrorFailure(run.failure)}
          {willRetry && ". It will be tried again within the hour"}
        </Alert>
      )}
      <ServerNotices servers={run}>{!run.failure && "The other servers were mirrored."}</ServerNotices>
      <Left title="Failed" left={run.failed} defaultOpen />
      <Left title="Skipped" left={run.skipped} defaultOpen={false} />
    </SwapFade>
  );
}

function missingFrom(sources: ListedMediaSource[]) {
  const toCopyFrom = sources.filter(({ mirrorDirection: d }) => d === "both_ways" || d === "copy_from");
  const toCopyTo = sources.filter(({ mirrorDirection: d }) => d === "both_ways" || d === "copy_to");
  if (toCopyFrom.length === 0) return toCopyTo.length === 0 ? "a server to copy from and a different one to copy to" : "a server to copy from";
  return toCopyFrom.some((from) => toCopyTo.some((to) => to.id !== from.id)) ? null : "a different server to copy to";
}

const refreshedByRun = ["mirror-last-run", "mirror-schedule", "mirror-records", "anime"];

export function Mirror() {
  const queryClient = useQueryClient();
  const stored = useMirrorPlan();
  const lastRun = useLastMirrorRun();
  const sources = useMediaSources(true).data;
  const missing = sources && missingFrom(sources);
  const make = useMutation({
    mutationFn: makeMirrorPlan,
    onSuccess: (plan) => queryClient.setQueryData(["mirror-plan"], plan),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: ["mirror-run"] });
      refreshSignIn(queryClient);
    },
  });
  const run = useMutation({
    mutationFn: mirrorNow,
    onSettled: () => {
      for (const key of ["mirror-run", "mirror-records", "anime"]) void queryClient.invalidateQueries({ queryKey: [key] });
      refreshSignIn(queryClient);
      return queryClient.invalidateQueries({ queryKey: ["mirror-last-run"] });
    },
  });
  const elsewhere = useRunFromElsewhere(useActiveMirror(), "mirror-plan", make.isPending || run.isPending, refreshedByRun);
  const making = make.isPending || elsewhere.kind === "plan";
  const mirroring = run.isPending || elsewhere.kind === "mirror";
  const isSettingUp = elsewhere.kind === "starting_point";
  const cannotStart = sources === undefined || missing !== null || elsewhere.isPending || isSettingUp;
  const start = (mutation: typeof make | typeof run) => {
    make.reset();
    run.reset();
    elsewhere.dismiss();
    mutation.mutate();
  };
  // A run that couldn't happen is kept as the last one, which already says why.
  const isErrorKept = lastRun.data?.failure !== undefined && mirrorFailure(lastRun.data.failure) === run.error?.message;

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="Mirror" description="Mark episodes watched or unwatched on one media source the same on the others." />
      {missing && (
        <Alert variant="warning">
          <span>
            Mirror needs {missing}.{" "}
            <AppLink to="/media-sources">Choose media sources</AppLink>
          </span>
        </Alert>
      )}
      <section aria-labelledby="mirror-now">
        <Card size="sm">
          <CardContent className="flex flex-col gap-3">
            <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-3">
              <Heading level={2} size={3} id="mirror-now">
                Last run
              </Heading>
              <Button disabled={cannotStart || making} loading={mirroring} onClick={() => start(run)}>
                Mirror now
              </Button>
            </div>
            {lastRun.isPending && <Skeleton role="status" aria-label="Loading last run" className="h-6 w-64 max-w-full" />}
            {mirroring && (
              <Text role="status" size="sm">
                Mirroring. You can leave this page and it will carry on.
              </Text>
            )}
            {lastRun.data === null && !mirroring && <Text tone="muted">Mirror hasn't run yet.</Text>}
            {lastRun.isError && <Alert variant="destructive">{lastRun.error.message}</Alert>}
            {run.isError && !isErrorKept && <Alert variant="destructive">{run.error.message}</Alert>}
            {lastRun.data && !mirroring && <LastRun run={lastRun.data} />}
            <Text size="xs" tone="muted">
              Mirror now reads your servers and marks everything it finds as played or unwatched, without asking. It backs up a server before marking anything
              unwatched on it. Make a plan first to see what it would do.
            </Text>
          </CardContent>
        </Card>
      </section>
      {isSettingUp && (
        <Alert role="status" variant="info">
          Reading your servers to remember what is watched now. Nothing is changed on them.
        </Alert>
      )}
      <ScheduledMirror />
      <WebhookMirror />
      <section aria-labelledby="mirror-plan" className="flex flex-col gap-6">
        <Card size="sm">
          <CardContent className="flex flex-col gap-3">
            <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-3">
              <div className="flex min-w-0 flex-col gap-0.5">
                <Heading level={2} size={3} id="mirror-plan">
                  Plan
                </Heading>
                {stored.isPending && <Skeleton role="status" aria-label="Loading plan" className="h-6 w-64 max-w-full" />}
                {stored.data && !making && (
                  <Text tone="muted">
                    Made <Time value={stored.data.madeAt} /> · {planSummary(stored.data)}
                  </Text>
                )}
                {stored.data === null && !making && <Text tone="muted">No plan yet. Make one to see what would be changed.</Text>}
              </div>
              <Button variant="outline" disabled={cannotStart || stored.isPending || mirroring} loading={making} onClick={() => start(make)}>
                {stored.data ? "Make a new plan" : "Make a plan"}
              </Button>
            </div>
            {making && (
              <Text role="status" size="sm">
                Making a plan. You can leave this page and it will carry on.
              </Text>
            )}
            <Text size="xs" tone="muted">
              A plan is a dry run. It only reads your servers, and Mirror now reads them again rather than using it.
            </Text>
          </CardContent>
        </Card>
        {stored.isError && <Alert variant="destructive">{stored.error.message}</Alert>}
        {elsewhere.madeNoPlan && !make.isError && <Alert variant="destructive">The last attempt ended without making a plan. Make a new one to see why.</Alert>}
        {make.isError && <Alert variant="destructive">{make.error.message}</Alert>}
        {make.error instanceof TooFewReachable && <UnavailableWarning sources={make.error.unavailable} />}
        {stored.data && !making && <Plan plan={stored.data} outdated={make.isError || elsewhere.madeNoPlan} />}
      </section>
    </div>
  );
}
