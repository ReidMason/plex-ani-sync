import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { fakeMe } from "@/test/fakeApi";
import { renderApp } from "@/test/renderApp";

const change = (anilistId: number, title: string, current: { status: string; progress: number } | null = null) => ({
  anilistId,
  seasons: [1],
  title,
  current,
  proposed: { status: "CURRENT", progress: 3 },
  reason: "",
});

const plan = {
  changes: [change(1, "Frieren"), change(2, "Bleach"), change(3, "Naruto", { status: "PLANNING", progress: 0 })],
  skipped: [{ title: "Mystery Show", status: "unmapped", reason: "No mapping found" }],
  unavailableMediaSources: [],
  computedAt: new Date().toISOString(),
  trigger: "manual",
  outcome: "succeeded",
  mode: "daily",
  written: 0,
  failed: [],
};

const routes = {
  "GET /api/sync/plan": plan,
  "GET /api/trackers/anilist": { username: "reid", authorised: true, authorisationAvailable: true, previousUsername: null },
  "GET /api/media-sources/1/libraries": [{ key: "1", title: "Anime", selected: true }],
};

const synced = (...ids: number[]) => ({ results: ids.map((anilistId) => ({ anilistId, result: "synced" })) });

async function openSync(applyResponses: unknown[] = []) {
  const app = await renderApp({ ...routes, "POST /api/sync/apply": () => applyResponses.shift() }, "/sync");
  await screen.findByText("Frieren");
  return app;
}

const appliedIds = async (api: Awaited<ReturnType<typeof openSync>>["api"]) =>
  (await api.requestsTo("POST", "/api/sync/apply")[0].json()).items.map((i: { anilistId: number }) => i.anilistId);

describe("Sync page selection", () => {
  it("shows the selected count in the bulk header and offers Sync selected only once something is picked", async () => {
    const { user } = await openSync();
    const bulk = screen.getByRole("region", { name: "Bulk actions" });
    expect(within(bulk).queryByRole("button", { name: /Sync selected/ })).not.toBeInTheDocument();

    await user.click(screen.getByRole("checkbox", { name: "Select Frieren" }));

    expect(within(bulk).getByRole("status")).toHaveTextContent("1 selected");
    expect(within(bulk).getByRole("button", { name: "Sync selected" })).toBeEnabled();
  });

  it("selects every visible change with select all and clears again", async () => {
    const { user } = await openSync();
    const bulk = screen.getByRole("region", { name: "Bulk actions" });

    await user.click(within(bulk).getByRole("checkbox", { name: "Select all" }));
    expect(within(bulk).getByRole("status")).toHaveTextContent("3 selected");

    await user.click(within(bulk).getByRole("button", { name: "Clear selection" }));
    expect(within(bulk).getByRole("status")).toHaveTextContent("Select all");
    expect(screen.getByRole("checkbox", { name: "Select Frieren" })).not.toBeChecked();
  });

  it("limits select all to changes matching the search", async () => {
    const { api, user } = await openSync([synced(2)]);
    await user.type(screen.getByRole("searchbox", { name: "Search shows" }), "blea");

    const bulk = screen.getByRole("region", { name: "Bulk actions" });
    await user.click(within(bulk).getByRole("checkbox", { name: "Select all" }));
    expect(within(bulk).getByRole("status")).toHaveTextContent("1 selected");

    await user.click(within(bulk).getByRole("button", { name: "Sync selected" }));
    await waitFor(() => expect(api.requestsTo("POST", "/api/sync/apply")).toHaveLength(1));
    expect(await appliedIds(api)).toEqual([2]);
  });

  it("selects a row by clicking it and syncs only the selection", async () => {
    const { api, user } = await openSync([synced(2, 3)]);
    await user.click(screen.getByText("Naruto"));
    await user.click(screen.getByRole("checkbox", { name: "Select Bleach" }));

    await user.click(screen.getByRole("button", { name: "Sync selected" }));

    await waitFor(() => expect(api.requestsTo("POST", "/api/sync/apply")).toHaveLength(1));
    expect(await appliedIds(api)).toEqual([2, 3]);
    await waitFor(() => expect(screen.queryByText("Bleach")).not.toBeInTheDocument());
    expect(screen.getByText("Frieren")).toBeInTheDocument();
  });

  it("syncs a single row and all changes", async () => {
    const { api, user } = await openSync([synced(1), synced(2, 3)]);
    const row = screen.getByText("Frieren").closest("li")!;
    await user.click(within(row).getByRole("button", { name: "Sync" }));
    await waitFor(() => expect(screen.queryByText("Frieren")).not.toBeInTheDocument());
    expect(await appliedIds(api)).toEqual([1]);

    await user.click(screen.getByRole("button", { name: "Sync all (2)" }));
    await waitFor(() => expect(api.requestsTo("POST", "/api/sync/apply")).toHaveLength(2));
    expect(await api.requestsTo("POST", "/api/sync/apply")[1].json()).toMatchObject({ items: [{ anilistId: 2 }, { anilistId: 3 }] });
  });

  it("announces how many changes were synced", async () => {
    const { user } = await openSync([synced(2, 3)]);
    await user.click(screen.getByRole("button", { name: "Sync all (3)" }));

    expect((await screen.findAllByText("Synced 2 changes to AniList")).length).toBeGreaterThan(0);
  });

  it("keeps a failed change listed and deselected with an alert", async () => {
    const { user } = await openSync([{ results: [{ anilistId: 1, result: "failed", reason: "boom" }] }]);
    await user.click(screen.getByRole("checkbox", { name: "Select Frieren" }));
    await user.click(screen.getByRole("button", { name: "Sync selected" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("Failed: boom");
    expect(screen.getByRole("checkbox", { name: "Select Frieren" })).not.toBeChecked();
  });

  it("explains when a newer plan holds the change back", async () => {
    const { user } = await openSync([{ status: 409, body: { error: "changes_held_back" } }]);
    await user.click(screen.getByRole("button", { name: "Sync all (3)" }));

    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Nothing was synced. A newer plan holds back changes to paused or dropped until every media source can be read. Reload the page to see it",
    );
    expect(screen.getByText("Frieren")).toBeInTheDocument();
  });

  it("lists skipped shows inside a collapsible", async () => {
    const { user } = await openSync();
    expect(screen.queryByText("No mapping found")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /Skipped \(1\)/ }));
    expect(await screen.findByText("No mapping found")).toBeVisible();
  });
});

describe("Sync page with an Unavailable Media Source", () => {
  const unavailable = (id: number, url: string, needsSignIn = false) => ({ id, url, kind: "plex", needsSignIn });

  it("warns about each source the plan is missing and that changes were held back", async () => {
    const unavailableMediaSources = [unavailable(1, "http://attic:32400"), unavailable(2, "http://cabin:32400")];
    await renderApp({ ...routes, "GET /api/sync/plan": { ...plan, unavailableMediaSources } }, "/sync");

    const warning = (await screen.findByText(/http:\/\/attic:32400/)).closest("[role]");
    expect(warning).toHaveTextContent("http://cabin:32400");
    expect(warning).toHaveTextContent(/Changes to paused or dropped are held back/);
  });

  it("tells an expired sign-in apart from a source that could not be reached", async () => {
    const unavailableMediaSources = [unavailable(1, "http://attic:32400"), unavailable(2, "http://cabin:32400", true)];
    await renderApp(
      { ...routes, "GET /api/media-sources": unavailableMediaSources, "GET /api/sync/plan": { ...plan, unavailableMediaSources } },
      "/sync",
    );

    const expired = await screen.findByText(/sign-in has expired/);
    expect(expired).toHaveTextContent("http://cabin:32400");
    expect(expired).not.toHaveTextContent("http://attic:32400");
    expect(within(expired).getByRole("link", { name: "Sign in again" })).toHaveAttribute("href", "/media-sources");
    expect(expired.closest("[role]")).toHaveTextContent("Could not read http://attic:32400.");
  });

  it("no longer blames the sign-in once the User has signed in again", async () => {
    const unavailableMediaSources = [unavailable(1, "http://attic:32400", true)];
    await renderApp(
      {
        ...routes,
        "GET /api/media-sources": [unavailable(1, "http://attic:32400")],
        "GET /api/sync/plan": { ...plan, unavailableMediaSources },
      },
      "/sync",
    );

    expect(await screen.findByText(/Could not read http:\/\/attic:32400/)).toHaveTextContent(/Changes to paused or dropped are held back/);
    expect(screen.queryByText(/[Ss]ign.in/)).not.toBeInTheDocument();
  });

  it("does not mention sign-in when no source needs it", async () => {
    const unavailableMediaSources = [unavailable(1, "http://attic:32400")];
    await renderApp({ ...routes, "GET /api/sync/plan": { ...plan, unavailableMediaSources } }, "/sync");

    await screen.findByText(/http:\/\/attic:32400/);
    expect(screen.queryByText(/[Ss]ign.in/)).not.toBeInTheDocument();
  });

  it("drops the warning once a refreshed plan reaches every source", async () => {
    let current = { ...plan, unavailableMediaSources: [unavailable(1, "http://attic:32400")] };
    const { user } = await renderApp(
      {
        ...routes,
        "GET /api/sync/plan": () => current,
        "POST /api/sync": () => (current = { ...plan, computedAt: new Date(Date.now() + 1000).toISOString() }),
      },
      "/sync",
    );
    await screen.findByText(/http:\/\/attic:32400/);

    await user.click(screen.getByRole("button", { name: "Refresh plan" }));

    await waitFor(() => expect(screen.queryByText(/http:\/\/attic:32400/)).not.toBeInTheDocument());
  });

  it.each([
    ["misses a source", { status: 200, body: plan }],
    ["fails", { status: 403, body: { error: "no_access" } }],
  ])("asks to sign in again on the media sources page after a sync that %s", async (_, response) => {
    let expired = false;
    const { user } = await renderApp(
      {
        ...routes,
        "GET /api/plex/servers": [],
        "GET /api/me": () => fakeMe(expired),
        "GET /api/media-sources": () => [unavailable(1, "http://attic:32400", expired)],
        "POST /api/sync": () => {
          expired = true;
          return response;
        },
      },
      "/sync",
    );
    await user.click(await screen.findByRole("button", { name: "Refresh plan" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Refresh plan" })).toBeEnabled());

    await user.click(screen.getByRole("link", { name: "Media sources" }));

    expect(await screen.findByText("Needs sign-in")).toBeVisible();
    expect(screen.getByRole("alert")).toHaveTextContent("Plex rejected your sign-in");
  });

  it("shows no warning when every source was read", async () => {
    await openSync();

    expect(screen.queryByText(/Could not read/)).not.toBeInTheDocument();
  });
});
