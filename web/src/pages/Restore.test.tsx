import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { FakeRoutes } from "@/test/fakeApi";
import { renderApp } from "@/test/renderApp";

const plex = { id: 1, url: "http://plex.local:32400", kind: "plex" };
const jellyfin = { id: 2, url: "http://jellyfin.local:8096", kind: "jellyfin" };
const hoursAgo = (n: number) => new Date(Date.now() - n * 3_600_000).toISOString();
const origin = { kind: "plex", address: "http://old.local:32400" };
const backup = { id: 7, madeAt: hoursAgo(48), trigger: "manual", origin, items: 1204 };

const episode = (itemId: string, season: number, number: number | null, title: string, lastNumber: number | null = null) => ({ itemId, season, number, lastNumber, title });

const changes = {
  additions: [
    { title: "Bleach", library: "Anime", episodes: [episode("b5", 1, 5, "Beat the Invisible Enemy!")] },
    { title: "Frieren", library: "Anime", episodes: [episode("f1", 1, 1, "The Journey's End"), episode("f2", 1, 2, "Magic", 3)] },
  ],
  removals: [{ title: "Frieren", library: "Anime", episodes: [{ ...episode("f9", 1, 9, "Aura"), lastPlayedAt: "2026-01-02T12:00:00Z" }] }],
  skipped: [{ title: "Lost", library: "Drama", reason: "The server no longer has it", episodes: [{ ...episode("l1", 1, 1, "Pilot"), watched: true }, { ...episode("l2", 1, 2, "Tabula Rasa"), watched: false }] }],
};

const planOf = (mediaSource: object = {}) => ({ madeAt: hoursAgo(2), backup, mediaSource: { target: plex, sameServer: true, account: "same", ...changes, ...mediaSource } });
const nothing = { additions: [], removals: [], skipped: [] };

const openRestore = (routes: FakeRoutes = {}, path = "/backups/restore") => renderApp({ "GET /api/backups": [backup], "GET /api/restore/plan": planOf(), ...routes }, path);

const adding = async () => within(await screen.findByRole("region", { name: /Mark as watched/ }));
const removing = async () => within(await screen.findByRole("region", { name: /Mark as unwatched/ }));

describe("Restore page", () => {
  it("is reached from a backup, and makes a plan from it only once asked", async () => {
    let made = false;
    const { api, user } = await openRestore(
      {
        "GET /api/restore/plan": () => (made ? planOf() : { status: 404, body: { error: "no_plan" } }),
        "POST /api/restore/plan": () => {
          made = true;
          return planOf();
        },
      },
      "/backups",
    );

    await user.click(await screen.findByRole("link", { name: "Restore" }));
    expect(await screen.findByText("http://old.local:32400")).toBeVisible();
    expect(screen.getByText(/No plan yet/)).toBeVisible();
    expect(api.requestsTo("POST", "/api/restore/plan")).toHaveLength(0);
    await user.click(await screen.findByRole("button", { name: "Make a plan" }));

    expect((await adding()).getByRole("button", { name: /Bleach/ })).toBeVisible();
    expect(await api.requestsTo("POST", "/api/restore/plan")[0].json()).toEqual({ backupId: 7 });
  });

  it("asks for a backup when none was chosen", async () => {
    await openRestore({ "GET /api/restore/plan": { status: 404, body: { error: "no_plan" } } });

    expect(await screen.findByRole("link", { name: "Choose a backup" })).toHaveAttribute("href", "/backups");
    expect(screen.getByRole("button", { name: "Make a plan" })).toBeDisabled();
  });

  it("shows the kept plan, reached from the backups page", async () => {
    const { user } = await openRestore({}, "/backups");

    await user.click(await screen.findByRole("link", { name: "View the restore plan" }));

    expect(await screen.findByText(/^Made/)).toHaveTextContent("Made 2 hours ago · 4 episodes to mark as watched, 1 episode to mark as unwatched, 2 episodes skipped");
    expect(screen.getByText("http://plex.local:32400")).toBeVisible();
  });

  it("ticks what adds history and not what removes it, and shows them separately", async () => {
    const { user } = await openRestore();

    const additions = await adding();
    const removals = await removing();
    expect(additions.getByRole("checkbox", { name: "Select all" })).toBeChecked();
    expect(additions.getByRole("checkbox", { name: "Frieren" })).toBeChecked();
    expect(removals.getByRole("checkbox", { name: "Select all" })).not.toBeChecked();
    expect(removals.getByRole("checkbox", { name: "Frieren" })).not.toBeChecked();
    expect(additions.getByText("4 of 4 episodes ticked")).toBeVisible();
    expect(removals.getByText("0 of 1 episode ticked")).toBeVisible();
    expect(removals.getByText(/If Mirror copies from this server, its next run also marks them as unwatched on the others/)).toBeVisible();

    await user.click(removals.getByRole("button", { name: /Frieren/ }));
    expect(await removals.findByRole("checkbox", { name: /Aura/ })).not.toBeChecked();
    expect(removals.getByText(/last played/)).toHaveTextContent(new Date("2026-01-02T12:00:00Z").toLocaleDateString());
  });

  it("ticks or unticks everything, one show or one episode", async () => {
    const { user } = await openRestore();
    const additions = await adding();

    await user.click(additions.getByRole("button", { name: /Frieren/ }));
    await user.click(await additions.findByRole("checkbox", { name: /Magic/ }));
    expect(additions.getByRole("checkbox", { name: "Frieren" })).toBePartiallyChecked();
    expect(additions.getByText("2 of 4 episodes ticked")).toBeVisible();

    await user.click(additions.getByRole("checkbox", { name: "Bleach" }));
    expect(additions.getByText("1 of 4 episodes ticked")).toBeVisible();
    await user.click(additions.getByRole("checkbox", { name: "Select all" }));
    expect(additions.getByText("4 of 4 episodes ticked")).toBeVisible();

    const removals = await removing();
    expect(removals.getByText("0 of 1 episode ticked")).toBeVisible();
  });

  it("searches changes and skipped items, and only ticks what is shown", async () => {
    const { user } = await openRestore();
    const additions = await adding();

    await user.type(screen.getByRole("searchbox", { name: "Search shows" }), "blea");
    expect(additions.queryByRole("checkbox", { name: "Frieren" })).not.toBeInTheDocument();
    expect(screen.queryByText(/Skipped/)).not.toBeInTheDocument();
    await user.click(additions.getByRole("checkbox", { name: "Select all" }));
    await user.clear(screen.getByRole("searchbox", { name: "Search shows" }));
    expect(additions.getByText("3 of 4 episodes ticked")).toBeVisible();

    await user.type(screen.getByRole("searchbox", { name: "Search shows" }), "lost");
    expect(await screen.findByText("The server no longer has it")).toBeVisible();
    expect(screen.getByText(/Pilot/).closest("li")).toHaveTextContent("watched in the backup");
    expect(screen.getByText(/Tabula Rasa/).closest("li")).not.toHaveTextContent("watched in the backup");
    expect(screen.getAllByText("No changes match your search.")).toHaveLength(2);
  });

  it.each([
    { name: "nothing differs", skipped: [], text: "Nothing differs from this backup, so there is nothing to restore." },
    { name: "only skipped items are left", skipped: changes.skipped, text: "Nothing to restore, apart from what was skipped." },
  ])("says so when $name", async ({ skipped, text }) => {
    await openRestore({ "GET /api/restore/plan": planOf({ ...nothing, skipped }) });

    expect(await screen.findByText(text)).toBeVisible();
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
  });

  it.each(["plex", "jellyfin"])("warns that marking as watched on %s can clear resume positions", async (kind) => {
    const plan = planOf();
    await openRestore({ "GET /api/restore/plan": { ...plan, mediaSource: { ...plan.mediaSource, target: { ...plan.mediaSource.target, kind } } } });

    expect((await adding()).getByText(/Marking these as watched can also clear their resume positions on the server/)).toBeVisible();
  });

  it("marks as unwatched only what was ticked, apart from what adds history", async () => {
    const plan = planOf();
    const failure = "It was played again during the restore";
    const left = { ...plan, mediaSource: { ...plan.mediaSource, removals: [{ ...changes.removals[0], episodes: [{ ...changes.removals[0].episodes[0], failure }] }] } };
    let attempts = 0;
    const applied = { backup: { ...backup, id: 8, trigger: "before_restore" }, notNeeded: 0 };
    const { api, user } = await openRestore({
      "GET /api/restore/plan": plan,
      "POST /api/restore/plan/apply": () =>
        attempts++ === 0 ? { ...applied, plan: left, written: 0, failed: 1 } : { ...applied, plan: { ...plan, mediaSource: { ...plan.mediaSource, removals: [] } }, written: 1, failed: 0 },
    });
    const removals = await removing();
    expect(removals.getByText(/play dates, play counts and resume positions/)).toBeVisible();
    expect(removals.getByRole("button", { name: "Mark 0 episodes as unwatched" })).toBeDisabled();

    await user.click(removals.getByRole("checkbox", { name: "Frieren" }));
    await user.click(removals.getByRole("button", { name: "Mark 1 episode as unwatched" }));

    expect(await screen.findByText("1 episode could not be marked")).toBeVisible();
    expect((await removing()).getByText(new RegExp(failure))).toBeVisible();
    expect(await api.requestsTo("POST", "/api/restore/plan/apply")[0].json()).toEqual({ planMadeAt: plan.madeAt, removals: ["f9"] });

    await user.click((await removing()).getByRole("button", { name: "Mark 1 episode as unwatched" }));

    expect(await screen.findByText("Marked 1 episode as unwatched")).toBeVisible();
    expect(screen.queryByRole("region", { name: /Mark as unwatched/ })).not.toBeInTheDocument();
  });

  it("restores only what is ticked, and leaves what failed in the plan with its reason", async () => {
    const plan = planOf();
    const failure = "The server answered with an error";
    const left = { ...plan, mediaSource: { ...plan.mediaSource, additions: [{ ...changes.additions[1], episodes: [{ ...changes.additions[1].episodes[1], failure }] }] } };
    const { api, user } = await openRestore({
      "GET /api/restore/plan": plan,
      "POST /api/restore/plan/apply": { plan: left, backup: { ...backup, id: 8, trigger: "before_restore" }, written: 1, notNeeded: 0, failed: 2 },
    });
    const additions = await adding();
    await user.click(additions.getByRole("checkbox", { name: "Bleach" }));

    await user.click(additions.getByRole("button", { name: "Mark 3 episodes as watched" }));

    expect(await screen.findByText("Marked 1 episode as watched")).toBeVisible();
    expect(screen.getByText("2 episodes could not be marked")).toBeVisible();
    expect((await adding()).getByText(`2 episodes not marked: ${failure}`)).toBeVisible();
    expect(screen.queryByRole("checkbox", { name: "Bleach" })).not.toBeInTheDocument();
    expect(await api.requestsTo("POST", "/api/restore/plan/apply")[0].json()).toEqual({ planMadeAt: plan.madeAt, additions: ["f1", "f2"] });
  });

  it("can't restore without anything ticked", async () => {
    const { user } = await openRestore();
    const additions = await adding();

    await user.click(additions.getByRole("checkbox", { name: "Select all" }));

    expect(additions.getByRole("button", { name: "Mark 0 episodes as watched" })).toBeDisabled();
  });

  it("only says that Plex will show today for a Plex server", async () => {
    await openRestore({ "GET /api/restore/plan": planOf({ target: { ...plex, kind: "jellyfin" } }) });

    await adding();
    expect(screen.queryByText(/Plex will show/)).not.toBeInTheDocument();
  });

  it.each([
    {
      name: "the server can't be backed up first",
      response: {
        status: 502,
        body: { error: "restore_target_unavailable", unavailableMediaSources: [{ ...plex, needsSignIn: false, reason: "It has no episodes, so its libraries may be missing" }] },
      },
      text: "Nothing was restored, because the server couldn't be backed up first. http://plex.local:32400: It has no episodes, so its libraries may be missing.",
    },
    { name: "the plex account changed", response: { status: 409, body: { error: "restore_account_changed" } }, text: /^Nothing was restored, because .* Plex account .* Make a new plan/ },
    { name: "the plan was replaced", response: { status: 409, body: { error: "changes_not_in_plan" } }, text: /^Nothing was restored, because the plan has changed/ },
  ])("says nothing was restored when $name", async ({ response, text }) => {
    const { user } = await openRestore({ "POST /api/restore/plan/apply": response });

    await user.click((await adding()).getByRole("button", { name: /^Mark/ }));

    expect(await screen.findByRole("alert")).toHaveTextContent(text);
    expect(await adding()).toBeDefined();
  });

  it("shows a restore already running when opened, then what is left of the plan", async () => {
    let ended = false;
    await openRestore({
      "GET /api/restore/plan": () => (ended ? planOf(nothing) : planOf()),
      "GET /api/restore/run": () => (ended ? null : { kind: "apply", startedAt: hoursAgo(1) }),
    });

    expect(await screen.findByText(/Backing up the server, then marking the episodes you chose\./)).toBeVisible();
    expect((await adding()).getByRole("button", { name: /^Mark/ })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Make a new plan" })).toBeDisabled();
    ended = true;

    expect(await screen.findByText(/Nothing differs from this backup/, undefined, { timeout: 4000 })).toBeVisible();
    expect(screen.queryByText(/Backing up the server/)).not.toBeInTheDocument();
  });

  it.each([
    { account: "different", text: /made with another Plex account/ },
    { account: "unknown", text: /isn't known which Plex account/ },
  ])("warns and ticks nothing when the plex account is $account", async ({ account, text }) => {
    await openRestore({ "GET /api/restore/plan": planOf({ account }) });

    expect(await screen.findByText(text)).toBeVisible();
    expect((await adding()).getByText("0 of 4 episodes ticked")).toBeVisible();
  });

  it("names another jellyfin user rather than a plex account", async () => {
    await openRestore({ "GET /api/restore/plan": planOf({ target: jellyfin, account: "different" }) });

    expect(await screen.findByText(/made as another Jellyfin user/)).toBeVisible();
    expect((await adding()).getByText("0 of 4 episodes ticked")).toBeVisible();
  });

  it("plans a restore to another server once it is chosen", async () => {
    const { api, user } = await openRestore(
      {
        "GET /api/media-sources": [plex, jellyfin],
        "GET /api/restore/plan": { status: 404, body: { error: "no_plan" } },
        "POST /api/restore/plan": planOf({ target: jellyfin, sameServer: false, account: "separate" }),
      },
      "/backups/restore?backup=7",
    );

    expect(await screen.findByRole("radio", { name: /The server it was backed up from/ })).toBeChecked();
    await user.click(await screen.findByRole("radio", { name: /http:\/\/jellyfin.local:8096/ }));
    await user.click(screen.getByRole("button", { name: "Make a plan" }));

    expect(await screen.findByText(/history in this backup is from/)).toHaveTextContent(
      "The history in this backup is from http://old.local:32400 (Plex). It would be written to another server, http://jellyfin.local:8096 (Jellyfin), for the account you use there.",
    );
    expect(await api.requestsTo("POST", "/api/restore/plan")[0].json()).toEqual({ backupId: 7, mediaSourceId: 2 });
    expect((await adding()).getByText("4 of 4 episodes ticked")).toBeVisible();
    expect((await removing()).getByText("0 of 1 episode ticked")).toBeVisible();
    expect((await removing()).getByText(/may be this server's own history/)).toBeVisible();
  });

  it("plans again for the same other server", async () => {
    await openRestore({ "GET /api/media-sources": [plex, jellyfin], "GET /api/restore/plan": planOf({ target: jellyfin, sameServer: false, account: "separate" }) });

    expect(await screen.findByRole("radio", { name: /http:\/\/jellyfin.local:8096/ })).toBeChecked();
  });

  it("ticks nothing for another server when the plex accounts differ", async () => {
    await openRestore({ "GET /api/restore/plan": planOf({ sameServer: false, account: "different" }) });

    expect(await screen.findByText(/made with another Plex account/)).toBeVisible();
    expect(screen.getByText(/written to another server/)).toBeVisible();
    expect((await adding()).getByText("0 of 4 episodes ticked")).toBeVisible();
  });

  it("says why no plan was made and keeps the last one", async () => {
    const { user } = await openRestore({
      "POST /api/restore/plan": {
        status: 502,
        body: { error: "restore_target_unavailable", unavailableMediaSources: [{ ...plex, needsSignIn: false, reason: "It could not be reached" }] },
      },
    });

    await user.click(await screen.findByRole("button", { name: "Make a new plan" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("No plan was made. http://plex.local:32400: It could not be reached.");
    expect(await adding()).toBeDefined();
  });

  it("explains when the server is no longer a media source", async () => {
    const { user } = await openRestore({ "POST /api/restore/plan": { status: 409, body: { error: "restore_target_missing" } } });

    await user.click(await screen.findByRole("button", { name: "Make a new plan" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("The server this backup was made of isn't one of your media sources");
  });

  it("can't plan again from a backup that was deleted, but keeps its plan", async () => {
    await openRestore({ "GET /api/backups": [] });

    expect(await adding()).toBeDefined();
    expect(screen.getByRole("button", { name: "Make a new plan" })).toBeDisabled();
    expect(screen.getByRole("link", { name: "Choose a backup" })).toBeVisible();
  });

  it("follows a plan already being made when opened, then shows it", async () => {
    let ended = false;
    await openRestore({
      "GET /api/restore/plan": () => (ended ? planOf() : { status: 404, body: { error: "no_plan" } }),
      "GET /api/restore/run": () => (ended ? null : { kind: "plan", startedAt: hoursAgo(3) }),
    });

    expect(await screen.findByText(/Making a plan\./)).toBeVisible();
    ended = true;

    expect(await screen.findByRole("region", { name: /Mark as watched/ }, { timeout: 4000 })).toBeVisible();
    expect(screen.queryByText(/Making a plan\./)).not.toBeInTheDocument();
  });
});
