import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { FakeApi, FakeRoutes } from "@/test/fakeApi";
import { renderApp } from "@/test/renderApp";

const plex = { id: 1, url: "http://plex.local:32400", kind: "plex" };
const jellyfin = { id: 2, url: "http://jellyfin.local:8096", kind: "jellyfin" };
const listed = (source: object, includedInMirror = true, needsSignIn = false) => ({ ...source, includedInMirror, needsSignIn });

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

  it("says when two included media sources are the same server", async () => {
    await openMirror({ "GET /api/mirror/plan": { ...plan, sameServers: [{ ...plex, id: 3, url: "http://plex.example.com", sameAs: plex }] } });

    expect(await screen.findByText(/^http:\/\/plex\.example\.com is the same server and account as http:\/\/plex\.local:32400/)).toHaveTextContent("count as one");
  });

  it("says why there is no plan when every included media source is the same server", async () => {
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

  it("replaces what the last plan warned about with why a new one failed", async () => {
    const { user } = await openMirror({
      "GET /api/mirror/plan": { ...agreed, mediaSourcesWithoutLibraries: [jellyfin] },
      "POST /api/mirror/plan": { status: 502, body: { error: "too_few_reachable", unavailableMediaSources: [{ ...jellyfin, needsSignIn: false }] } },
    });
    expect(await screen.findByText(/No libraries are mirrored on/)).toBeVisible();

    await user.click(screen.getByRole("button", { name: "Make a new plan" }));

    expect(await screen.findByText(/Fewer than two included servers could be read/)).toBeVisible();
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

  it("shows episodes already being marked when opened, and lets nothing else start", async () => {
    await openMirror({ "GET /api/mirror/run": { kind: "apply", startedAt } });

    expect(await screen.findByText(/Marking episodes as played/)).toBeVisible();
    expect(screen.getByRole("button", { name: "Make a new plan" })).toBeDisabled();
    expect(screen.getByRole("button", { name: /^Mark 4 episodes/ })).toBeDisabled();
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
    expect(screen.queryByText(/Every included server already agrees/)).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /Skipped/ }));

    const row = (await screen.findByText("The IDs disagree")).closest("li")!;
    expect(row).toHaveTextContent("http://jellyfin.local:8096");
    expect(within(row).getAllByRole("listitem").map((e) => e.textContent)).toEqual(["Season 1, episode 3: Killing Magic", "Special 1: Mini Anime"]);
  });

  it("says when an included server has no mirrored libraries to compare", async () => {
    await openMirror({ "GET /api/mirror/plan": { ...agreed, mediaSourcesWithoutLibraries: [jellyfin] } });

    expect(await screen.findByText(/No libraries are mirrored on http:\/\/jellyfin\.local:8096/)).toBeVisible();
    await waitFor(() => expect(screen.queryByText(/Every included server already agrees/)).not.toBeInTheDocument());
  });

  const applied = { plan: agreed, written: 0, notNeeded: 0, failed: 0, unavailableMediaSources: [] };
  const bothOnJellyfin = {
    ...plan,
    shows: [
      { tvdbId: 77, title: "Frieren", mediaSources: [{ ...jellyfin, episodes: [episode(1, 2, "Magic"), episode(2, 1, "Shall We Go")] }] },
      { tvdbId: 78, title: "Bleach", mediaSources: [{ ...jellyfin, episodes: [episode(1, 5, "Enemy")] }] },
    ],
  };
  const sentTo = async (api: FakeApi) => (await api.requestsTo("POST", "/api/mirror/plan/apply")[0].json()).changes;

  it("starts with everything ticked and marks it once approved", async () => {
    const { user, api } = await openMirror({ "GET /api/mirror/plan": bothOnJellyfin, "POST /api/mirror/plan/apply": { ...applied, written: 3 } });
    const frieren = await serversOf("Frieren");
    await user.click(frieren.getByRole("button", { name: /Jellyfin/ }));
    for (const box of screen.getAllByRole("checkbox")) expect(box).toBeChecked();

    await user.click(screen.getByRole("button", { name: "Mark 3 episodes as played" }));

    expect(await screen.findByText("Marked 3 episodes as played")).toBeVisible();
    expect(await screen.findByText(/Every included server already agrees/)).toBeVisible();
    expect(await sentTo(api)).toEqual([
      { mediaSourceId: 2, itemIds: ["1-2-Magic"] },
      { mediaSourceId: 2, itemIds: ["2-1-Shall We Go"] },
      { mediaSourceId: 2, itemIds: ["1-5-Enemy"] },
    ]);
  });

  it("leaves out an unticked episode, server or show", async () => {
    const { user, api } = await openMirror({ "GET /api/mirror/plan": bothOnJellyfin, "POST /api/mirror/plan/apply": applied });
    const frieren = await serversOf("Frieren");
    const show = frieren.getByRole("checkbox", { name: "Frieren" });
    const server = frieren.getByRole("checkbox", { name: "Frieren on http://jellyfin.local:8096" });
    await user.click(frieren.getByRole("button", { name: /Jellyfin/ }));

    await user.click(frieren.getByRole("checkbox", { name: /Magic/ }));
    expect(show).toBePartiallyChecked();
    expect(server).toBePartiallyChecked();
    await user.click(screen.getByRole("checkbox", { name: "Bleach" }));
    await user.click(screen.getByRole("button", { name: "Mark 1 episode as played" }));
    await waitFor(() => expect(api.requestsTo("POST", "/api/mirror/plan/apply")).toHaveLength(1));
    expect(await sentTo(api)).toEqual([{ mediaSourceId: 2, itemIds: ["2-1-Shall We Go"] }]);
  });

  it("ticks a whole server again, and has nothing to approve once all is unticked", async () => {
    const { user } = await openMirror({ "GET /api/mirror/plan": bothOnJellyfin });
    const frieren = await serversOf("Frieren");
    const server = frieren.getByRole("checkbox", { name: "Frieren on http://jellyfin.local:8096" });
    await user.click(server);
    expect(frieren.getByRole("checkbox", { name: "Frieren" })).not.toBeChecked();
    expect(screen.getByRole("button", { name: "Mark 1 episode as played" })).toBeEnabled();

    await user.click(screen.getByRole("checkbox", { name: "Bleach" }));
    expect(screen.getByRole("button", { name: "Mark 0 episodes as played" })).toBeDisabled();

    await user.click(server);
    expect(screen.getByRole("button", { name: "Mark 2 episodes as played" })).toBeEnabled();
  });

  it("ticks and unticks every show at once", async () => {
    const { api, user } = await openMirror({ "GET /api/mirror/plan": bothOnJellyfin, "POST /api/mirror/plan/apply": applied });
    const all = await screen.findByRole("checkbox", { name: "Select all" });
    expect(all).toBeChecked();

    await user.click(all);

    expect(screen.getByRole("checkbox", { name: "Frieren" })).not.toBeChecked();
    expect(screen.getByRole("button", { name: /^Mark 0 episodes/ })).toBeDisabled();

    await user.click(screen.getByRole("checkbox", { name: "Bleach" }));
    expect(all).toBePartiallyChecked();
    await user.click(all);

    expect(all).toBeChecked();
    await user.click(screen.getByRole("button", { name: /^Mark 3 episodes/ }));
    await waitFor(async () => expect(await sentTo(api)).toHaveLength(3));
  });

  it("limits what is listed, selected and marked to shows matching the search", async () => {
    const { api, user } = await openMirror({ "GET /api/mirror/plan": bothOnJellyfin, "POST /api/mirror/plan/apply": applied });

    await user.type(await screen.findByRole("searchbox", { name: "Search shows" }), "blea");

    expect(screen.queryByRole("heading", { name: "Frieren" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("checkbox", { name: "Select all" }));
    expect(screen.getByRole("button", { name: /^Mark 0 episodes/ })).toBeDisabled();
    await user.click(screen.getByRole("checkbox", { name: "Select all" }));
    await user.click(screen.getByRole("button", { name: /^Mark 1 episode / }));

    await waitFor(async () => expect(await sentTo(api)).toEqual([{ mediaSourceId: 2, itemIds: ["1-5-Enemy"] }]));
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

  it("limits what is listed, selected and marked to the chosen server", async () => {
    const skipped = [
      { title: "Baki", mediaSource: plex, reason: "On Plex", episodes: [episode(1, 1, "Synchronicity")] },
      { title: "Berserk", mediaSource: jellyfin, reason: "On Jellyfin", episodes: [episode(1, 1, "The Black Swordsman")] },
    ];
    const { api, user } = await openMirror({ "GET /api/mirror/plan": { ...plan, skipped }, "POST /api/mirror/plan/apply": applied });

    await user.click(await screen.findByRole("button", { name: "Jellyfin" }));

    expect(screen.queryByRole("heading", { name: "Bleach" })).not.toBeInTheDocument();
    expect((await serversOf("Frieren")).getAllByRole("button", { name: /http/ })).toHaveLength(1);
    expect(screen.queryByText(/Plex will show these episodes/)).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Skipped (1)" }));
    expect(await screen.findByText("Berserk")).toBeVisible();
    await user.click(screen.getByRole("button", { name: "Mark 2 episodes as played" }));

    await waitFor(async () => expect((await sentTo(api)).map((c: { mediaSourceId: number }) => c.mediaSourceId)).toEqual([2, 2]));
  });

  it("shows every server again, with what was unticked still unticked", async () => {
    const { user } = await openMirror();
    await user.click(await screen.findByRole("button", { name: "Jellyfin" }));
    await user.click(screen.getByRole("checkbox", { name: "Select all" }));

    await user.click(screen.getByRole("button", { name: "All" }));

    expect(screen.getByRole("heading", { name: "Bleach" })).toBeVisible();
    expect(screen.getByRole("button", { name: "Mark 2 episodes as played" })).toBeEnabled();
  });

  it("stays on the chosen server once nothing is left to change there", async () => {
    const onlyPlexLeft = { ...plan, shows: plan.shows.map((show) => ({ ...show, mediaSources: show.mediaSources.filter((s) => s.id === plex.id) })) };
    const { user } = await openMirror({ "POST /api/mirror/plan/apply": { ...applied, plan: onlyPlexLeft, written: 2 } });
    await user.click(await screen.findByRole("button", { name: "Jellyfin" }));

    await user.click(screen.getByRole("button", { name: "Mark 2 episodes as played" }));

    expect(await screen.findByText("No shows to change match your search or filter.")).toBeVisible();
    expect(screen.getByRole("button", { name: "Jellyfin" })).toBeVisible();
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

  it("marks a single show from its own button", async () => {
    const { api, user } = await openMirror({ "GET /api/mirror/plan": bothOnJellyfin, "POST /api/mirror/plan/apply": applied });

    await user.click(await screen.findByRole("button", { name: "Mark Bleach as played" }));

    await waitFor(async () => expect(await sentTo(api)).toEqual([{ mediaSourceId: 2, itemIds: ["1-5-Enemy"] }]));
  });

  it("marks episodes on Plex too, and says which date Plex will show", async () => {
    const { user, api } = await openMirror({ "POST /api/mirror/plan/apply": applied });
    expect(await screen.findByText(/Plex will show these episodes as watched today/)).toBeVisible();

    await user.click(screen.getByRole("button", { name: "Mark 4 episodes as played" }));

    await waitFor(() => expect(api.requestsTo("POST", "/api/mirror/plan/apply")).toHaveLength(1));
    expect((await sentTo(api)).map((c: { mediaSourceId: number }) => c.mediaSourceId)).toEqual([1, 2, 2, 1]);
  });

  it("ticks and unticks episodes sharing a file together", async () => {
    const inFile = (sharedFile: number, number: number, title: string) => ({ ...episode(1, number, title), sharedFile });
    const episodes = [inFile(1, 1, "One"), inFile(1, 2, "Two"), inFile(2, 3, "Three"), inFile(2, 4, "Four"), episode(1, 5, "Five")];
    const { user } = await openMirror({ "GET /api/mirror/plan": { ...plan, shows: [{ tvdbId: 77, title: "Frieren", mediaSources: [{ ...plex, episodes }] }] } });
    const frieren = await serversOf("Frieren");
    await user.click(frieren.getByRole("button", { name: /Plex/ }));
    const box = (name: RegExp) => frieren.getByRole("checkbox", { name });
    expect(frieren.getAllByText("In one file with 1 other episode, so they are ticked together")).toHaveLength(4);

    await user.click(box(/Two/));
    expect(box(/One/)).not.toBeChecked();
    expect(box(/Three/)).toBeChecked();
    expect(screen.getByRole("button", { name: "Mark 3 episodes as played" })).toBeEnabled();

    await user.click(box(/One/));
    expect(box(/Two/)).toBeChecked();
    await user.click(box(/Five/));
    expect(box(/Four/)).toBeChecked();
  });

  it("keeps failures in the plan with their reason, and unticked changes unticked", async () => {
    const failed = { ...episode(2, 1, "Shall We Go"), failure: "The server answered with an error" };
    const left = { ...bothOnJellyfin, shows: [{ ...bothOnJellyfin.shows[0], mediaSources: [{ ...jellyfin, episodes: [failed] }] }, bothOnJellyfin.shows[1]] };
    const { user } = await openMirror({
      "GET /api/mirror/plan": bothOnJellyfin,
      "POST /api/mirror/plan/apply": { ...applied, plan: left, notNeeded: 1, failed: 1, unavailableMediaSources: [{ ...plex, needsSignIn: false }] },
    });
    await user.click(await screen.findByRole("checkbox", { name: "Bleach" }));

    await user.click(screen.getByRole("button", { name: "Mark 2 episodes as played" }));

    expect(await (await serversOf("Frieren")).findByText("1 episode not marked: The server answered with an error")).toBeVisible();
    expect(screen.getByText("1 episode no longer needed marking")).toBeVisible();
    expect(screen.getByText("1 episode could not be marked")).toBeVisible();
    expect(screen.getByText(/Could not read http:\/\/plex\.local:32400/)).toBeVisible();
    expect(screen.getByRole("checkbox", { name: "Bleach" })).not.toBeChecked();
    expect(screen.getByRole("button", { name: "Mark 1 episode as played" })).toBeEnabled();
  });

  it("explains a plan replaced elsewhere and shows the new one", async () => {
    let current: object = bothOnJellyfin;
    const { user } = await openMirror({
      "GET /api/mirror/plan": () => current,
      "POST /api/mirror/plan/apply": () => {
        current = { ...agreed, madeAt: new Date().toISOString() };
        return { status: 409, body: { error: "changes_not_in_plan" } };
      },
    });

    await user.click(await screen.findByRole("button", { name: "Mark 3 episodes as played" }));

    expect(await screen.findByText(/The plan has changed since you opened it, so nothing was marked/)).toBeVisible();
    expect(await screen.findByText(/Every included server already agrees/)).toBeVisible();
  });
});
