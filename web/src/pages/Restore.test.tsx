import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { FakeRoutes } from "@/test/fakeApi";
import { renderApp } from "@/test/renderApp";

const plex = { id: 1, url: "http://plex.local:32400", kind: "plex" };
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

const planOf = (mediaSource: object = {}) => ({ madeAt: hoursAgo(2), backup, mediaSource: { target: plex, account: "same", ...changes, ...mediaSource } });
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
    await user.click(removals.getByRole("checkbox", { name: "Select all" }));
    expect(removals.getByText("1 of 1 episode ticked")).toBeVisible();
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

  it("says the plan can't be applied yet, without a button for it", async () => {
    await openRestore();

    expect(await screen.findByText(/Restoring isn't available yet/)).toBeVisible();
    expect(screen.queryByRole("button", { name: /^(Restore|Mark|Apply)/ })).not.toBeInTheDocument();
  });

  it.each([
    { account: "different", text: /made with another Plex account/ },
    { account: "unknown", text: /isn't known which Plex account/ },
  ])("warns and ticks nothing when the plex account is $account", async ({ account, text }) => {
    await openRestore({ "GET /api/restore/plan": planOf({ account }) });

    expect(await screen.findByText(text)).toBeVisible();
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
