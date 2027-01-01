import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { FakeRoutes } from "@/test/fakeApi";
import { renderApp } from "@/test/renderApp";

const hoursAgo = (n: number) => new Date(Date.now() - n * 3_600_000).toISOString();
const backup = { id: 7, madeAt: hoursAgo(48), trigger: "manual", origin: { kind: "anilist", address: "alice_anime" }, items: 412 };
const authorised = { username: "alice_anime", authorised: true, authorisationAvailable: true, previousUsername: null };

const addition = {
  mediaId: 10,
  title: "Frieren",
  current: null,
  restored: { status: "COMPLETED", progress: 28, score: 85, private: true, hiddenFromStatusLists: false, notes: "Cried", customLists: ["Favourites"], startedAt: { year: 2024, month: 3 } },
  changes: [],
  removes: [],
  notRestorable: ['The custom list "Gone" isn\'t on the AniList account'],
};
const raised = { mediaId: 20, title: "Bleach", current: { status: "CURRENT", progress: 3 }, restored: { status: "CURRENT", progress: 9 }, changes: ["progress"], removes: [] };
const lowered = {
  mediaId: 30,
  title: "Akira",
  current: { status: "COMPLETED", progress: 1, score: 90 },
  restored: { status: "COMPLETED", progress: 1 },
  changes: ["score"],
  removes: ["score"],
};
const deletion = { mediaId: 40, title: "Dandadan", current: { status: "CURRENT", progress: 2 }, restored: null, changes: [], removes: [] };
const skipped = [{ mediaId: 50, title: "Lost", reason: "It isn't known whether it was added since" }];

const planOf = (anilist: object = {}) => ({
  madeAt: hoursAgo(2),
  backup,
  anilist: { username: "alice_anime", account: "same", entries: [lowered, raised, deletion, addition], skipped, ...anilist },
});

const openRestore = (routes: FakeRoutes = {}) =>
  renderApp({ "GET /api/backups": [backup], "GET /api/restore/plan": planOf(), "GET /api/trackers/anilist": authorised, ...routes }, "/backups/restore");

const adding = async () => within(await screen.findByRole("region", { name: "Add back" }));
const losing = async () => within(await screen.findByRole("region", { name: "Overwrite or delete" }));

describe("Restore page for AniList", () => {
  it("ticks only what loses nothing, and shows the two apart", async () => {
    await openRestore();

    const additions = await adding();
    const removals = await losing();
    for (const name of ["Frieren", "Bleach"]) expect(additions.getByRole("checkbox", { name })).toBeChecked();
    for (const name of ["Akira", "Dandadan"]) expect(removals.getByRole("checkbox", { name })).not.toBeChecked();
    expect(additions.getByText("2 of 2 entries ticked")).toBeVisible();
    expect(removals.getByText("0 of 2 entries ticked")).toBeVisible();
    expect(screen.getByText(/^Made/)).toHaveTextContent("2 entries to add back, 2 entries to overwrite or delete, 1 entry skipped");
  });

  it("shows current and restored values of each entry, and what can't be restored", async () => {
    await openRestore();

    const additions = await adding();
    const removals = await losing();
    const item = (within: typeof additions, name: string) => within.getByRole("checkbox", { name }).closest("li");
    expect(item(additions, "Bleach")).toHaveTextContent("Progress3 → 9");
    for (const text of ["Not on your list now", "StatusCompleted", "Score85 of 100", "PrivateYes", "NotesCried", "Custom listsFavourites", "Started2024-03", 'The custom list "Gone"'])
      expect(item(additions, "Frieren")).toHaveTextContent(text);
    expect(item(removals, "Akira")).toHaveTextContent("Score90 of 100 → none");
    expect(item(removals, "Dandadan")).toHaveTextContent("Added since the backup. It would be deleted from your list");
  });

  it("restores only what is ticked in one part, and unticks what would now lose something", async () => {
    const plan = planOf();
    const failure = "AniList didn't save this as asked: score";
    const left = { ...plan, anilist: { ...plan.anilist, entries: [{ ...lowered, ...{ mediaId: 20, title: "Bleach" }, failure }] } };
    const { api, user } = await openRestore({
      "GET /api/restore/plan": plan,
      "POST /api/restore/plan/apply": { plan: left, backup: { ...backup, id: 8, trigger: "before_restore" }, written: 1, notNeeded: 1, failed: 1 },
    });
    const additions = await adding();
    await user.click(additions.getByRole("checkbox", { name: "Frieren" }));

    await user.click(additions.getByRole("button", { name: "Add back 1 entry" }));

    expect(await screen.findByText("Restored 1 entry")).toBeVisible();
    expect(screen.getByText("1 entry could not be restored")).toBeVisible();
    expect(screen.getByText("1 entry was already as in the backup")).toBeVisible();
    expect(await api.requestsTo("POST", "/api/restore/plan/apply")[0].json()).toEqual({ planMadeAt: plan.madeAt, entries: [20] });
    const removals = await losing();
    expect(removals.getByText(failure)).toBeVisible();
    expect(removals.getByRole("checkbox", { name: "Bleach" })).not.toBeChecked();
  });

  it("searches, and only ticks what is shown", async () => {
    const { user } = await openRestore();
    const additions = await adding();

    await user.type(screen.getByRole("searchbox", { name: "Search entries" }), "blea");
    expect(additions.queryByRole("checkbox", { name: "Frieren" })).not.toBeInTheDocument();
    await user.click(additions.getByRole("checkbox", { name: "Select all" }));
    await user.clear(screen.getByRole("searchbox", { name: "Search entries" }));
    expect(additions.getByText("1 of 2 entries ticked")).toBeVisible();

    await user.type(screen.getByRole("searchbox", { name: "Search entries" }), "lost");
    expect(await screen.findByText(skipped[0].reason)).toBeVisible();
  });

  it("says that AniList must be authorised, and makes and restores nothing", async () => {
    const { user } = await openRestore({ "GET /api/trackers/anilist": { ...authorised, authorised: false } });

    expect(await screen.findByText(/AniList must be authorised before it can be restored/)).toBeVisible();
    expect(screen.getByRole("link", { name: "Authorise AniList" })).toHaveAttribute("href", "/settings");
    expect(screen.getByRole("button", { name: "Make a new plan" })).toBeDisabled();
    expect((await adding()).getByRole("button", { name: /^Add back/ })).toBeDisabled();
    await user.click((await losing()).getByRole("checkbox", { name: "Akira" }));
    expect((await losing()).getByRole("button", { name: /^Overwrite/ })).toBeDisabled();
  });

  it("names both accounts when they differ, and ticks nothing", async () => {
    await openRestore({ "GET /api/restore/plan": planOf({ username: "bob_anime", account: "different", entries: [raised] }) });

    expect(await screen.findByText(/This backup is of alice_anime, but would be restored to bob_anime/)).toBeVisible();
    expect((await adding()).getByRole("checkbox", { name: "Bleach" })).not.toBeChecked();
  });

  it("says what an incomplete backup leaves alone", async () => {
    await openRestore({ "GET /api/restore/plan": planOf({ incompleteReason: "AniList wasn't authorised." }) });

    expect(await screen.findByText(/This backup is incomplete.*AniList wasn't authorised.*deletes nothing/)).toBeVisible();
  });

  it("warns that AniList can post changes to the activity feed", async () => {
    await openRestore();

    expect(await screen.findByText(/AniList may post .* activity feed/)).toBeVisible();
  });

  it("doesn't offer a server to restore a list to, and sends none", async () => {
    const { api, user } = await openRestore({ "POST /api/restore/plan": planOf() });
    await adding();

    expect(screen.queryByRole("radiogroup")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Make a new plan" }));
    await adding();

    expect(await api.requestsTo("POST", "/api/restore/plan")[0].json()).toEqual({ backupId: 7 });
  });

  it("says so when nothing differs", async () => {
    await openRestore({ "GET /api/restore/plan": planOf({ entries: [], skipped: [] }) });

    expect(await screen.findByText("Nothing differs from this backup, so there is nothing to restore.")).toBeVisible();
  });

  it.each([
    { response: { status: 409, body: { error: "anilist_not_authorised" } }, text: /^Nothing was restored, because AniList isn't authorised/ },
    { response: { status: 409, body: { error: "restore_account_changed" } }, text: /^Nothing was restored, because another AniList account/ },
    {
      response: { status: 502, body: { error: "restore_tracker_unavailable", failedTracker: { kind: "anilist", username: "alice_anime", reason: "AniList could not be reached" } } },
      text: "Nothing was restored, because AniList couldn't be backed up first. AniList could not be reached.",
    },
  ])("says why nothing was restored", async ({ response, text }) => {
    const { user } = await openRestore({ "POST /api/restore/plan/apply": response });

    await user.click((await adding()).getByRole("button", { name: /^Add back/ }));

    expect(await screen.findByText(text)).toBeVisible();
  });
});
