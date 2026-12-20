import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { renderApp } from "@/test/renderApp";

const routes = {
  "GET /api/me": { displayName: "Reid", version: "1.0.0", plex: { username: "reid", needsReSignIn: false } },
  "GET /api/media-sources": [{ id: 1, url: "http://plex.local:32400", kind: "plex" }],
  "GET /api/trackers/anilist": { username: "reid", authorised: true, authorisationAvailable: true, previousUsername: null },
  "GET /api/schedule": { enabled: false, mode: "daily", timezone: "UTC" },
  "DELETE /api/sync/plan": null,
};

const deletes = (requests: Request[]) => requests.filter((r) => r.method === "DELETE" && new URL(r.url).pathname === "/api/sync/plan");

describe("Maintenance", () => {
  it("clears the sync plan only after confirming", async () => {
    const { api, user } = await renderApp(routes, "/settings");

    await user.click(await screen.findByRole("button", { name: "Clear plan" }));
    expect(deletes(api.requests)).toHaveLength(0);

    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("button", { name: "Confirm" }));

    expect(await screen.findByText("Cleared")).toBeInTheDocument();
    expect(deletes(api.requests)).toHaveLength(1);
  });

  it("has no side effects when cancelled", async () => {
    const { api, user } = await renderApp(routes, "/settings");

    await user.click(await screen.findByRole("button", { name: "Clear plan" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));

    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(deletes(api.requests)).toHaveLength(0);
    expect(screen.queryByText("Cleared")).not.toBeInTheDocument();
  });
});
