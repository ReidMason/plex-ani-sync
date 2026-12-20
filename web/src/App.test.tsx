import { screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { renderApp } from "@/test/renderApp";

describe("app shell", () => {
  it("shows the main navigation links", async () => {
    await renderApp({
      "GET /api/me": { displayName: "Reid", version: "1.2.3", plex: { username: "reid", needsReSignIn: false } },
      "GET /api/media-sources": [{ id: 1, url: "http://plex.local:32400", kind: "plex" }],
    });

    const nav = await screen.findByRole("navigation", { name: "Main" });

    for (const name of ["Overview", "Sync", "Mappings", "Audit log", "Media sources", "Settings"]) {
      expect(await within(nav).findByRole("link", { name })).toBeInTheDocument();
    }
  });

  const routes = {
    "GET /api/me": { displayName: "Reid", version: "1.2.3", plex: { username: "reid", needsReSignIn: false } },
    "GET /api/media-sources": [{ id: 1, url: "http://plex.local:32400", kind: "plex" }],
    "GET /api/settings": {},
  };

  it("highlights only the current page in the navigation", async () => {
    await renderApp(routes, "/sync");

    const nav = await screen.findByRole("navigation", { name: "Main" });

    expect(within(nav).getByRole("link", { name: "Sync" })).toHaveAttribute("aria-current", "page");
    expect(within(nav).getByRole("link", { name: "Overview" })).not.toHaveAttribute("aria-current");
  });

  it("shows the display name and version in the footer", async () => {
    await renderApp(routes);

    expect(await screen.findByText("Reid")).toBeInTheDocument();
    expect(screen.getByText("1.2.3")).toBeInTheDocument();
  });

  it("signs out and returns to the login page", async () => {
    const assign = vi.fn();
    vi.stubGlobal("location", { ...window.location, assign });
    const { api, user } = await renderApp({ ...routes, "POST /auth/logout": {} });

    await user.click(await screen.findByRole("button", { name: "Sign out" }));

    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith("/auth/login"));
    expect(api.requests.some((r) => r.method === "POST" && new URL(r.url).pathname === "/auth/logout")).toBe(true);
  });
});

describe("media sources", () => {
  const me = { displayName: "Reid", version: "1.2.3", plex: { username: "reid", needsReSignIn: false } };

  it("says so when there are no media sources", async () => {
    await renderApp({ "GET /api/me": me, "GET /api/media-sources": [] }, "/media-sources");

    expect(await screen.findByText("No media sources yet.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Remove" })).not.toBeInTheDocument();
  });

  it("lists each source with a connection status", async () => {
    await renderApp(
      {
        "GET /api/me": me,
        "GET /api/media-sources": [
          { id: 1, url: "http://plex.local:32400", kind: "plex" },
          { id: 2, url: "http://plex.other:32400", kind: "plex" },
        ],
        "GET /api/media-sources/1/libraries": [],
        "GET /api/media-sources/2/libraries": [],
      },
      "/media-sources",
    );

    await screen.findByText("http://plex.local:32400");
    const items = [
      (await screen.findByText("http://plex.local:32400")).closest("li")!,
      (await screen.findByText("http://plex.other:32400")).closest("li")!,
    ];
    expect(within(items[0]).getByText("http://plex.local:32400")).toBeInTheDocument();
    expect(within(items[0]).getByRole("img", { name: "Connected" })).toBeInTheDocument();
    expect(within(items[1]).getByText("http://plex.other:32400")).toBeInTheDocument();
  });
});
