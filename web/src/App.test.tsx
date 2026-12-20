import { screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { fakeMe } from "@/test/fakeApi";
import { renderApp } from "@/test/renderApp";

describe("app shell", () => {
  it("shows the main navigation links", async () => {
    await renderApp();

    const nav = await screen.findByRole("navigation", { name: "Main" });

    for (const name of ["Overview", "Sync", "Mappings", "Audit log", "Media sources", "Settings"]) {
      expect(await within(nav).findByRole("link", { name })).toBeInTheDocument();
    }
  });

  it("highlights only the current page in the navigation", async () => {
    await renderApp({}, "/sync");

    const nav = await screen.findByRole("navigation", { name: "Main" });

    expect(within(nav).getByRole("link", { name: "Sync" })).toHaveAttribute("aria-current", "page");
    expect(within(nav).getByRole("link", { name: "Overview" })).not.toHaveAttribute("aria-current");
  });

  it("shows the display name and version in the footer", async () => {
    await renderApp();

    expect(await screen.findByText("Reid")).toBeInTheDocument();
    expect(screen.getByText("1.2.3")).toBeInTheDocument();
  });

  it("signs out and returns to the login page", async () => {
    const assign = vi.fn();
    vi.stubGlobal("location", { ...window.location, assign });
    const { api, user } = await renderApp({ "POST /auth/logout": {} });

    await user.click(await screen.findByRole("button", { name: "Sign out" }));

    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith("/auth/login"));
    expect(api.requestsTo("POST", "/auth/logout")).toHaveLength(1);
  });
});

describe("media sources", () => {
  it("says so when there are no media sources", async () => {
    await renderApp({ "GET /api/media-sources": [] }, "/media-sources");

    expect(await screen.findByText("No media sources yet.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Remove" })).not.toBeInTheDocument();
  });

  it("lists each source with a connection status", async () => {
    await renderApp(
      {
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

  it("marks each source as needing sign-in when Plex rejected the sign-in", async () => {
    await renderApp({ "GET /api/me": fakeMe(true), "GET /api/media-sources/1/libraries": [] }, "/media-sources");

    const item = (await screen.findByText("http://plex.local:32400")).closest("li")!;
    expect(within(item).getByRole("img", { name: "Needs sign-in" })).toBeInTheDocument();
    expect(within(item).queryByRole("img", { name: "Connected" })).not.toBeInTheDocument();
  });

  it("reports a failed re-sign-in in the banner without a nested alert", async () => {
    const { user } = await renderApp({
      "GET /api/me": fakeMe(true),
      "GET /api/media-sources/1/libraries": [],
      "POST /api/plex/pins": { status: 500 },
    });

    await user.click(await screen.findByRole("button", { name: "Sign in to Plex" }));

    const alerts = await screen.findAllByRole("alert");
    expect(alerts).toHaveLength(1);
    expect(alerts[0]).toHaveTextContent("Plex sign-in failed, try again");
  });
});
