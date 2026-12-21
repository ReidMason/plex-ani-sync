import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { renderApp } from "@/test/renderApp";

const routes = {
  "GET /api/trackers/anilist": {
    username: "reid",
    authorised: true,
    authorisationAvailable: true,
    previousUsername: null,
  },
  "GET /api/schedule": { enabled: false, mode: "daily", timezone: "UTC" },
  "GET /api/media-sources/1/libraries": [],
};

const actions = [
  {
    label: "Clear metadata",
    method: "DELETE",
    path: "/api/maintenance/anilist-metadata",
    done: "AniList metadata cleared",
  },
  {
    label: "Clear caches",
    method: "DELETE",
    path: "/api/maintenance/sync-caches",
    done: "Plex shows and AniList list cleared",
  },
  {
    label: "Refresh now",
    method: "POST",
    path: "/api/maintenance/mapping-dataset/refresh",
    done: "Mapping dataset refreshed",
  },
  {
    label: "Clear plan",
    method: "DELETE",
    path: "/api/sync/plan",
    done: "Sync plan cleared",
  },
];

describe("Maintenance", () => {
  it.each(actions)("$label runs only after confirming", async ({ label, method, path, done }) => {
    const { api, user } = await renderApp({ ...routes, [`${method} ${path}`]: null }, "/settings");

    await user.click(await screen.findByRole("button", { name: label }));
    expect(api.requestsTo(method, path)).toHaveLength(0);

    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("button", { name: "Confirm" }));

    expect(await screen.findByText(done)).toBeInTheDocument();
    expect(api.requestsTo(method, path)).toHaveLength(1);
  });

  it("has no side effects when cancelled", async () => {
    const { api, user } = await renderApp(routes, "/settings");

    await user.click(await screen.findByRole("button", { name: "Clear plan" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));

    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(api.requestsTo("DELETE", "/api/sync/plan")).toHaveLength(0);
    expect(screen.queryByText("Sync plan cleared")).not.toBeInTheDocument();
  });

  it("shows an alert when an action fails", async () => {
    const { user } = await renderApp({ ...routes, "DELETE /api/sync/plan": { status: 500 } }, "/settings");

    await user.click(await screen.findByRole("button", { name: "Clear plan" }));
    await user.click(
      within(await screen.findByRole("dialog")).getByRole("button", {
        name: "Confirm",
      }),
    );

    expect(await screen.findByText(/Clearing the sync plan failed/)).toBeInTheDocument();
    expect(screen.queryByText("Sync plan cleared")).not.toBeInTheDocument();
  });
});
