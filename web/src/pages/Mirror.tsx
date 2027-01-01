import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";

import {
  type MediaSource,
  type MirrorChange,
  type MirrorEpisode,
  type MirrorPlan,
  type MirrorPlanEpisode,
  type MirrorRun,
  TooFewReachable,
  applyMirrorPlan,
  makeMirrorPlan,
  useMediaSources,
  useMirrorPlan,
  useMirrorRun,
} from "@/api";
import { AppLink } from "@/components/AppLink";
import { MediaSourceKind, kindNames } from "@/components/MediaSourceKind";
import { Time } from "@/components/Time";
import { UnavailableWarning } from "@/components/UnavailableWarning";
import { countOf } from "@/format";
import { refreshSignIn } from "@/refresh";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
  Alert,
  Button,
  Card,
  CardContent,
  Checkbox,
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
  toast,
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

const episodeCount = (episodes: MirrorEpisode[]) => episodes.reduce((total, e) => total + heldBy(e), 0);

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

const changeId = (server: ServerChanges, { itemIds }: MirrorPlanEpisode) => `${server.id} ${itemIds.join(" ")}`;

const changeIds = (servers: ServerChanges[]) => servers.flatMap((server) => server.episodes.map((e) => changeId(server, e)));

const sharingFileWith = (server: ServerChanges, episode: MirrorPlanEpisode) =>
  episode.sharedFile ? server.episodes.filter((e) => e.sharedFile === episode.sharedFile) : [episode];

interface Rejections {
  rejected: Set<string>;
  setRejected: (ids: string[], rejected: boolean) => void;
  disabled: boolean;
}

function tickOf(ids: string[], rejected: Set<string>) {
  const ticked = ids.filter((id) => !rejected.has(id)).length;
  if (ticked === 0) return false;
  return ticked === ids.length || "indeterminate";
}

function GroupCheckbox({ servers, label, rejections, className }: { servers: ServerChanges[]; label: string; rejections: Rejections; className?: string }) {
  const ids = changeIds(servers);
  return (
    <Checkbox
      aria-label={label}
      className={className}
      checked={tickOf(ids, rejections.rejected)}
      disabled={rejections.disabled}
      onCheckedChange={(checked) => rejections.setRejected(ids, checked === false)}
    />
  );
}

function Failures({ episodes }: { episodes: MirrorPlanEpisode[] }) {
  const reasons = [...new Set(episodes.flatMap((e) => e.failure ?? []))];
  return reasons.map((reason) => (
    <Text key={reason} size="sm" className="pb-2 text-destructive">
      {countOf(episodeCount(episodes.filter((e) => e.failure === reason)), "episode")} not marked: {reason}
    </Text>
  ));
}

function Server({ show, server, rejections }: { show: ShowChanges; server: ServerChanges; rejections: Rejections }) {
  return (
    <div className="flex items-start gap-3">
      <GroupCheckbox servers={[server]} label={`${show.title} on ${server.url}`} rejections={rejections} className="mt-4" />
      <AccordionItem value={String(server.id)} className="min-w-0 flex-1">
        <AccordionTrigger>
          <span className="flex flex-wrap items-center gap-x-3 gap-y-1 whitespace-normal">
            <MediaSourceKind kind={server.kind} />{" "}
            <span className="min-w-0 font-mono text-sm font-normal break-all">{server.url}</span>{" "}
            <Text as="span" size="sm" tone="muted" className="font-normal">
              {countOf(episodeCount(server.episodes), "episode")}
            </Text>
          </span>
        </AccordionTrigger>
        <Failures episodes={server.episodes} />
        <AccordionContent>
          <ul className="flex flex-col gap-2 text-sm">
            {server.episodes.map((e) => {
              const id = changeId(server, e);
              const tickedTogether = sharingFileWith(server, e);
              return (
                <li key={id}>
                  <Checkbox
                    label={<Place episode={e} />}
                    checked={!rejections.rejected.has(id)}
                    disabled={rejections.disabled}
                    onCheckedChange={(checked) => rejections.setRejected(tickedTogether.map((other) => changeId(server, other)), checked === false)}
                  />
                  {tickedTogether.length > 1 && (
                    <Text size="xs" tone="muted">
                      In one file with {countOf(tickedTogether.length - 1, "other episode")}, so they are ticked together
                    </Text>
                  )}
                </li>
              );
            })}
          </ul>
        </AccordionContent>
      </AccordionItem>
    </div>
  );
}

interface ShowsToChangeProps {
  shows: ShowChanges[];
  busy: boolean;
  marking: boolean;
  onApprove: (changes: MirrorChange[]) => void;
}

function ShowsToChange({ shows, busy, marking, onApprove }: ShowsToChangeProps) {
  const [rejected, setAllRejected] = useState<Set<string>>(new Set());
  const rejections: Rejections = {
    rejected,
    setRejected: (ids, isRejected) => setAllRejected((prev) => new Set(isRejected ? [...prev, ...ids] : [...prev].filter((id) => !ids.includes(id)))),
    disabled: busy,
  };
  const [markingShow, setMarkingShow] = useState<number | null>(null);
  const servers = shows.flatMap((show) => show.mediaSources);
  const tickedOn = (on: ServerChanges[]) =>
    on.flatMap((server) => server.episodes.filter((e) => !rejected.has(changeId(server, e))).map((episode) => ({ server, episode })));
  const approved = tickedOn(servers);
  const approve = (ticked: typeof approved, show: number | null) => {
    setMarkingShow(show);
    onApprove(ticked.map(({ server, episode }) => ({ mediaSourceId: server.id, itemIds: episode.itemIds })));
  };
  if (shows.length === 0) return <Text tone="muted">No shows to change match your search or filter.</Text>;
  return (
    <section className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <Heading level={2} size={3}>
          Shows to change ({shows.length})
        </Heading>
        <Button
          size="sm"
          disabled={busy || approved.length === 0}
          loading={marking && markingShow === null}
          onClick={() => approve(approved, null)}
        >
          Mark {countOf(episodeCount(approved.map((a) => a.episode)), "episode")} as played
        </Button>
      </div>
      {servers.some((server) => server.kind === "plex") && (
        <Text size="sm" tone="muted">
          Plex will show these episodes as watched today. AniList syncs use the real dates instead.
        </Text>
      )}
      <Checkbox
        label="Select all"
        checked={tickOf(changeIds(servers), rejected)}
        disabled={busy}
        onCheckedChange={(checked) => rejections.setRejected(changeIds(servers), checked === false)}
      />
      <List>
        {shows.map((show) => (
          <ListItem key={show.tvdbId} className="flex-col items-stretch gap-2">
            <div className="flex items-center gap-3">
              <GroupCheckbox servers={show.mediaSources} label={show.title} rejections={rejections} />
              <Heading level={3} size={4} className="min-w-0 flex-1">
                {show.title}
              </Heading>
              <Button
                size="sm"
                variant="outline"
                aria-label={`Mark ${show.title} as played`}
                disabled={busy || tickedOn(show.mediaSources).length === 0}
                loading={marking && markingShow === show.tvdbId}
                onClick={() => approve(tickedOn(show.mediaSources), show.tvdbId)}
              >
                Mark
              </Button>
            </div>
            <Accordion type="multiple">
              {show.mediaSources.map((server) => (
                <Server key={server.id} show={show} server={server} rejections={rejections} />
              ))}
            </Accordion>
          </ListItem>
        ))}
      </List>
    </section>
  );
}

function NothingToChange({ plan }: { plan: MirrorPlan }) {
  if (plan.skipped.length > 0) return <Text tone="muted">Nothing to mark as played, apart from what was skipped.</Text>;
  if (plan.mediaSourcesWithoutLibraries) return <Text tone="muted">Nothing to mark as played on the servers that could be compared.</Text>;
  return (
    <Text tone="muted">
      {plan.unavailableMediaSources.length > 0 ? "The servers that could be read already agree." : "Every included server already agrees."} There is
      nothing to mark as played.
    </Text>
  );
}

function Skipped({ skipped, searching }: { skipped: MirrorPlan["skipped"]; searching: boolean }) {
  if (skipped.length === 0) return null;
  return (
    <Collapsible key={String(searching)} defaultOpen={searching}>
      <CollapsibleTrigger>Skipped ({skipped.length})</CollapsibleTrigger>
      <CollapsibleContent>
        <List>
          {skipped.map((s, i) => (
            <ListItem key={i} className="flex-col items-start gap-1">
              <Text className="font-medium">{s.title}</Text>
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

function PlanNotices({ plan }: { plan: MirrorPlan }) {
  return (
    <>
      <UnavailableWarning sources={plan.unavailableMediaSources}>This plan was made from the other included servers.</UnavailableWarning>
      {plan.mediaSourcesWithoutLibraries && (
        <Alert variant="warning" className="wrap-anywhere">
          No libraries are mirrored on {plan.mediaSourcesWithoutLibraries.map((s) => s.url).join(", ")}, so there was nothing to compare.{" "}
          <AppLink to="/media-sources">Choose libraries</AppLink>
        </Alert>
      )}
      {plan.sameServers?.map((s) => (
        <Alert key={s.id} variant="info" className="wrap-anywhere">
          {s.url} is the same server and account as {s.sameAs.url}, so they count as one.
        </Alert>
      ))}
      {plan.shows.length === 0 && <NothingToChange plan={plan} />}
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

interface PlanProps {
  plan: MirrorPlan;
  outdated: boolean;
  busy: boolean;
  marking: boolean;
  onApprove: (changes: MirrorChange[]) => void;
}

function Plan({ plan, outdated, ...approval }: PlanProps) {
  const [query, setQuery] = useState("");
  const [chosen, setChosen] = useState<MediaSource | null>(null);
  const searched = query.trim().toLowerCase();
  const matches = (title: string) => title.toLowerCase().includes(searched);
  const isShown = (server: MediaSource) => !chosen || server.id === chosen.id;
  // The chosen server stays listed once nothing is left to change on it, so the others don't reappear ready to approve.
  const changeable = [...plan.shows.flatMap((show) => show.mediaSources), ...plan.skipped.map((s) => s.mediaSource), ...(chosen ? [chosen] : [])];
  const servers = [...new Map(changeable.map((s) => [s.id, s])).values()].sort((a, b) => a.id - b.id);
  const shows = plan.shows
    .filter((show) => matches(show.title))
    .map((show) => ({ ...show, mediaSources: show.mediaSources.filter(isShown) }))
    .filter((show) => show.mediaSources.length > 0);
  return (
    <SwapFade swapKey={plan.madeAt} className="flex flex-col gap-6">
      {!outdated && <PlanNotices plan={plan} />}
      {(plan.shows.length > 0 || plan.skipped.length > 0) && (
        <div className="flex flex-col gap-3">
          <SearchInput aria-label="Search shows" placeholder="Search shows" value={query} onChange={(e) => setQuery(e.target.value)} />
          <ServerFilter servers={servers} chosen={chosen} onChoose={setChosen} />
        </div>
      )}
      {plan.shows.length > 0 && <ShowsToChange key={plan.madeAt} shows={shows} {...approval} />}
      <Skipped skipped={plan.skipped.filter((s) => matches(s.title) && isShown(s.mediaSource))} searching={searched !== ""} />
    </SwapFade>
  );
}

function planSummary({ shows, skipped }: MirrorPlan) {
  const proposed = episodeCount(shows.flatMap((show) => show.mediaSources).flatMap((server) => server.episodes));
  const skippedShows = countOf(skipped.filter((s) => s.episodes.length === 0).length, "show");
  const skippedEpisodes = episodeCount(skipped.flatMap((s) => s.episodes));
  const allSkipped = skippedEpisodes > 0 ? `${skippedShows} and ${countOf(skippedEpisodes, "episode")}` : skippedShows;
  return `${countOf(proposed, "episode")} to mark as played, ${allSkipped} skipped`;
}

/** Follows a run this page didn't start, or started before the User left it, and says whether it ended without making its plan. */
function useRunFromElsewhere(startedHere: boolean) {
  const queryClient = useQueryClient();
  const { data, isPending } = useMirrorRun();
  const [madeNoPlan, setMadeNoPlan] = useState(false);
  const followed = useRef<MirrorRun | null>(null);
  const run = startedHere ? null : data;

  useEffect(() => {
    if (startedHere) followed.current = null;
    else if (run) followed.current = run;
    else if (run === null && followed.current) {
      const ended = followed.current;
      followed.current = null;
      void queryClient.refetchQueries({ queryKey: ["mirror-plan"] }).then(() => {
        const plan = queryClient.getQueryData<MirrorPlan | null>(["mirror-plan"]);
        setMadeNoPlan(ended.kind === "plan" && (!plan || new Date(plan.madeAt) < new Date(ended.startedAt)));
      });
    }
  }, [run, startedHere, queryClient]);

  return { kind: run?.kind, isPending, madeNoPlan, dismiss: () => setMadeNoPlan(false) };
}

export function Mirror() {
  const queryClient = useQueryClient();
  const stored = useMirrorPlan();
  const included = useMediaSources(true).data?.filter((s) => s.includedInMirror).length;
  const tooFewIncluded = included !== undefined && included < 2;
  const make = useMutation({
    mutationFn: makeMirrorPlan,
    onSuccess: (plan) => queryClient.setQueryData(["mirror-plan"], plan),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: ["mirror-run"] });
      refreshSignIn(queryClient);
    },
  });
  const apply = useMutation({
    mutationFn: applyMirrorPlan,
    onSuccess: ({ plan, written, notNeeded, failed }) => {
      queryClient.setQueryData(["mirror-plan"], plan);
      if (written > 0) toast.success(`Marked ${countOf(written, "episode")} as played`);
      if (notNeeded > 0) toast.info(`${countOf(notNeeded, "episode")} no longer needed marking`);
      if (failed > 0) toast.error(`${countOf(failed, "episode")} could not be marked`);
    },
    onError: () => queryClient.invalidateQueries({ queryKey: ["mirror-plan"] }),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: ["mirror-run"] });
      void queryClient.invalidateQueries({ queryKey: ["anime"] });
      refreshSignIn(queryClient);
    },
  });
  const elsewhere = useRunFromElsewhere(make.isPending || apply.isPending);
  const making = make.isPending || elsewhere.kind === "plan";
  const marking = apply.isPending || elsewhere.kind === "apply";
  const failedToMake = make.isError || elsewhere.madeNoPlan;

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="Mirror" description="Mark episodes watched on one media source as played on the others." />
      <Card size="sm">
        <CardContent className="flex flex-col gap-3">
          <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-3">
            <div className="flex min-w-0 flex-col gap-0.5">
              <Heading level={2} size={3}>
                Plan
              </Heading>
              {stored.isPending && <Skeleton role="status" aria-label="Loading plan" className="h-6 w-64 max-w-full" />}
              {stored.data && !making && (
                <Text tone="muted">
                  Made <Time value={stored.data.madeAt} /> · {planSummary(stored.data)}
                </Text>
              )}
              {stored.data === null && !making && <Text tone="muted">No plan yet. Make one to see what would be marked as played.</Text>}
            </div>
            <Button
              variant={stored.data ? "outline" : "primary"}
              disabled={stored.isPending || included === undefined || tooFewIncluded || elsewhere.isPending || marking}
              loading={making}
              onClick={() => {
                apply.reset();
                elsewhere.dismiss();
                make.mutate();
              }}
            >
              {stored.data ? "Make a new plan" : "Make a plan"}
            </Button>
          </div>
          {(making || marking) && (
            <Text role="status" size="sm">
              {making ? "Making a plan." : "Marking episodes as played."} You can leave this page and it will carry on.
            </Text>
          )}
          {tooFewIncluded ? (
            <Alert variant="warning">
              <span>
                A plan needs at least two media sources included in Mirror, and you have {included === 0 ? "none" : "one"}.{" "}
                <AppLink to="/media-sources">Choose media sources</AppLink>
              </span>
            </Alert>
          ) : (
            <Text size="xs" tone="muted">
              Making a plan only reads your servers. Nothing is marked as played until you approve it below.
            </Text>
          )}
        </CardContent>
      </Card>
      {stored.isError && <Alert variant="destructive">{stored.error.message}</Alert>}
      {elsewhere.madeNoPlan && !make.isError && <Alert variant="destructive">The last attempt ended without making a plan. Make a new one to see why.</Alert>}
      {make.isError && <Alert variant="destructive">{make.error.message}</Alert>}
      {make.error instanceof TooFewReachable && <UnavailableWarning sources={make.error.unavailable} />}
      {apply.isError && <Alert variant="destructive">{apply.error.message}</Alert>}
      {apply.data && <UnavailableWarning sources={apply.data.unavailableMediaSources}>Changes that could not be checked were left in the plan.</UnavailableWarning>}
      {stored.data && !making && (
        <Plan
          plan={stored.data}
          outdated={failedToMake}
          busy={marking}
          marking={marking}
          onApprove={(changes) => {
            make.reset();
            elsewhere.dismiss();
            apply.mutate(changes);
          }}
        />
      )}
    </div>
  );
}
