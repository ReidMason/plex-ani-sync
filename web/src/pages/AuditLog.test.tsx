import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { renderApp } from "@/test/renderApp";

const record = (id: number, title: string, createdAt: string, outcome: string, progress: number) => ({
  id,
  anilistId: id,
  title,
  trigger: "manual",
  createdAt,
  before: { status: "CURRENT", progress: 1 },
  after: { status: "CURRENT", progress },
  outcome,
});

const records = [
  record(1, "Bleach", "2025-03-02T10:00:00Z", "failed", 5),
  record(2, "Akira", "2025-03-03T10:00:00Z", "succeeded", 2),
  record(3, "Cowboy Bebop", "2025-03-01T10:00:00Z", "not_attempted", 9),
];

const shownTitles = () =>
  screen
    .getAllByRole("row")
    .slice(1)
    .map((row) => within(row).getAllByRole("cell")[1].textContent?.replace(/ · .*/, ""));

describe("audit log", () => {
  it("shows each record as a table row with its outcome", async () => {
    await renderApp({ "GET /api/audit-records": records }, "/audit");

    const row = (await screen.findByText("Bleach")).closest("tr")!;
    expect(within(row).getByText("Progress 1 → 5")).toBeInTheDocument();
    expect(within(row).getByText("Failed")).toBeInTheDocument();
    expect(within(screen.getByText("Akira").closest("tr")!).getByText("Succeeded")).toBeInTheDocument();
    expect(within(screen.getByText("Cowboy Bebop").closest("tr")!).getByText("Not attempted")).toBeInTheDocument();
  });

  it("shows the absolute time in a tooltip on the relative time", async () => {
    const { user } = await renderApp({ "GET /api/audit-records": records }, "/audit");

    const row = (await screen.findByText("Bleach")).closest("tr")!;
    const time = row.querySelector("time")!;
    expect(time).toHaveAttribute("datetime", "2025-03-02T10:00:00Z");
    await user.hover(time);

    expect((await screen.findAllByText(new Date("2025-03-02T10:00:00Z").toLocaleString())).length).toBeGreaterThan(0);
  });

  it("marks failed outcomes with a destructive badge", async () => {
    await renderApp({ "GET /api/audit-records": records }, "/audit");

    const failed = await screen.findByText("Failed");
    const succeeded = screen.getByText("Succeeded");
    expect(failed.className).not.toBe(succeeded.className);
    expect(failed.className).toContain("destructive");
  });

  it.each([
    ["Show", ["Akira", "Bleach", "Cowboy Bebop"], ["Cowboy Bebop", "Bleach", "Akira"]],
    ["When", ["Cowboy Bebop", "Bleach", "Akira"], ["Akira", "Bleach", "Cowboy Bebop"]],
    ["Change", ["Akira", "Bleach", "Cowboy Bebop"], ["Cowboy Bebop", "Bleach", "Akira"]],
    ["Outcome", ["Bleach", "Cowboy Bebop", "Akira"], ["Akira", "Cowboy Bebop", "Bleach"]],
  ])("sorts by %s", async (column, ascending, descending) => {
    const { user } = await renderApp({ "GET /api/audit-records": records }, "/audit");
    await screen.findByText("Bleach");

    await user.click(screen.getByRole("button", { name: column }));
    expect(shownTitles()).toEqual(ascending);
    expect(screen.getByRole("columnheader", { name: column })).toHaveAttribute("aria-sort", "ascending");

    await user.click(screen.getByRole("button", { name: column }));
    expect(shownTitles()).toEqual(descending);
    expect(screen.getByRole("columnheader", { name: column })).toHaveAttribute("aria-sort", "descending");
  });

  it("shows an empty state when nothing has been synced", async () => {
    await renderApp({ "GET /api/audit-records": [] }, "/audit");

    expect(await screen.findByText("Nothing has been synced yet.")).toBeInTheDocument();
  });
});

describe("AniList changes by a restore", () => {
  const restored = (id: number, before: object | null, after: object | null, outcome = "succeeded", failure?: string) => ({
    ...record(id, "Frieren", "2025-03-02T10:00:00Z", outcome, 1),
    trigger: "restore",
    before,
    after,
    details: { before, after, failure },
  });
  const openRestored = async (entry: object) => {
    await renderApp({ "GET /api/audit-records": [entry] }, "/audit");
    return (await screen.findByText("Frieren")).closest("tr")!;
  };

  it("says so, with every field that changed", async () => {
    const row = await openRestored(restored(1, { status: "CURRENT", progress: 1, score: 50, notes: "Old" }, { status: "CURRENT", progress: 5, score: 80, notes: "New" }));

    expect(row).toHaveTextContent("Frieren · Restore");
    for (const text of ["Progress 1 → 5", "Score 50 of 100 → 80 of 100", "Notes changed"]) expect(row).toHaveTextContent(text);
    expect(row).not.toHaveTextContent("Old");
  });

  it("shows a deletion", async () => {
    expect(await openRestored(restored(1, { status: "CURRENT", progress: 2 }, null))).toHaveTextContent("Deleted from list, was Watching at 2");
  });

  it("shows why one failed or wasn't confirmed", async () => {
    const row = await openRestored(restored(1, null, { status: "CURRENT", progress: 2 }, "unconfirmed", "AniList gave no clear answer"));

    expect(row).toHaveTextContent("Unconfirmed");
    expect(row).toHaveTextContent("AniList gave no clear answer");
  });
});

const mirrorRecord = (id: number, showTitle: string, number: number | null, attemptedAt: string, outcome: string, failure?: string) => ({
  id,
  writtenBy: id === 2 ? "restore" : "mirror",
  trigger: id === 3 ? "scheduled" : "manual",
  markedAs: "watched",
  attemptedAt,
  showTitle,
  episode: { season: 1, number, lastNumber: null, title: `Title ${id}` },
  mediaSource: { url: `http://server-${id}.local:8096`, kind: id === 1 ? "plex" : "jellyfin" },
  outcome,
  failure,
});

const mirrorRecords = [
  mirrorRecord(3, "Frieren", 10, "2025-03-03T10:00:00Z", "succeeded"),
  mirrorRecord(2, "Frieren", 9, "2025-03-02T10:00:00Z", "unconfirmed", "The server gave no clear answer, so it may or may not have been marked"),
  mirrorRecord(1, "Bleach", null, "2025-03-01T10:00:00Z", "failed", "The server answered with an error"),
];

async function openMirrorRecords(mirror: unknown) {
  const rendered = await renderApp({ "GET /api/audit-records": records, "GET /api/mirror/records": mirror }, "/audit");
  await rendered.user.click(await screen.findByRole("tab", { name: "Media servers" }));
  return rendered;
}

const shownEpisodes = () =>
  screen
    .getAllByRole("row")
    .slice(1)
    .map((row) => within(row).getAllByRole("cell")[2].textContent);

describe("media server changes", () => {
  it("shows the show, episode, server, time and outcome of each record, newest first", async () => {
    await openMirrorRecords(mirrorRecords);

    const table = await screen.findByRole("table", { name: "Media server changes" });
    await within(table).findByText("Bleach");
    expect(shownEpisodes()).toEqual(["Season 1, episode 10: Title 3", "Season 1, episode 9: Title 2", "Season 1, unnumbered episode: Title 1"]);
    const oldest = within(within(table).getAllByRole("row")[3]);
    expect(oldest.getByText("Bleach")).toBeInTheDocument();
    expect(oldest.getByText("http://server-1.local:8096")).toBeInTheDocument();
    expect(oldest.getByText("Plex")).toBeInTheDocument();
    expect(oldest.getByRole("time")).toHaveAttribute("datetime", "2025-03-01T10:00:00Z");
    expect(oldest.getByText("Failed")).toBeInTheDocument();
    expect(oldest.getByText("The server answered with an error")).toBeInTheDocument();
  });

  it("says which were scheduled, manual or by a restore", async () => {
    await openMirrorRecords(mirrorRecords);

    const rows = within(await screen.findByRole("table", { name: "Media server changes" })).getAllByRole("row").slice(1);
    expect(rows.map((row) => within(row).getAllByRole("cell")[1].textContent)).toEqual(["Frieren · Scheduled", "Frieren · Restore", "Bleach · Manual"]);
  });

  it("says which came from a webhook", async () => {
    await openMirrorRecords([{ ...mirrorRecords[0], trigger: "webhook" }]);

    const [, row] = within(await screen.findByRole("table", { name: "Media server changes" })).getAllByRole("row");
    expect(within(row).getAllByRole("cell")[1]).toHaveTextContent("Frieren · Webhook");
  });

  it("says which episodes were marked as unwatched", async () => {
    await openMirrorRecords([mirrorRecords[0], { ...mirrorRecords[1], markedAs: "unwatched" }]);

    const rows = within(await screen.findByRole("table", { name: "Media server changes" })).getAllByRole("row").slice(1);
    expect(rows.map((row) => within(row).getAllByRole("cell")[1].textContent)).toEqual(["Frieren · Scheduled", "Frieren · Restore · Marked as unwatched"]);
  });

  it("shows an unconfirmed write as neither a failure nor a success", async () => {
    await openMirrorRecords([mirrorRecords[1]]);

    const badge = await screen.findByText("Unconfirmed");
    expect(badge.className).not.toContain("destructive");
    expect(badge.className).not.toContain("success");
    expect(screen.getByText("The server gave no clear answer, so it may or may not have been marked")).toBeInTheDocument();
    expect(screen.queryByText("Failed")).not.toBeInTheDocument();
    expect(screen.queryByText("Succeeded")).not.toBeInTheDocument();
  });

  it("is kept apart from AniList changes", async () => {
    const { user } = await openMirrorRecords(mirrorRecords);
    await screen.findByText("Season 1, episode 9:", { exact: false });
    expect(screen.queryByText("Akira")).not.toBeInTheDocument();

    await user.click(screen.getByRole("tab", { name: "AniList" }));

    expect(await screen.findByText("Akira")).toBeInTheDocument();
    expect(screen.queryByText("Frieren")).not.toBeInTheDocument();
  });

  it("sorts episodes by show and number", async () => {
    const { user } = await openMirrorRecords(mirrorRecords);
    await screen.findByText("Bleach");

    await user.click(screen.getByRole("button", { name: "Show" }));

    expect(shownEpisodes()).toEqual(["Season 1, unnumbered episode: Title 1", "Season 1, episode 9: Title 2", "Season 1, episode 10: Title 3"]);
  });

  it("says when there is no history yet", async () => {
    await openMirrorRecords([]);

    expect(await screen.findByText("No episodes have been marked on your media servers yet.")).toBeInTheDocument();
  });

  it("says when it could not be loaded", async () => {
    await openMirrorRecords({ status: 500 });

    expect(await screen.findByRole("alert")).toHaveTextContent("Could not load the media server changes");
  });
});
