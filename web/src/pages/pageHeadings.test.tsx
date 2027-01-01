import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { renderApp } from "@/test/renderApp";

const pages = [
  {
    path: "/",
    title: "Overview",
    description: "Sync status, recent changes and connected media servers.",
  },
  {
    path: "/sync",
    title: "Sync",
    description: "Build a plan of what would change on AniList, then choose which changes to sync.",
  },
  {
    path: "/mirror",
    title: "Mirror",
    description: "Mark episodes watched or unwatched on one media source the same on the others.",
  },
  {
    path: "/backups",
    title: "Backups",
    description: "Copies of what you've watched and of your AniList list, kept in case either is lost.",
  },
  {
    path: "/mappings",
    title: "Mappings",
    description: "Shows in your anime libraries and how they map to AniList.",
  },
  {
    path: "/audit",
    title: "Audit log",
    description: "Every change written, or attempted, on your AniList list and media servers.",
  },
  {
    path: "/media-sources",
    title: "Media sources",
    description: "Servers your watch history is read from.",
  },
  {
    path: "/settings",
    title: "Settings",
    description: "Where your watch progress is tracked, and how often it syncs.",
  },
];

describe("page headers", () => {
  it.each(pages)("$title page shows its title and description", async ({ path, title, description }) => {
    await renderApp({}, path);

    expect(await screen.findByRole("heading", { level: 1, name: title })).toBeInTheDocument();
    expect(screen.getByText(description)).toBeInTheDocument();
  });

  it("settings shows each section as a card with its heading", async () => {
    await renderApp({}, "/settings");

    for (const name of ["AniList account", "Scheduled sync", "Danger zone"]) {
      const heading = await screen.findByRole("heading", { level: 2, name });
      expect(heading.closest('[data-slot="card"]')).not.toBeNull();
    }
  });
});
