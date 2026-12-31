import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { FakeRoutes } from "@/test/fakeApi";
import { renderApp } from "@/test/renderApp";

const plex = { id: 1, url: "http://plex.local:32400", kind: "plex" };
const jellyfin = { id: 2, url: "http://jellyfin.local:8096", kind: "jellyfin" };
const listed = (source: object, includedInMirror = true, needsSignIn = false) => ({ ...source, includedInMirror, needsSignIn });

const episode = (season: number, number: number, title: string) => ({ season, number, title, itemIds: [`${season}-${number}`] });

const plan = {
  madeAt: new Date(Date.now() - 2 * 60 * 60 * 1000).toISOString(),
  shows: [
    {
      tvdbId: 77,
      title: "Frieren",
      mediaSources: [
        { ...plex, episodes: [episode(1, 1, "The Journey's End")] },
        { ...jellyfin, episodes: [episode(1, 2, "It Didn't Have to Be Magic"), episode(2, 1, "Shall We Go, Then?")] },
      ],
    },
    { tvdbId: 78, title: "Bleach", mediaSources: [{ ...plex, episodes: [episode(1, 5, "Beat the Invisible Enemy!")] }] },
  ],
  skipped: [],
  unavailableMediaSources: [],
  mediaSourcesWithoutAnimeLibraries: [],
};

const agreed = { ...plan, shows: [] };
const noPlan = { status: 404, body: { error: "no_plan" } };

const openMirror = (routes: FakeRoutes = {}) =>
  renderApp({ "GET /api/media-sources": [listed(plex), listed(jellyfin)], "GET /api/mirror/plan": plan, ...routes }, "/mirror");

const serversOf = async (title: string) => within((await screen.findByRole("heading", { name: title })).closest("li")!);

describe("Mirror page", () => {
  it("is reached from the navigation", async () => {
    const { user } = await renderApp({ "GET /api/mirror/plan": noPlan }, "/media-sources");

    await user.click(await screen.findByRole("link", { name: "Mirror" }));

    expect(await screen.findByRole("heading", { level: 1, name: "Mirror" })).toBeVisible();
  });

  it("groups episodes by show, then server, and lists them once expanded", async () => {
    const { user } = await openMirror();

    const frieren = await serversOf("Frieren");
    expect(frieren.getAllByRole("button")).toHaveLength(2);
    expect(frieren.getByRole("button", { name: /Plex.*plex\.local.*1 episode$/ })).toBeVisible();
    expect(screen.queryByText(/It Didn't Have to Be Magic/)).not.toBeInTheDocument();

    await user.click(frieren.getByRole("button", { name: /Jellyfin.*jellyfin\.local.*2 episodes/ }));

    const episodes = await frieren.findAllByRole("listitem");
    expect(episodes.map((e) => e.textContent)).toEqual(["Season 1, episode 2: It Didn't Have to Be Magic", "Season 2, episode 1: Shall We Go, Then?"]);
    expect((await serversOf("Bleach")).getAllByRole("button")).toHaveLength(1);
  });

  it("says when the plan was made and how much it would change", async () => {
    await openMirror();

    expect(await screen.findByText(/^Made/)).toHaveTextContent("Made 2 hours ago · 4 episodes to mark as played, 0 shows skipped");
  });

  it("makes the first plan and shows it", async () => {
    const { user } = await openMirror({ "GET /api/mirror/plan": noPlan, "POST /api/mirror/plan": plan });
    expect(await screen.findByText(/No plan yet/)).toBeVisible();

    await user.click(screen.getByRole("button", { name: "Make a plan" }));

    expect(await screen.findByRole("heading", { name: "Frieren" })).toBeVisible();
    expect(screen.getByRole("button", { name: "Make a new plan" })).toBeEnabled();
  });

  it("replaces the plan with a new one", async () => {
    const { user } = await openMirror({ "POST /api/mirror/plan": agreed });
    await screen.findByRole("heading", { name: "Frieren" });

    await user.click(screen.getByRole("button", { name: "Make a new plan" }));

    expect(await screen.findByText(/Every included server already agrees/)).toBeVisible();
    expect(screen.queryByRole("heading", { name: "Frieren" })).not.toBeInTheDocument();
  });

  it.each([
    ["none", [listed(plex, false), listed(jellyfin, false)]],
    ["one", [listed(plex), listed(jellyfin, false)]],
  ])("says why a plan can't be made with %s of the servers included, and keeps showing the last one", async (_, sources) => {
    await openMirror({ "GET /api/media-sources": sources });

    const reason = await screen.findByText(/at least two media sources/);
    expect(within(reason).getByRole("link", { name: /media sources/i })).toHaveAttribute("href", "/media-sources");
    expect(await screen.findByRole("button", { name: "Make a new plan" })).toBeDisabled();
    expect(screen.getByRole("heading", { name: "Frieren" })).toBeVisible();
  });

  it("names the servers a plan is missing and which need signing in again", async () => {
    const unavailableMediaSources = [
      { ...plex, id: 3, url: "http://attic:32400", needsSignIn: false },
      { ...jellyfin, id: 4, url: "http://cabin:8096", needsSignIn: true },
    ];
    await openMirror({
      "GET /api/media-sources": [listed(plex), listed(jellyfin), listed(unavailableMediaSources[0]), listed(unavailableMediaSources[1], true, true)],
      "GET /api/mirror/plan": { ...agreed, unavailableMediaSources },
    });

    const expired = await screen.findByText(/sign-in has expired/);
    expect(expired).toHaveTextContent("http://cabin:8096");
    expect(expired).not.toHaveTextContent("http://attic:32400");
    expect(expired.closest("[role]")).toHaveTextContent("Could not read http://attic:32400.");
    expect(screen.getByText(/The servers that could be read already agree/)).toBeVisible();
  });

  it("explains when too few servers could be read and keeps the last plan", async () => {
    const { user } = await openMirror({
      "POST /api/mirror/plan": { status: 502, body: { error: "too_few_reachable", unavailableMediaSources: [{ ...jellyfin, needsSignIn: false }] } },
    });
    await user.click(await screen.findByRole("button", { name: "Make a new plan" }));

    expect(await screen.findByText(/Fewer than two included servers could be read/)).toBeVisible();
    expect(screen.getByText(/Could not read http:\/\/jellyfin\.local:8096/)).toBeVisible();
    expect(screen.getByRole("heading", { name: "Frieren" })).toBeVisible();
  });

  it("explains when a sync is running", async () => {
    const { user } = await openMirror({ "POST /api/mirror/plan": { status: 409, body: { error: "sync_in_progress" } } });
    await user.click(await screen.findByRole("button", { name: "Make a new plan" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("A sync or Mirror plan is already running");
  });

  it("lists skipped shows with their server and reason", async () => {
    const skipped = [{ title: "Mystery Show", mediaSource: plex, reason: "No TVDB ID found for this show" }];
    const { user } = await openMirror({ "GET /api/mirror/plan": { ...plan, skipped } });

    await user.click(await screen.findByRole("button", { name: /Skipped \(1\)/ }));

    const row = (await screen.findByText("Mystery Show")).closest("li");
    expect(row).toHaveTextContent("http://plex.local:32400");
    expect(row).toHaveTextContent("No TVDB ID found for this show");
  });

  it("says when an included server has no anime libraries to compare", async () => {
    await openMirror({ "GET /api/mirror/plan": { ...agreed, mediaSourcesWithoutAnimeLibraries: [jellyfin] } });

    expect(await screen.findByText(/No anime libraries are chosen on http:\/\/jellyfin\.local:8096/)).toBeVisible();
    await waitFor(() => expect(screen.queryByText(/Every included server already agrees/)).not.toBeInTheDocument());
  });
});
