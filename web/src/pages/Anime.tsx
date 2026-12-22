import { AppLink } from "@/components/AppLink";
import { AutoHeight } from "@/components/AutoHeight";
import { type AnimeShow, useAnime } from "@/api";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
  Alert,
  Badge,
  EmptyState,
  PageHeader,
  Progress,
  Skeleton,
  StatusDot,
  SwapFade,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  Text,
  TextLink,
} from "@reidmason/ui";

const statusLabels: Record<AnimeShow["status"], string> = {
  mapped: "Mapped",
  needs_review: "Needs review",
  unmapped: "Unmapped",
};

function range(first: number, last: number | null) {
  if (last === null) return `${first}+`;
  return first === last ? `${first}` : `${first}-${last}`;
}

type Season = AnimeShow["seasons"][number];
type Mapping = AnimeShow["mappings"][number];

function seasonName(n: number) {
  return n === 0 ? "Specials" : `Season ${n}`;
}

function uncoveredRanges(season: Season, mappings: Mapping[]): [number, number][] {
  const covered = (n: number) => mappings.some((m) => n >= m.firstEpisode && (m.lastEpisode === null || n <= m.lastEpisode));
  const ranges: [number, number][] = [];
  for (const { number } of season.episodes) {
    if (covered(number)) continue;
    const last = ranges[ranges.length - 1];
    if (last && last[1] === number - 1) last[1] = number;
    else ranges.push([number, number]);
  }
  return ranges;
}

function IdBadges({ ids }: { ids: AnimeShow["externalIds"] }) {
  return (
    <span className="flex shrink-0 gap-1.5">
      {Object.entries({ TVDB: ids.tvdb, TMDB: ids.tmdb }).map(([name, id]) => (
        <Badge key={name} size="sm">
          {name} {id ?? "none"}
        </Badge>
      ))}
    </span>
  );
}

function MappingTable({ show }: { show: AnimeShow }) {
  return (
    <Table density="compact">
      <TableHeader>
        <TableRow>
          <TableHead>Plex season</TableHead>
          <TableHead>Plex episodes</TableHead>
          <TableHead>AniList</TableHead>
          <TableHead>AniList episodes</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {show.seasons.flatMap((season) => {
          const mappings = show.mappings.filter((m) => m.season === season.number).sort((x, y) => x.firstEpisode - y.firstEpisode);
          const gaps = uncoveredRanges(season, mappings);
          return [
            ...mappings.map((m) => (
              <TableRow key={`${season.number}-${m.firstEpisode}-${m.anilistId}`}>
                <TableCell>{seasonName(season.number)}</TableCell>
                <TableCell>eps {range(m.firstEpisode, m.lastEpisode)}</TableCell>
                <TableCell>
                  <TextLink href={`https://anilist.co/anime/${m.anilistId}`} target="_blank" rel="noreferrer">
                    {m.anilistId} ↗
                  </TextLink>
                </TableCell>
                <TableCell>eps {range(m.entryFirstEpisode, m.entryLastEpisode)}</TableCell>
              </TableRow>
            )),
            ...gaps.map(([first, last]) => (
              <TableRow key={`${season.number}-gap-${first}`}>
                <TableCell>{seasonName(season.number)}</TableCell>
                <TableCell>eps {range(first, last)}</TableCell>
                <TableCell><Text as="span" tone="destructive">not mapped</Text></TableCell>
                <TableCell />
              </TableRow>
            )),
          ];
        })}
      </TableBody>
    </Table>
  );
}

function EpisodesWatched({ show }: { show: AnimeShow }) {
  const watched = show.seasons.reduce((n, s) => n + s.episodes.filter((e) => e.watched).length, 0);
  const total = show.seasons.reduce((n, s) => n + s.episodes.length, 0);
  return (
    <Accordion type="single" collapsible>
      <AccordionItem value="episodes">
        <AccordionTrigger summary={<Progress value={watched} max={total} size="sm" aria-label="Watched" />}>
          Episodes watched ({watched}/{total})
        </AccordionTrigger>
        <AccordionContent>
          <ul className="flex flex-col gap-2">
            {show.seasons.map((season) => (
              <li key={season.number}>
                <p className="text-sm font-medium">{seasonName(season.number)}</p>
                <ul className="mt-1 pl-4 text-sm">
                  {season.episodes.map((e) => (
                    <li key={e.number} className={`flex items-center gap-2 ${e.watched ? "" : "text-muted-foreground"}`}>
                      <StatusDot variant={e.watched ? "success" : "neutral"} aria-label={e.watched ? "Watched" : "Not watched"} />
                      {e.number}. {e.title}
                    </li>
                  ))}
                </ul>
              </li>
            ))}
          </ul>
        </AccordionContent>
      </AccordionItem>
    </Accordion>
  );
}

function ShowList({ shows }: { shows: AnimeShow[] }) {
  return (
    <Accordion type="multiple">
      {shows.map((show, i) => (
        <AccordionItem key={`${show.mediaSourceId}-${i}`} value={`${show.mediaSourceId}-${i}`}>
          <AccordionTrigger summary={show.status !== "mapped" && show.reason ? <Text as="span" tone="destructive">{show.reason}</Text> : undefined}>
            <span className="flex items-baseline justify-between gap-4">
              <span>{show.title}</span>
              <IdBadges ids={show.externalIds} />
            </span>
          </AccordionTrigger>
          <AccordionContent>
            <div className="flex flex-col gap-3">
              <MappingTable show={show} />
              <EpisodesWatched show={show} />
            </div>
          </AccordionContent>
        </AccordionItem>
      ))}
    </Accordion>
  );
}

const statusOrder: AnimeShow["status"][] = ["needs_review", "unmapped", "mapped"];

export function Anime() {
  const anime = useAnime();

  return (
    <>
      <PageHeader title="Mappings" description="Shows in your anime libraries and how they map to AniList." />
      <AutoHeight>
        {anime.isPending ? (
          <div role="status" aria-label="Loading from Plex">
            <Skeleton className="h-10 w-full" />
          </div>
        ) : (
          <SwapFade swapKey="ready" className="flex flex-col gap-6">
            {anime.isError && <Alert variant="destructive">{anime.error.message}</Alert>}
            {anime.isSuccess && anime.data.length === 0 && (
              <EmptyState
                title="No anime yet"
                description={
                  <>
                    Pick libraries on the <AppLink to="/media-sources">Media sources</AppLink> page.
                  </>
                }
              />
            )}
            {anime.isSuccess && anime.data.length > 0 && <StatusTabs shows={anime.data} />}
          </SwapFade>
        )}
      </AutoHeight>
    </>
  );
}

function StatusTabs({ shows }: { shows: AnimeShow[] }) {
  const grouped = new Map(statusOrder.map((status) => [status, shows.filter((show) => show.status === status)]));
  const byStatus = (status: AnimeShow["status"]) => grouped.get(status) ?? [];
  const initial = statusOrder.find((status) => byStatus(status).length > 0) ?? "needs_review";
  return (
    <Tabs defaultValue={initial}>
      <TabsList>
        {statusOrder.map((status) => (
          <TabsTrigger key={status} value={status} count={byStatus(status).length}>
            {statusLabels[status]}
          </TabsTrigger>
        ))}
      </TabsList>
      {statusOrder.map((status) => (
        <TabsContent key={status} value={status}>
          <ShowList shows={byStatus(status)} />
        </TabsContent>
      ))}
    </Tabs>
  );
}
