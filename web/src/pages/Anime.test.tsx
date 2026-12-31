import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { renderApp } from "@/test/renderApp";

const episode = (number: number, watched: boolean) => ({ number, title: `Episode ${number}`, watched, lastWatchedAt: null });

const partlyMapped = {
  mediaSources: [{ id: 1, url: "http://plex.local:32400", kind: "plex" }],
  title: "Partly Mapped Show",
  status: "needs_review",
  reason: "Episode 2 has no AniList entry",
  externalIds: { tvdb: "111", tmdb: null },
  mappings: [{ season: 1, firstEpisode: 1, lastEpisode: 1, anilistId: 42, entryFirstEpisode: 1, entryLastEpisode: 1 }],
  seasons: [{ number: 1, episodes: [episode(1, true), episode(2, false)] }],
};

const fullyMapped = {
  mediaSources: [{ id: 1, url: "http://plex.local:32400", kind: "plex" }],
  title: "Fully Mapped Show",
  status: "mapped",
  reason: "",
  externalIds: { tvdb: "222", tmdb: "333" },
  mappings: [{ season: 1, firstEpisode: 1, lastEpisode: null, anilistId: 77, entryFirstEpisode: 1, entryLastEpisode: null }],
  seasons: [{ number: 1, episodes: [episode(1, true)] }],
};

describe("mappings page", () => {
  it("shows each status as a tab with its show count", async () => {
    await renderApp({ "GET /api/anime": [partlyMapped, fullyMapped] }, "/mappings");

    expect(await screen.findByRole("tab", { name: /Needs review/ })).toHaveTextContent("1");
    expect(screen.getByRole("tab", { name: /Mapped/ })).toHaveTextContent("1");
    expect(screen.getByText("Partly Mapped Show")).toBeInTheDocument();
    expect(screen.queryByText("Fully Mapped Show")).not.toBeInTheDocument();
  });

  it("switches tabs to show the shows with that status", async () => {
    const { user } = await renderApp({ "GET /api/anime": [partlyMapped, fullyMapped] }, "/mappings");

    await user.click(await screen.findByRole("tab", { name: /^Mapped/ }));

    expect(screen.getByText("Fully Mapped Show")).toBeInTheDocument();
    expect(screen.queryByText("Partly Mapped Show")).not.toBeInTheDocument();
  });

  it("expands a show to reveal its mappings, unmapped gaps and watched episodes", async () => {
    const { user } = await renderApp({ "GET /api/anime": [partlyMapped] }, "/mappings");

    expect(await screen.findByText("Episode 2 has no AniList entry")).toBeInTheDocument();
    expect(screen.getByText("TVDB 111")).toBeInTheDocument();
    expect(screen.getByText("TMDB none")).toBeInTheDocument();
    expect(screen.queryByRole("table")).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /Partly Mapped Show/ }));

    const table = screen.getByRole("table");
    const rows = within(table).getAllByRole("row");
    expect(within(rows[1]).getByRole("link", { name: /42/ })).toHaveAttribute("href", "https://anilist.co/anime/42");
    expect(within(rows[2]).getByText("eps 2")).toBeInTheDocument();
    expect(within(rows[2]).getByText("not mapped")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /Episodes watched/ }));
    expect(screen.getByText("1. Episode 1").parentElement).toContainElement(screen.getByLabelText("Watched", { selector: "span" }));
    expect(screen.getByText("2. Episode 2").parentElement).toContainElement(screen.getByLabelText("Not watched"));
  });

  it("names both media sources on the one row of a show they share", async () => {
    const shared = {
      ...partlyMapped,
      mediaSources: [
        { id: 1, url: "http://plex.local:32400", kind: "plex" },
        { id: 2, url: "https://plex.example.com", kind: "plex" },
      ],
    };
    await renderApp({ "GET /api/anime": [shared] }, "/mappings");

    const rows = await screen.findAllByRole("button", { name: /Partly Mapped Show/ });
    expect(rows).toHaveLength(1);
    expect(within(rows[0]).getByText("http://plex.local:32400")).toBeInTheDocument();
    expect(within(rows[0]).getByText("https://plex.example.com")).toBeInTheDocument();
  });

  it("names the only media source of a show", async () => {
    await renderApp({ "GET /api/anime": [partlyMapped] }, "/mappings");

    const row = await screen.findByRole("button", { name: /Partly Mapped Show/ });
    expect(within(row).getByText("http://plex.local:32400")).toBeInTheDocument();
    expect(within(row).getAllByText(/^https?:/)).toHaveLength(1);
  });

  it("points to media sources when there is no anime", async () => {
    await renderApp({ "GET /api/anime": [] }, "/mappings");

    expect(await screen.findByText("No anime yet")).toBeInTheDocument();
    expect(within(screen.getByRole("main")).getByRole("link", { name: "Media sources" })).toBeInTheDocument();
  });
});
