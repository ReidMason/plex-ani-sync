import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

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
});
