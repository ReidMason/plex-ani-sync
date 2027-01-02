import type { MirrorEpisode } from "@/api";

function placeOf({ season, number, lastNumber }: MirrorEpisode) {
  if (season === 0) {
    if (number === null) return "Unnumbered special";
    return lastNumber === null ? `Special ${number}` : `Specials ${number} to ${lastNumber}`;
  }
  if (number === null) return `Season ${season}, unnumbered episode`;
  return `Season ${season}, ${lastNumber === null ? `episode ${number}` : `episodes ${number} to ${lastNumber}`}`;
}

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
