import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { fakeMe } from "@/test/fakeApi";
import { renderApp } from "@/test/renderApp";

const plan = (overrides = {}) => ({
  changes: [
    { anilistId: 1, seasons: [1], title: "A", current: null, proposed: { status: "CURRENT", progress: 3 }, reason: "" },
    { anilistId: 2, seasons: [1], title: "B", current: null, proposed: { status: "CURRENT", progress: 1 }, reason: "" },
  ],
  skipped: [],
  computedAt: "2026-01-01T10:00:00Z",
  trigger: "scheduled",
  outcome: "succeeded",
  mode: "dry_run",
  written: 0,
  failed: [],
  ...overrides,
});

const baseRoutes = {
  "GET /api/sync/activity": [],
  "GET /api/audit-records": [],
  "GET /api/schedule": { enabled: true, mode: "dry_run", timezone: "UTC", nextRunAt: "2030-05-01T10:00:00Z" },
};

describe("overview sync status", () => {
  it("leads with the last run outcome, next run and pending changes", async () => {
    await renderApp({ ...baseRoutes, "GET /api/sync/plan": plan() });

    const status = await screen.findByRole("region", { name: "Sync status" });
    expect(await within(status).findByText("Succeeded")).toBeInTheDocument();
    expect(await within(status).findByText(/Next run/)).toBeInTheDocument();
    expect(within(status).getByRole("link", { name: "2 pending changes" })).toHaveAttribute("href", "/sync");
  });

  it("flags a failed last run", async () => {
    await renderApp({ ...baseRoutes, "GET /api/sync/plan": plan({ outcome: "failed" }) });

    const status = await screen.findByRole("region", { name: "Sync status" });
    expect(await within(status).findByText("Failed")).toBeInTheDocument();
  });

  it("says no sync has run yet", async () => {
    await renderApp({ ...baseRoutes, "GET /api/sync/plan": { status: 404 } });

    const status = await screen.findByRole("region", { name: "Sync status" });
    expect(await within(status).findByText("Not run yet")).toBeInTheDocument();
  });

  it("states scheduled sync is off", async () => {
    await renderApp({ ...baseRoutes, "GET /api/schedule": { enabled: false, mode: "dry_run", timezone: "UTC" }, "GET /api/sync/plan": plan() });

    expect(await screen.findByText("Scheduled sync is off")).toBeInTheDocument();
  });
});

describe("overview connection status", () => {
  it("shows server status once rather than per server", async () => {
    await renderApp({
      ...baseRoutes,
      "GET /api/sync/plan": plan(),
      "GET /api/media-sources": [
        { id: 1, url: "http://plex.local:32400", kind: "plex" },
        { id: 2, url: "http://plex.other:32400", kind: "plex" },
      ],
    });

    expect(await screen.findByText("http://plex.other:32400")).toBeInTheDocument();
    expect(screen.getAllByRole("img", { name: "Connected" })).toHaveLength(1);
  });

  it("shows needs sign-in once and keeps the banner", async () => {
    await renderApp({ ...baseRoutes, "GET /api/me": fakeMe(true), "GET /api/sync/plan": plan() });

    expect(await screen.findByRole("alert")).toHaveTextContent("Plex rejected your sign-in");
    expect(screen.getAllByRole("img", { name: "Needs sign-in" })).toHaveLength(1);
  });
});
