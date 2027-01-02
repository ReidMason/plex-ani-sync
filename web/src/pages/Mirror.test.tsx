import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { FakeRoutes } from "@/test/fakeApi";
import { renderApp } from "@/test/renderApp";

const plex = { id: 1, url: "http://plex.local:32400", kind: "plex" };
const jellyfin = { id: 2, url: "http://jellyfin.local:8096", kind: "jellyfin" };
const listed = (source: object, mirrorDirection = "both_ways", needsSignIn = false) => ({ ...source, mirrorDirection, needsSignIn });

const episode = (season: number, number: number | null, title: string, lastNumber: number | null = null) => ({
  season,
  number,
  lastNumber,
  title,
  itemIds: [`${season}-${number}-${title}`],
});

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
};

const agreed = { ...plan, shows: [] };
const lastRun = {
  ranAt: new Date(Date.now() - 3 * 60 * 60 * 1000).toISOString(),
  trigger: "manual",
  marked: 4,
  unwatched: 0,
  notNeeded: 0,
  alreadyUnwatched: 0,
  playedSince: 0,
  failed: [],
  skipped: [],
  unavailableMediaSources: [],
};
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

  it("has nothing to tick or apply", async () => {
    await openMirror();
    await screen.findByRole("heading", { name: "Frieren" });

    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Mark / })).not.toBeInTheDocument();
  });

  it("groups episodes by show, then server, and lists them once expanded", async () => {
    const { user } = await openMirror();

    const frieren = await serversOf("Frieren");
    expect(frieren.getAllByRole("button", { name: /http/ })).toHaveLength(2);
    expect(frieren.getByRole("button", { name: /Plex.*plex\.local.*1 episode$/ })).toBeVisible();
    expect(screen.queryByText(/It Didn't Have to Be Magic/)).not.toBeInTheDocument();

    await user.click(frieren.getByRole("button", { name: /Jellyfin.*jellyfin\.local.*2 episodes/ }));

    const episodes = await frieren.findAllByRole("listitem");
    expect(episodes.map((e) => e.textContent)).toEqual(["Season 1, episode 2: It Didn't Have to Be Magic", "Season 2, episode 1: Shall We Go, Then?"]);
    expect((await serversOf("Bleach")).getAllByRole("button", { name: /http/ })).toHaveLength(1);
  });

  it("names specials, files holding several episodes and episodes without a number", async () => {
    const episodes = [episode(0, 4, "Mini Anime"), episode(1, null, "Recap"), episode(1, null, "Preview"), episode(1, 5, "Phantoms of the Dead", 6)];
    const { user } = await openMirror({ "GET /api/mirror/plan": { ...plan, shows: [{ tvdbId: 77, title: "Frieren", mediaSources: [{ ...plex, episodes }] }] } });
    const frieren = await serversOf("Frieren");
    await user.click(frieren.getByRole("button", { name: /Plex/ }));

    expect((await frieren.findAllByRole("listitem")).map((e) => e.textContent)).toEqual([
      "Special 4: Mini Anime",
      "Season 1, unnumbered episode: Recap",
      "Season 1, unnumbered episode: Preview",
      "Season 1, episodes 5 to 6: Phantoms of the Dead",
    ]);
    expect(screen.getByText(/^Made/)).toHaveTextContent("5 episodes to mark as played");
  });

  it("says when the plan was made and how much it would change", async () => {
    await openMirror();

    expect(await screen.findByText(/^Made/)).toHaveTextContent("Made 2 hours ago · 4 episodes to mark as played, 0 shows skipped");
  });

  describe("with an episode to mark unwatched", () => {
    const unwatch = { ...episode(1, 2, "It Didn't Have to Be Magic"), markAs: "unwatched" };
    const play = { ...episode(1, 3, "Killing Magic"), markAs: "watched" };
    const planOn = (server: object, episodes: object[]) => ({ ...plan, shows: [{ tvdbId: 77, title: "Frieren", mediaSources: [{ ...server, episodes }] }] });

    it("labels it in the same list, counts it apart and says what it clears", async () => {
      const { user } = await openMirror({ "GET /api/mirror/plan": planOn(jellyfin, [unwatch, play]) });

      expect(await screen.findByText(/^Made/)).toHaveTextContent("1 episode to mark as played, 1 to mark unwatched, 0 shows skipped");
      expect(screen.getByText(/clears their play dates, play counts and resume positions, so Mirror now backs the server up first/)).toBeVisible();
      const frieren = await serversOf("Frieren");
      await user.click(frieren.getByRole("button", { name: /Jellyfin/ }));

      expect((await frieren.findAllByRole("listitem")).map((e) => e.textContent)).toEqual([
        "Season 1, episode 2: It Didn't Have to Be Magic Mark unwatched",
        "Season 1, episode 3: Killing Magic",
      ]);
    });

    it("doesn't say Plex will show it as watched", async () => {
      await openMirror({ "GET /api/mirror/plan": planOn(plex, [unwatch]) });
      await screen.findByRole("heading", { name: "Frieren" });

      expect(screen.queryByText(/^Plex will show/)).not.toBeInTheDocument();
    });

    it("says how many the last run marked, left alone and couldn't mark", async () => {
      const failed = [{ title: "Frieren", mediaSource: jellyfin, reason: "The server could not be backed up first", markAs: "unwatched", episodes: [episode(1, 4, "The Land Where Souls Rest")] }];
      await openMirror({ "GET /api/mirror/last-run": { ...lastRun, unwatched: 2, alreadyUnwatched: 1, playedSince: 3, failed } });

      expect(await screen.findByText(/^Last ran/)).toHaveTextContent(
        "4 episodes marked as played, 2 marked unwatched, 1 failed, 1 marked unwatched in the meantime, 3 kept as played again in the meantime, 0 shows skipped",
      );
      expect(screen.getByText("Mark unwatched")).toBeVisible();
      expect(screen.getByText("The server could not be backed up first")).toBeVisible();
    });
  });

  it("doesn't mention unwatches when there are none", async () => {
    await openMirror();
    await screen.findByRole("heading", { name: "Frieren" });

    expect(screen.queryByText(/(to mark|labelled "Mark|marked) unwatched/)).not.toBeInTheDocument();
  });

  it("makes the first plan and shows it", async () => {
    const { user } = await openMirror({ "GET /api/mirror/plan": noPlan, "POST /api/mirror/plan": plan });
    expect(await screen.findByText(/No plan yet/)).toBeVisible();

    await user.click(screen.getByRole("button", { name: "Make a plan" }));

    expect(await screen.findByRole("heading", { name: "Frieren" })).toBeVisible();
    expect(screen.getByRole("button", { name: "Make a new plan" })).toBeEnabled();
  });

  it("clears the plan as soon as a new one is asked for, and brings it back if that fails", async () => {
    let fail = () => {};
    const answer = new Promise((resolve) => {
      fail = () => resolve({ status: 409, body: { error: "sync_in_progress" } });
    });
    const { user } = await openMirror({ "POST /api/mirror/plan": () => answer });
    await screen.findByRole("heading", { name: "Frieren" });

    await user.click(screen.getByRole("button", { name: "Make a new plan" }));

    expect(screen.queryByRole("heading", { name: "Frieren" })).not.toBeInTheDocument();
    expect(screen.queryByText(/^Made/)).not.toBeInTheDocument();
    expect(screen.getByText(/Making a plan\./)).toBeVisible();
    fail();

    expect(await screen.findByRole("heading", { name: "Frieren" })).toBeVisible();
  });

  it("replaces the plan with a new one", async () => {
    const { user } = await openMirror({ "POST /api/mirror/plan": agreed });
    await screen.findByRole("heading", { name: "Frieren" });

    await user.click(screen.getByRole("button", { name: "Make a new plan" }));

    expect(await screen.findByText(/Every server is already up to date/)).toBeVisible();
    expect(screen.queryByRole("heading", { name: "Frieren" })).not.toBeInTheDocument();
  });

  it.each([
    ["off", "off", "Mirror needs a server to copy from and a different one to copy to."],
    ["both_ways", "off", "Mirror needs a different server to copy to."],
    ["copy_from", "copy_from", "Mirror needs a different server to copy to."],
    ["copy_to", "off", "Mirror needs a server to copy from."],
    ["copy_to", "copy_to", "Mirror needs a server to copy from."],
  ])("says what is missing when the servers are %s and %s, and keeps showing the last plan", async (first, second, missing) => {
    await openMirror({ "GET /api/media-sources": [listed(plex, first), listed(jellyfin, second)] });

    const reason = await screen.findByText(/^Mirror needs/);
    expect(reason).toHaveTextContent(missing);
    expect(within(reason).getByRole("link", { name: /media sources/i })).toHaveAttribute("href", "/media-sources");
    expect(await screen.findByRole("button", { name: "Make a new plan" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Mirror now" })).toBeDisabled();
    expect(screen.getByRole("heading", { name: "Frieren" })).toBeVisible();
  });

  it.each([
    ["copy_from", "copy_to"],
    ["copy_to", "both_ways"],
    ["both_ways", "copy_from"],
  ])("can start when the servers are %s and %s", async (first, second) => {
    await openMirror({ "GET /api/media-sources": [listed(plex, first), listed(jellyfin, second)] });

    await waitFor(() => expect(screen.getByRole("button", { name: "Mirror now" })).toBeEnabled());
    expect(await screen.findByRole("button", { name: "Make a new plan" })).toBeEnabled();
    expect(screen.queryByText(/^Mirror needs/)).not.toBeInTheDocument();
  });

  it.each([
    ["mirror_all_off", /Mirror is off for every media source/],
    ["mirror_nothing_to_copy_from", /There is no server to copy from/],
    ["mirror_nothing_to_copy_to", /There is no different server to copy to/],
  ])("explains %s from the server", async (error, text) => {
    const { user } = await openMirror({ "POST /api/mirror/plan": { status: 409, body: { error } } });

    await user.click(await screen.findByRole("button", { name: "Make a new plan" }));

    expect(await screen.findByText(text)).toBeVisible();
  });

  it("says when two media sources in Mirror are the same server", async () => {
    await openMirror({ "GET /api/mirror/plan": { ...plan, sameServers: [{ ...plex, id: 3, url: "http://plex.example.com", sameAs: plex }] } });

    expect(await screen.findByText(/^http:\/\/plex\.example\.com is the same server and account as http:\/\/plex\.local:32400/)).toHaveTextContent("count as one");
  });

  it("says why there is no plan when every media source in Mirror is the same server", async () => {
    const { user } = await openMirror({ "GET /api/mirror/plan": noPlan, "POST /api/mirror/plan": { status: 409, body: { error: "mirror_same_server" } } });

    await user.click(await screen.findByRole("button", { name: "Make a plan" }));

    expect(await screen.findByText(/all the same server and account/)).toBeVisible();
  });

  it("names the servers a plan is missing and which need signing in again", async () => {
    const unavailableMediaSources = [
      { ...plex, id: 3, url: "http://attic:32400", needsSignIn: false },
      { ...jellyfin, id: 4, url: "http://cabin:8096", needsSignIn: true },
    ];
    await openMirror({
      "GET /api/media-sources": [listed(plex), listed(jellyfin), listed(unavailableMediaSources[0]), listed(unavailableMediaSources[1], "both_ways", true)],
      "GET /api/mirror/plan": { ...agreed, unavailableMediaSources },
    });

    const expired = await screen.findByText(/sign-in has expired/);
    expect(expired).toHaveTextContent("http://cabin:8096");
    expect(expired).not.toHaveTextContent("http://attic:32400");
    expect(expired.closest("[role]")).toHaveTextContent("Could not read http://attic:32400.");
    expect(screen.getByText(/The servers that could be read are already up to date/)).toBeVisible();
  });

  it("explains when the servers needed could not be read and keeps the last plan", async () => {
    const { user } = await openMirror({
      "POST /api/mirror/plan": { status: 502, body: { error: "too_few_reachable", unavailableMediaSources: [{ ...jellyfin, needsSignIn: false }] } },
    });
    await user.click(await screen.findByRole("button", { name: "Make a new plan" }));

    expect(await screen.findByText(/servers Mirror needs to copy from or to could not be read/)).toBeVisible();
    expect(screen.getByText(/Could not read http:\/\/jellyfin\.local:8096/)).toBeVisible();
    expect(screen.getByRole("heading", { name: "Frieren" })).toBeVisible();
  });

  it("replaces what the last plan warned about with why a new one failed", async () => {
    const { user } = await openMirror({
      "GET /api/mirror/plan": { ...agreed, mediaSourcesWithoutLibraries: [jellyfin] },
      "POST /api/mirror/plan": { status: 502, body: { error: "too_few_reachable", unavailableMediaSources: [{ ...jellyfin, needsSignIn: false }] } },
    });
    expect(await screen.findByText(/No libraries are mirrored on/)).toBeVisible();

    await user.click(screen.getByRole("button", { name: "Make a new plan" }));

    expect(await screen.findByText(/servers Mirror needs to copy from or to could not be read/)).toBeVisible();
    expect(screen.queryByText(/No libraries are mirrored on/)).not.toBeInTheDocument();
    expect(screen.queryByText(/Nothing to mark as played/)).not.toBeInTheDocument();
  });

  const startedAt = new Date().toISOString();

  it("shows a plan already being made when opened, then the plan", async () => {
    let made = false;
    await openMirror({
      "GET /api/mirror/run": () => (made ? null : { kind: "plan", startedAt }),
      "GET /api/mirror/plan": () => (made ? { ...plan, madeAt: new Date(Date.now() + 1000).toISOString() } : noPlan),
    });

    expect(await screen.findByText(/Making a plan/)).toBeVisible();
    expect(screen.getByRole("button", { name: "Make a plan" })).toBeDisabled();
    made = true;

    expect(await screen.findByRole("heading", { name: "Frieren" }, { timeout: 4000 })).toBeVisible();
    expect(screen.queryByText(/Making a plan\./)).not.toBeInTheDocument();
    expect(screen.queryByText(/ended without making a plan/)).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Make a new plan" })).toBeEnabled();
  });

  it("says so when a plan already being made when opened fails", async () => {
    let failed = false;
    await openMirror({ "GET /api/mirror/run": () => (failed ? null : { kind: "plan", startedAt }) });
    expect(await screen.findByText(/Making a plan\./)).toBeVisible();
    failed = true;

    expect(await screen.findByText(/ended without making a plan/, {}, { timeout: 4000 })).toBeVisible();
    expect(screen.getByRole("heading", { name: "Frieren" })).toBeVisible();
  });

  it("shows a run already going when opened, then its result", async () => {
    let ended = false;
    await openMirror({
      "GET /api/mirror/run": () => (ended ? null : { kind: "mirror", startedAt }),
      "GET /api/mirror/last-run": () => (ended ? lastRun : null),
    });

    expect(await screen.findByText(/^Mirroring\./)).toBeVisible();
    expect(screen.getByRole("button", { name: "Mirror now" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Make a new plan" })).toBeDisabled();
    ended = true;

    expect(await screen.findByText(/^Last ran/, {}, { timeout: 4000 })).toHaveTextContent("4 episodes marked as played");
    expect(screen.queryByText(/ended without making a plan/)).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Mirror now" })).toBeEnabled();
  });

  it("explains when a sync is running", async () => {
    const { user } = await openMirror({ "POST /api/mirror/plan": { status: 409, body: { error: "sync_in_progress" } } });
    await user.click(await screen.findByRole("button", { name: "Make a new plan" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("A sync, Mirror, backup or restore is already running");
  });

  it("lists skipped shows with their server and reason", async () => {
    const skipped = [{ title: "Mystery Show", mediaSource: plex, reason: "No TVDB ID found for this show", episodes: [] }];
    const { user } = await openMirror({ "GET /api/mirror/plan": { ...plan, skipped } });

    await user.click(await screen.findByRole("button", { name: /Skipped \(1\)/ }));

    const row = (await screen.findByText("Mystery Show")).closest("li");
    expect(row).toHaveTextContent("http://plex.local:32400");
    expect(row).toHaveTextContent("No TVDB ID found for this show");
  });

  it("lists skipped episodes under their show and counts them apart from skipped shows", async () => {
    const skipped = [
      { title: "Mystery Show", mediaSource: plex, reason: "No TVDB ID found for this show", episodes: [] },
      { title: "Frieren", mediaSource: jellyfin, reason: "The IDs disagree", episodes: [episode(1, 3, "Killing Magic"), episode(0, 1, "Mini Anime")] },
    ];
    const { user } = await openMirror({ "GET /api/mirror/plan": { ...agreed, skipped } });

    expect(await screen.findByText(/^Made/)).toHaveTextContent("0 episodes to mark as played, 1 show and 2 episodes skipped");
    expect(screen.queryByText(/Every server is already up to date/)).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /Skipped/ }));

    const row = (await screen.findByText("The IDs disagree")).closest("li")!;
    expect(row).toHaveTextContent("http://jellyfin.local:8096");
    expect(within(row).getAllByRole("listitem").map((e) => e.textContent)).toEqual(["Season 1, episode 3: Killing Magic", "Special 1: Mini Anime"]);
  });

  it("says when a server in Mirror has no mirrored libraries to compare", async () => {
    await openMirror({ "GET /api/mirror/plan": { ...agreed, mediaSourcesWithoutLibraries: [jellyfin] } });

    expect(await screen.findByText(/No libraries are mirrored on http:\/\/jellyfin\.local:8096/)).toBeVisible();
    await waitFor(() => expect(screen.queryByText(/Every server is already up to date/)).not.toBeInTheDocument());
  });

  const bothOnJellyfin = {
    ...plan,
    shows: [
      { tvdbId: 77, title: "Frieren", mediaSources: [{ ...jellyfin, episodes: [episode(1, 2, "Magic"), episode(2, 1, "Shall We Go")] }] },
      { tvdbId: 78, title: "Bleach", mediaSources: [{ ...jellyfin, episodes: [episode(1, 5, "Enemy")] }] },
    ],
  };

  it("limits what is listed to shows matching the search", async () => {
    const { user } = await openMirror({ "GET /api/mirror/plan": bothOnJellyfin });

    await user.type(await screen.findByRole("searchbox", { name: "Search shows" }), "blea");

    expect(screen.queryByRole("heading", { name: "Frieren" })).not.toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Bleach" })).toBeVisible();
  });

  it("opens the skipped episodes a search finds", async () => {
    const skipped = [
      { title: "86 EIGHTY-SIX", mediaSource: jellyfin, reason: "The IMDB IDs disagree", episodes: [episode(1, 12, "Welcome")] },
      { title: "Baki", mediaSource: jellyfin, reason: "Another reason", episodes: [episode(1, 1, "Synchronicity")] },
    ];
    const { user } = await openMirror({ "GET /api/mirror/plan": { ...bothOnJellyfin, skipped } });

    await user.type(await screen.findByRole("searchbox", { name: "Search shows" }), "eighty");

    expect(await screen.findByText("The IMDB IDs disagree")).toBeVisible();
    expect(screen.getByText("No shows to change match your search or filter.")).toBeVisible();
    expect(screen.queryByText("Baki")).not.toBeInTheDocument();
  });

  it("limits what is listed to the chosen server, until all are chosen again", async () => {
    const skipped = [
      { title: "Baki", mediaSource: plex, reason: "On Plex", episodes: [episode(1, 1, "Synchronicity")] },
      { title: "Berserk", mediaSource: jellyfin, reason: "On Jellyfin", episodes: [episode(1, 1, "The Black Swordsman")] },
    ];
    const { user } = await openMirror({ "GET /api/mirror/plan": { ...plan, skipped } });

    await user.click(await screen.findByRole("button", { name: "Jellyfin" }));

    expect(screen.queryByRole("heading", { name: "Bleach" })).not.toBeInTheDocument();
    expect((await serversOf("Frieren")).getAllByRole("button", { name: /http/ })).toHaveLength(1);
    expect(screen.queryByText(/Plex will show these episodes/)).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Skipped (1)" }));
    expect(await screen.findByText("Berserk")).toBeVisible();

    await user.click(screen.getByRole("button", { name: "All" }));
    expect(screen.getByRole("heading", { name: "Bleach" })).toBeVisible();
  });

  it("tells servers of the same kind apart by address", async () => {
    const second = { ...jellyfin, id: 3, url: "http://other.local:8096" };
    const shows = [{ tvdbId: 77, title: "Frieren", mediaSources: [jellyfin, second].map((s) => ({ ...s, episodes: [episode(1, 2, "Magic")] })) }];
    await openMirror({ "GET /api/mirror/plan": { ...plan, shows } });

    const filter = within(await screen.findByRole("group", { name: "Server to change" }));
    expect(filter.getByRole("button", { name: "Jellyfin (http://other.local:8096)" })).toBeVisible();
  });

  it("has no server filter when only one server would change", async () => {
    await openMirror({ "GET /api/mirror/plan": bothOnJellyfin });
    await screen.findByRole("heading", { name: "Frieren" });

    expect(screen.queryByRole("group", { name: "Server to change" })).not.toBeInTheDocument();
  });

  it("stays on the chosen server once a new plan changes nothing there", async () => {
    const onlyPlexLeft = { ...plan, madeAt: new Date().toISOString(), shows: [plan.shows[1]] };
    const { user } = await openMirror({ "POST /api/mirror/plan": onlyPlexLeft });
    await user.click(await screen.findByRole("button", { name: "Jellyfin" }));

    await user.click(screen.getByRole("button", { name: "Make a new plan" }));

    expect(await screen.findByText("No shows to change match your search or filter.")).toBeVisible();
    expect(screen.getByRole("button", { name: "Jellyfin" })).toBeVisible();
  });

  it("says which date Plex will show", async () => {
    await openMirror();

    expect(await screen.findByText(/Plex will show these episodes as watched on the day they are mirrored/)).toBeVisible();
  });

  it("says which episodes share a file", async () => {
    const episodes = [{ ...episode(1, 1, "One"), sharedFile: 1 }, { ...episode(1, 2, "Two"), sharedFile: 1 }, episode(1, 3, "Three")];
    const { user } = await openMirror({ "GET /api/mirror/plan": { ...plan, shows: [{ tvdbId: 77, title: "Frieren", mediaSources: [{ ...plex, episodes }] }] } });

    await user.click((await serversOf("Frieren")).getByRole("button", { name: /Plex/ }));

    expect(await screen.findAllByText("In one file with 1 other episode, so they are marked together")).toHaveLength(2);
  });

  describe("Mirror now", () => {
    const mirrorNow = async (user: Awaited<ReturnType<typeof openMirror>>["user"]) => user.click(await screen.findByRole("button", { name: "Mirror now" }));

    it("says it marks everything without asking, and suggests a plan first", async () => {
      await openMirror({ "GET /api/mirror/plan": noPlan });

      expect(await screen.findByText(/marks everything it finds as played or unwatched, without asking\. It backs up a server before .* Make a plan first/)).toBeVisible();
      expect(await screen.findByText("Mirror hasn't run yet.")).toBeVisible();
    });

    it("mirrors without a plan and shows the result apart from the plan", async () => {
      let ran = false;
      const { user, api } = await openMirror({
        "GET /api/mirror/last-run": () => (ran ? { ...lastRun, ranAt: new Date().toISOString(), marked: 3, notNeeded: 1 } : null),
        "POST /api/mirror/run": () => {
          ran = true;
          return lastRun;
        },
      });

      await mirrorNow(user);

      const section = within(await screen.findByRole("region", { name: "Last run" }));
      expect(await section.findByText(/^Last ran/)).toHaveTextContent("3 episodes marked as played, 0 failed, 1 played in the meantime, 0 shows skipped");
      expect(screen.getByText(/^Made/)).toHaveTextContent("Made 2 hours ago");
      expect(screen.getByRole("heading", { name: "Frieren" })).toBeVisible();
      expect(api.requestsTo("POST", "/api/mirror/run")).toHaveLength(1);
      expect(api.requestsTo("POST", "/api/mirror/plan")).toHaveLength(0);
    });

    it("shows what the last run left and why", async () => {
      const failed = [{ title: "Naruto", mediaSource: jellyfin, reason: "The server refused to mark it", episodes: [episode(1, 2, "Konohamaru")] }];
      const skipped = [{ title: "Baki", mediaSource: plex, reason: "The IDs disagree", episodes: [episode(1, 1, "Synchronicity")] }];
      const { user } = await openMirror({
        "GET /api/mirror/last-run": { ...lastRun, failed, skipped, unavailableMediaSources: [{ ...plex, id: 3, url: "http://attic:32400", needsSignIn: false }] },
      });

      const section = within(await screen.findByRole("region", { name: "Last run" }));
      expect(await section.findByText(/^Last ran/)).toHaveTextContent("Last ran 3 hours ago · Manual · 4 episodes marked as played, 1 failed, 0 shows and 1 episode skipped");
      const row = section.getByText("Naruto").closest("li");
      expect(row).toHaveTextContent("http://jellyfin.local:8096");
      expect(row).toHaveTextContent("The server refused to mark it");
      expect(row).toHaveTextContent("Season 1, episode 2: Konohamaru");
      expect(section.getByText(/Could not read http:\/\/attic:32400/)).toBeVisible();
      await user.click(section.getByRole("button", { name: "Skipped (1)" }));
      expect(await section.findByText("The IDs disagree")).toBeVisible();
    });

    it("says once why it couldn't happen, and keeps the plan", async () => {
      let ran = false;
      const unavailableMediaSources = [{ ...jellyfin, needsSignIn: false }];
      const { user } = await openMirror({
        "GET /api/mirror/last-run": () => (ran ? { ...lastRun, failure: "too_few_reachable", marked: 0, unavailableMediaSources } : lastRun),
        "POST /api/mirror/run": () => {
          ran = true;
          return { status: 502, body: { error: "too_few_reachable", unavailableMediaSources } };
        },
      });

      await mirrorNow(user);

      expect(await screen.findByText(/^Tried/)).toHaveTextContent("nothing was marked");
      expect(screen.getAllByText(/servers Mirror needs to copy from or to could not be read/)).toHaveLength(1);
      expect(screen.getAllByText(/Could not read http:\/\/jellyfin\.local:8096/)).toHaveLength(1);
      expect(screen.getByRole("heading", { name: "Frieren" })).toBeVisible();
    });

    it("says when something else is running, and keeps the last run", async () => {
      const { user } = await openMirror({
        "GET /api/mirror/last-run": lastRun,
        "POST /api/mirror/run": { status: 409, body: { error: "sync_in_progress" } },
      });

      await mirrorNow(user);

      expect(await screen.findByRole("alert")).toHaveTextContent("A sync, Mirror, backup or restore is already running");
      expect(screen.getByText(/^Last ran/)).toHaveTextContent("4 episodes marked as played");
    });

    it("says what was marked before the app stopped", async () => {
      await openMirror({ "GET /api/mirror/last-run": { ...lastRun, failure: "interrupted", marked: 1 } });

      expect(await screen.findByText(/cut short because the app was stopping/)).toBeVisible();
      expect(screen.getByText(/^Last ran/)).toHaveTextContent("1 episode marked as played");
    });
  });

  describe("last run", () => {
    const scheduledRun = { ...lastRun, trigger: "scheduled" };
    const cannotHappen = { ...scheduledRun, marked: 0, failure: "too_few_reachable", unavailableMediaSources: [{ ...jellyfin, needsSignIn: false }] };
    const schedule = (willRetry: boolean, enabled = true) => ({ enabled, timezone: "UTC", willRetry });

    it("says when a scheduled one was made and what it did", async () => {
      await openMirror({ "GET /api/mirror/last-run": { ...scheduledRun, unwatched: 2 } });

      expect(await screen.findByText(/^Last ran/)).toHaveTextContent("Last ran 3 hours ago · Scheduled · 4 episodes marked as played, 2 marked unwatched");
    });

    it("says when there was nothing to change", async () => {
      await openMirror({ "GET /api/mirror/last-run": { ...scheduledRun, marked: 0 } });

      expect(await screen.findByText(/^Last ran/)).toHaveTextContent(/Scheduled · nothing to change$/);
    });

    it("still says what was skipped when there was nothing to change", async () => {
      const skipped = [{ title: "Baki", mediaSource: plex, reason: "The IDs disagree", episodes: [episode(1, 1, "Synchronicity")] }];
      await openMirror({ "GET /api/mirror/last-run": { ...scheduledRun, marked: 0, skipped } });

      expect(await screen.findByText(/^Last ran/)).toHaveTextContent(/nothing to change, 0 shows and 1 episode skipped$/);
    });

    it("says why a scheduled one couldn't happen and that it will be tried again", async () => {
      await openMirror({ "GET /api/mirror/last-run": cannotHappen, "GET /api/mirror/schedule": schedule(true) });

      expect(await screen.findByText(/^Tried/)).toHaveTextContent("Tried 3 hours ago · Scheduled · nothing was marked");
      expect(await screen.findByText(/It will be tried again within the hour/)).toHaveTextContent("The servers Mirror needs to copy from or to could not be read");
      expect(screen.getByText(/Could not read http:\/\/jellyfin\.local:8096/)).toBeVisible();
    });

    it.each([
      ["a manual one", { ...cannotHappen, trigger: "manual" }, schedule(true)],
      ["one from before the scheduled mirror was turned off", cannotHappen, schedule(false, false)],
    ])("doesn't say %s will be tried again", async (_, run, setting) => {
      await openMirror({ "GET /api/mirror/last-run": run, "GET /api/mirror/schedule": setting });
      await screen.findByRole("switch", { name: "Enable scheduled mirror" });

      expect(await screen.findByText(/servers Mirror needs to copy from or to could not be read/)).toBeVisible();
      expect(screen.queryByText(/tried again/)).not.toBeInTheDocument();
    });
  });

  describe("webhook mirror", () => {
    const waiting = /Missed messages, failed changes and episodes marked by hand on Plex wait until you use Mirror now/;

    it("is off at first and says every change is applied without asking", async () => {
      await openMirror();

      expect(await screen.findByRole("switch", { name: "Enable webhook mirror" })).not.toBeChecked();
      expect(within(screen.getByRole("region", { name: "Webhook mirror" })).getByText(/Every change is applied without asking/)).toBeVisible();
      expect(screen.queryByText(waiting)).not.toBeInTheDocument();
    });

    it("can be turned on alone, and then says what waits and suggests the scheduled mirror too", async () => {
      let enabled = false;
      const { user, api } = await openMirror({
        "GET /api/mirror/webhooks": () => ({ enabled }),
        "PUT /api/mirror/webhooks": () => {
          enabled = true;
          return { status: 200 };
        },
      });

      await user.click(await screen.findByRole("switch", { name: "Enable webhook mirror" }));

      expect(await screen.findByText(waiting)).toHaveTextContent("Turn on the scheduled mirror too");
      expect(screen.getByRole("switch", { name: "Enable webhook mirror" })).toBeChecked();
      expect(screen.getByRole("switch", { name: "Enable scheduled mirror" })).not.toBeChecked();
      expect(await api.requestsTo("PUT", "/api/mirror/webhooks")[0].json()).toEqual({ enabled: true });
      expect(api.requestsTo("PUT", "/api/mirror/schedule")).toHaveLength(0);
    });

    it("says nothing waits for Mirror now when both are on", async () => {
      await openMirror({
        "GET /api/mirror/webhooks": { enabled: true },
        "GET /api/mirror/schedule": { enabled: true, timezone: "UTC", willRetry: false },
      });

      await waitFor(() => expect(screen.getByRole("switch", { name: "Enable webhook mirror" })).toBeChecked());
      await waitFor(() => expect(screen.getByRole("switch", { name: "Enable scheduled mirror" })).toBeChecked());
      expect(screen.queryByText(waiting)).not.toBeInTheDocument();
    });

    it("says so when it can't be saved, and stays off", async () => {
      const { user } = await openMirror({ "PUT /api/mirror/webhooks": { status: 500 } });

      await user.click(await screen.findByRole("switch", { name: "Enable webhook mirror" }));

      expect(await screen.findByText(/^Saving failed/)).toBeVisible();
      expect(screen.getByRole("switch", { name: "Enable webhook mirror" })).not.toBeChecked();
    });
  });

  describe("last webhook change that failed", () => {
    const failure = {
      showTitle: "Frieren",
      episode: episode(1, 2, "It Didn't Have to Be Magic"),
      markAs: "unwatched",
      mediaSource: jellyfin,
      reason: "Not tried, because the server could not be backed up first",
      failedAt: new Date(Date.now() - 2 * 60 * 60 * 1000).toISOString(),
    };
    const shown = async () => within((await screen.findByRole("heading", { name: "Last change that failed" })).closest("section")!);

    it("shows the show, episode, server, reason and time, even when the webhook mirror is off", async () => {
      await openMirror({ "GET /api/mirror/webhooks/last-failure": failure });

      const section = await shown();
      expect(section.getByText(/^Frieren/)).toHaveTextContent("Frieren · Season 1, episode 2: It Didn't Have to Be Magic Mark unwatched");
      expect(section.getByText(failure.reason)).toBeVisible();
      expect(section.getByText(/jellyfin\.local/)).toHaveTextContent("http://jellyfin.local:8096 · 2 hours ago");
      expect(screen.getByRole("switch", { name: "Enable webhook mirror" })).not.toBeChecked();
    });

    it("says so when the show isn't known", async () => {
      await openMirror({ "GET /api/mirror/webhooks/last-failure": { ...failure, showTitle: "", episode: null, markAs: undefined } });

      expect((await shown()).getByText("A show")).toBeVisible();
    });

    it("shows nothing when there has been none", async () => {
      await openMirror();
      await screen.findByRole("switch", { name: "Enable webhook mirror" });

      expect(screen.queryByText("Last change that failed")).not.toBeInTheDocument();
    });

    it("goes once Mirror now succeeds", async () => {
      let isFixed = false;
      const { user } = await openMirror({
        "GET /api/mirror/webhooks/last-failure": () => (isFixed ? null : failure),
        "POST /api/mirror/run": () => {
          isFixed = true;
          return lastRun;
        },
      });
      await shown();

      await user.click(screen.getByRole("button", { name: "Mirror now" }));

      await waitFor(() => expect(screen.queryByText("Last change that failed")).not.toBeInTheDocument());
    });
  });

  describe("scheduled mirror", () => {
    const midnight = new Date(Date.now() + 5 * 60 * 60 * 1000).toISOString();

    it("is off at first, says every change is applied without asking and suggests a plan", async () => {
      await openMirror();

      expect(await screen.findByRole("switch", { name: "Enable scheduled mirror" })).not.toBeChecked();
      const section = within(screen.getByRole("region", { name: "Scheduled mirror" }));
      expect(section.getByText(/every day at midnight \(UTC\).*Every change is applied without asking\. Make a plan first/)).toBeVisible();
      expect(section.queryByText(/Next run/)).not.toBeInTheDocument();
    });

    it("can be turned on, and then says when it runs next", async () => {
      let enabled = false;
      const { user, api } = await openMirror({
        "GET /api/mirror/schedule": () => (enabled ? { enabled, timezone: "UTC", nextRunAt: midnight } : { enabled, timezone: "UTC" }),
        "PUT /api/mirror/schedule": () => {
          enabled = true;
          return { status: 200 };
        },
      });

      await user.click(await screen.findByRole("switch", { name: "Enable scheduled mirror" }));

      expect(await screen.findByText(/^Next run/)).toHaveTextContent("Next run in 5 hours");
      expect(screen.getByRole("switch", { name: "Enable scheduled mirror" })).toBeChecked();
      expect(await api.requestsTo("PUT", "/api/mirror/schedule")[0].json()).toEqual({ enabled: true });
    });

    it("says so when it can't be saved, and stays off", async () => {
      const { user } = await openMirror({ "PUT /api/mirror/schedule": { status: 500 } });

      await user.click(await screen.findByRole("switch", { name: "Enable scheduled mirror" }));

      expect(await screen.findByText(/^Saving failed/)).toBeVisible();
      expect(screen.getByRole("switch", { name: "Enable scheduled mirror" })).not.toBeChecked();
    });

    it("says when it is reading the servers, and nothing else can start meanwhile", async () => {
      await openMirror({ "GET /api/mirror/run": { kind: "starting_point", startedAt: new Date().toISOString() } });

      expect(await screen.findByText(/Reading your servers.*Nothing is changed/)).toBeVisible();
      expect(screen.getByRole("button", { name: "Mirror now" })).toBeDisabled();
      expect(screen.getByRole("button", { name: "Make a new plan" })).toBeDisabled();
      expect(screen.getByRole("switch", { name: "Enable scheduled mirror" })).toBeEnabled();
    });
  });
});
