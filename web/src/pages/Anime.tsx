import { Link } from "@tanstack/react-router";
import { Fragment } from "react";

import { type AnimeShow, useAnime } from "@/api";
import { PageHeader } from "@/components/PageHeader";
import { Card } from "@/components/ui/card";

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
    <span className="flex shrink-0 gap-1.5 text-xs text-muted-foreground">
      {Object.entries({ TVDB: ids.tvdb, TMDB: ids.tmdb }).map(([name, id]) => (
        <span key={name} className="rounded border border-border px-1.5 py-0.5">
          {name} {id ?? "none"}
        </span>
      ))}
    </span>
  );
}

function MappingTable({ show }: { show: AnimeShow }) {
  return (
    <div className="grid grid-cols-[auto_1fr_auto_1fr] items-baseline gap-x-3 gap-y-1.5 text-sm">
      <span className="col-span-2 text-xs uppercase tracking-wide text-muted-foreground">Plex</span>
      <span />
      <span className="text-xs uppercase tracking-wide text-muted-foreground">AniList</span>
      {show.seasons.map((season) => {
        const mappings = show.mappings.filter((m) => m.season === season.number).sort((x, y) => x.firstEpisode - y.firstEpisode);
        const gaps = uncoveredRanges(season, mappings);
        return (
          <Fragment key={season.number}>
            {mappings.map((m) => (
              <Fragment key={`${m.firstEpisode}-${m.anilistId}`}>
                <span className="font-medium">{seasonName(season.number)}</span>
                <span>eps {range(m.firstEpisode, m.lastEpisode)}</span>
                <span aria-hidden className="text-muted-foreground">
                  →
                </span>
                <span>
                  <a
                    href={`https://anilist.co/anime/${m.anilistId}`}
                    target="_blank"
                    rel="noreferrer"
                    className="text-primary hover:underline"
                  >
                    {m.anilistId} ↗
                  </a>{" "}
                  <span className="text-muted-foreground">eps {range(m.entryFirstEpisode, m.entryLastEpisode)}</span>
                </span>
              </Fragment>
            ))}
            {gaps.map(([first, last]) => (
              <Fragment key={`gap-${first}`}>
                <span className="font-medium">{seasonName(season.number)}</span>
                <span>eps {range(first, last)}</span>
                <span aria-hidden className="text-muted-foreground">
                  →
                </span>
                <span className="text-destructive">not mapped</span>
              </Fragment>
            ))}
          </Fragment>
        );
      })}
    </div>
  );
}

function ShowRow({ show }: { show: AnimeShow }) {
  const watched = show.seasons.reduce((n, s) => n + s.episodes.filter((e) => e.watched).length, 0);
  const total = show.seasons.reduce((n, s) => n + s.episodes.length, 0);
  return (
    <li className="px-4 py-3">
      <details>
        <summary className="flex cursor-pointer flex-col gap-1">
          <span className="flex items-baseline justify-between gap-4">
            <span className="font-medium">{show.title}</span>
            <IdBadges ids={show.externalIds} />
          </span>
          {show.status !== "mapped" && show.reason && <span className="text-sm text-destructive">{show.reason}</span>}
        </summary>
        <div className="mt-3 flex flex-col gap-3 pl-4">
          <MappingTable show={show} />
          <details>
            <summary className="cursor-pointer text-sm text-muted-foreground">
              Episodes watched ({watched}/{total})
            </summary>
            <ul className="mt-2 flex flex-col gap-2">
              {show.seasons.map((season) => (
                <li key={season.number}>
                  <p className="text-sm font-medium">{seasonName(season.number)}</p>
                  <ul className="mt-1 pl-4 text-sm">
                    {season.episodes.map((e) => (
                      <li key={e.number} className={e.watched ? "" : "text-muted-foreground"}>
                        {e.watched ? "✓" : "·"} {e.number}. {e.title}
                      </li>
                    ))}
                  </ul>
                </li>
              ))}
            </ul>
          </details>
        </div>
      </details>
    </li>
  );
}

function StatusSection({ status, shows }: { status: AnimeShow["status"]; shows: AnimeShow[] }) {
  if (shows.length === 0) return null;
  return (
    <details>
      <summary className="cursor-pointer font-display text-lg font-semibold">
        {statusLabels[status]} ({shows.length})
      </summary>
      <Card className="mt-2 gap-0 py-0">
        <ul className="divide-y divide-border">
          {shows.map((show, i) => (
            <ShowRow key={`${show.mediaSourceId}-${i}`} show={show} />
          ))}
        </ul>
      </Card>
    </details>
  );
}

export function Anime() {
  const anime = useAnime();
  const byStatus = (status: AnimeShow["status"]) => (anime.data ?? []).filter((show) => show.status === status);

  return (
    <>
      <PageHeader title="Mappings" description="Shows in your anime libraries and how they map to AniList." />
      {anime.isPending && <p className="text-muted-foreground">Loading from Plex</p>}
      {anime.isError && <p className="text-destructive">{anime.error.message}</p>}
      {anime.isSuccess && anime.data.length === 0 && (
        <p className="text-muted-foreground">
          No anime yet. Pick libraries on the{" "}
          <Link to="/media-sources" className="text-primary hover:underline">
            Media sources
          </Link>{" "}
          page.
        </p>
      )}
      {anime.isSuccess && anime.data.length > 0 && (
        <div className="flex flex-col gap-6">
          <StatusSection status="needs_review" shows={byStatus("needs_review")} />
          <StatusSection status="unmapped" shows={byStatus("unmapped")} />
          <StatusSection status="mapped" shows={byStatus("mapped")} />
        </div>
      )}
    </>
  );
}
