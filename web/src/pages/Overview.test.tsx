import { act, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { fakeMe } from "@/test/fakeApi";
import { renderApp } from "@/test/renderApp";

const plan = (overrides = {}) => ({
  changes: [
    { anilistId: 1, seasons: [1], title: "A", current: null, proposed: { status: "CURRENT", progress: 3 }, reason: "" },
    { anilistId: 2, seasons: [1], title: "B", current: null, proposed: { status: "CURRENT", progress: 1 }, reason: "" },
  ],
  skipped: [],
  unavailableMediaSources: [],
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

describe("overview with an Unavailable Media Source", () => {
  const attic = { id: 2, url: "http://attic:32400", kind: "plex", needsSignIn: false };

  it("warns that the latest sync missed the source, and names it", async () => {
    await renderApp({ ...baseRoutes, "GET /api/sync/plan": plan({ unavailableMediaSources: [attic] }) });

    expect(await screen.findByText(/Could not read http:\/\/attic:32400/)).toHaveTextContent("The latest sync plan only covers your other media sources");
  });

  it("drops the warning once a new sync reaches every source", async () => {
    let current = plan({ unavailableMediaSources: [attic] });
    const { user } = await renderApp({ ...baseRoutes, "GET /api/sync/plan": () => current });
    await screen.findByText(/Could not read/);
    current = plan();

    await user.click(screen.getByRole("link", { name: "Settings" }));
    await screen.findByRole("heading", { level: 1, name: "Settings" });
    await user.click(screen.getByRole("link", { name: "Overview" }));

    await screen.findByRole("region", { name: "Sync status" });
    await waitFor(() => expect(screen.queryByText(/Could not read/)).not.toBeInTheDocument());
  });

  it("stops blaming the sign-in as soon as the User has signed in again", async () => {
    vi.stubGlobal("open", vi.fn(() => null));
    let expired = true;
    const { user } = await renderApp({
      ...baseRoutes,
      "GET /api/me": () => fakeMe(expired),
      "GET /api/media-sources": () => [{ ...attic, needsSignIn: expired }],
      "GET /api/sync/plan": plan({ unavailableMediaSources: [{ ...attic, needsSignIn: true }] }),
      "POST /api/plex/pins": { id: 1, code: "abc", authUrl: "http://plex.test/auth" },
      "POST /api/plex/pins/1/poll": () => {
        expired = false;
        return { status: 200, body: { status: "linked" } };
      },
    });
    expect(await screen.findByText(/sign-in has expired/)).toHaveTextContent("http://attic:32400");

    await user.click(screen.getByRole("button", { name: "Sign in to Plex" }));

    await waitFor(() => expect(screen.queryByText(/sign-in has expired/)).not.toBeInTheDocument(), { timeout: 4000 });
    expect(screen.getByText(/Could not read http:\/\/attic:32400/)).toBeInTheDocument();
  });

  it("shows no warning before the first sync", async () => {
    await renderApp({ ...baseRoutes, "GET /api/sync/plan": { status: 404 } });

    await screen.findByText("Not run yet");
    expect(screen.queryByText(/Could not read/)).not.toBeInTheDocument();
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

describe("overview when a run finds the sign-in expired", () => {
  const source = (needsSignIn: boolean) => ({ id: 1, url: "http://attic:32400", kind: "plex", needsSignIn });

  function controllableActivity() {
    let send: ((event: MessageEvent) => void) | null = null;
    vi.stubGlobal(
      "EventSource",
      class {
        set onmessage(handler: (event: MessageEvent) => void) {
          send = handler;
        }
        close() {}
      },
    );
    return (event: object) => act(() => send?.(new MessageEvent("message", { data: JSON.stringify(event) })));
  }

  it.each(["finished", "failed"])("asks to sign in again once the run has %s", async (type) => {
    const emit = controllableActivity();
    let expired = false;
    const { user } = await renderApp({
      ...baseRoutes,
      "GET /api/me": () => fakeMe(expired),
      "GET /api/media-sources": () => [source(expired)],
      "GET /api/media-sources/1/libraries": [],
      "GET /api/plex/servers": [],
      "GET /api/sync/plan": plan(),
    });
    await screen.findByText("Succeeded");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();

    expired = true;
    emit({ type, at: "2026-01-01T10:00:00Z" });

    expect(await screen.findByRole("alert")).toHaveTextContent("Plex rejected your sign-in");
    await user.click(screen.getByRole("link", { name: "Manage servers" }));
    expect(await screen.findByText("Needs sign-in")).toBeVisible();
  });
});

describe("overview media sources", () => {
  it("labels each with its kind, and shows no Plex status without a Plex Account", async () => {
    await renderApp({
      ...baseRoutes,
      "GET /api/me": { displayName: "Reid", version: "1.2.3" },
      "GET /api/media-sources": [{ id: 2, url: "http://den:8096", kind: "jellyfin", needsSignIn: false }],
      "GET /api/sync/plan": { status: 404 },
    });

    const row = within((await screen.findByText("http://den:8096")).closest("li")!);
    expect(row.getByText("Jellyfin")).toBeVisible();
    expect(screen.queryByRole("img", { name: "Connected" })).not.toBeInTheDocument();
  });
});

describe("overview with a Plex Account that needs sign-in", () => {
  const attic = { id: 1, url: "http://attic:32400", kind: "plex", needsSignIn: true };
  const den = { id: 2, url: "http://den:8096", kind: "jellyfin", needsSignIn: false };
  const expired = { ...baseRoutes, "GET /api/me": fakeMe(true), "GET /api/sync/plan": { status: 404 } };

  it("says nothing about it when every Media Source is Jellyfin", async () => {
    await renderApp({ ...expired, "GET /api/media-sources": [den] });

    await screen.findByText(den.url);
    expect(screen.queryByText(/Plex rejected/)).not.toBeInTheDocument();
    expect(screen.queryByRole("img", { name: "Needs sign-in" })).not.toBeInTheDocument();
  });

  it("still warns when a Plex server sits beside a Jellyfin one", async () => {
    await renderApp({ ...expired, "GET /api/media-sources": [attic, den] });

    expect(await screen.findByText(/Plex rejected your sign-in/)).toBeInTheDocument();
    expect(screen.getByRole("img", { name: "Needs sign-in" })).toBeInTheDocument();
  });
});
