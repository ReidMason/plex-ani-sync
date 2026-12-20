import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { renderApp } from "@/test/renderApp";

const routes = {
  "GET /api/me": { displayName: "Reid", version: "1.2.3", plex: { username: "reid", needsReSignIn: false } },
  "GET /api/media-sources": [{ id: 1, url: "http://plex.local:32400", kind: "plex" }],
};

const pages = [
  { path: "/", title: "Overview", description: "Where your watch history comes from." },
  { path: "/sync", title: "Sync", description: "Build a plan of what would change on AniList, then choose which changes to sync." },
  { path: "/mappings", title: "Mappings", description: "Shows in your anime libraries and how they map to AniList." },
  { path: "/audit", title: "Audit log", description: "Every change written, or attempted, on your AniList list." },
  { path: "/media-sources", title: "Media sources", description: "Servers your watch history is read from." },
  { path: "/settings", title: "Settings", description: "Where your watch progress is tracked, and how often it syncs." },
];

describe("page headers", () => {
  it.each(pages)("$title page shows its title and description", async ({ path, title, description }) => {
    await renderApp(routes, path);

    expect(await screen.findByRole("heading", { level: 1, name: title })).toBeInTheDocument();
    expect(screen.getByText(description)).toBeInTheDocument();
  });

  it("settings groups options under section headings", async () => {
    await renderApp(routes, "/settings");

    for (const name of ["AniList account", "Scheduled sync", "Danger zone"]) {
      expect(await screen.findByRole("heading", { level: 2, name })).toBeInTheDocument();
    }
  });
});
