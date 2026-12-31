import { useMutation, useQueryClient } from "@tanstack/react-query";

import { type MirrorEpisode, type MirrorPlan, TooFewReachable, makeMirrorPlan, useMediaSources, useMirrorPlan } from "@/api";
import { AppLink } from "@/components/AppLink";
import { MediaSourceKind } from "@/components/MediaSourceKind";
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
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
  Heading,
  List,
  ListItem,
  PageHeader,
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

const episodeCount = (episodes: MirrorEpisode[]) => episodes.reduce((total, e) => total + heldBy(e), 0);

function Episodes({ episodes }: { episodes: MirrorEpisode[] }) {
  return (
    <ul className="flex flex-col gap-1 text-sm">
      {episodes.map((e, i) => (
        <li key={i}>
          <span className="text-muted-foreground">
            {placeOf(e)}
            {e.title && ": "}
          </span>
          {e.title}
        </li>
      ))}
    </ul>
  );
}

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
        <Episodes episodes={server.episodes} />
      </AccordionContent>
    </AccordionItem>
  );
}

function Changes({ plan }: { plan: MirrorPlan }) {
  const incomplete = plan.mediaSourcesWithoutAnimeLibraries.length > 0;
  if (plan.shows.length === 0) {
    if (plan.skipped.length > 0) return <Text tone="muted">Nothing to mark as played, apart from what was skipped.</Text>;
    if (incomplete) return <Text tone="muted">Nothing to mark as played on the servers that could be compared.</Text>;
    return (
      <Text tone="muted">
        {plan.unavailableMediaSources.length > 0 ? "The servers that could be read already agree." : "Every included server already agrees."} There is
        nothing to mark as played.
      </Text>
    );
  }
  return (
    <section className="flex flex-col gap-2">
      <Heading level={2} size={3}>
        Shows to change ({plan.shows.length})
      </Heading>
      <List>
        {plan.shows.map((show) => (
          <ListItem key={show.tvdbId} className="flex-col items-stretch gap-2">
            <Heading level={3} size={4}>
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
    </section>
  );
}

function Skipped({ skipped }: { skipped: MirrorPlan["skipped"] }) {
  if (skipped.length === 0) return null;
  return (
    <Collapsible>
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
              {s.episodes.length > 0 && <Episodes episodes={s.episodes} />}
            </ListItem>
          ))}
        </List>
      </CollapsibleContent>
    </Collapsible>
  );
}

function Plan({ plan }: { plan: MirrorPlan }) {
  const withoutLibraries = plan.mediaSourcesWithoutAnimeLibraries;
  return (
    <SwapFade swapKey={plan.madeAt} className="flex flex-col gap-6">
      <UnavailableWarning sources={plan.unavailableMediaSources}>This plan was made from the other included servers.</UnavailableWarning>
      {withoutLibraries.length > 0 && (
        <Alert variant="warning" className="wrap-anywhere">
          No anime libraries are chosen on {withoutLibraries.map((s) => s.url).join(", ")}, so there was nothing to compare.{" "}
          <AppLink to="/media-sources">Choose anime libraries</AppLink>
        </Alert>
      )}
      <Changes plan={plan} />
      <Skipped skipped={plan.skipped} />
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

export function Mirror() {
  const queryClient = useQueryClient();
  const stored = useMirrorPlan();
  const included = useMediaSources(true).data?.filter((s) => s.includedInMirror).length;
  const tooFewIncluded = included !== undefined && included < 2;
  const make = useMutation({
    mutationFn: makeMirrorPlan,
    onSuccess: (plan) => queryClient.setQueryData(["mirror-plan"], plan),
    onSettled: () => refreshSignIn(queryClient),
  });

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="Mirror" description="See which episodes watched on one media source are still unplayed on the others." />
      <Card size="sm">
        <CardContent className="flex flex-col gap-3">
          <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-3">
            <div className="flex min-w-0 flex-col gap-0.5">
              <Heading level={2} size={3}>
                Plan
              </Heading>
              {stored.isPending && <Skeleton role="status" aria-label="Loading plan" className="h-6 w-64 max-w-full" />}
              {stored.data && (
                <Text tone="muted">
                  Made <Time value={stored.data.madeAt} /> · {planSummary(stored.data)}
                </Text>
              )}
              {stored.data === null && <Text tone="muted">No plan yet. Make one to see what would be marked as played.</Text>}
            </div>
            <Button
              variant={stored.data ? "outline" : "primary"}
              disabled={stored.isPending || included === undefined || tooFewIncluded}
              loading={make.isPending}
              onClick={() => make.mutate()}
            >
              {stored.data ? "Make a new plan" : "Make a plan"}
            </Button>
          </div>
          {tooFewIncluded ? (
            <Alert variant="warning">
              <span>
                A plan needs at least two media sources included in Mirror, and you have {included === 0 ? "none" : "one"}.{" "}
                <AppLink to="/media-sources">Choose media sources</AppLink>
              </span>
            </Alert>
          ) : (
            <Text size="xs" tone="muted">
              Making a plan only reads your servers. Nothing is marked as played.
            </Text>
          )}
        </CardContent>
      </Card>
      {stored.isError && <Alert variant="destructive">{stored.error.message}</Alert>}
      {make.isError && <Alert variant="destructive">{make.error.message}</Alert>}
      {make.error instanceof TooFewReachable && <UnavailableWarning sources={make.error.unavailable} />}
      {stored.data && <Plan plan={stored.data} />}
    </div>
  );
}
