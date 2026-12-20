import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { renderApp } from "@/test/renderApp";

const source = { id: 1, url: "http://plex.local:32400", kind: "plex" };
const me = (needsReSignIn: boolean) => ({ displayName: "Reid", version: "1.2.3", plex: { username: "reid", needsReSignIn } });

describe("notices and errors", () => {
  it("shows the AniList setup notice when authorisation is unavailable", async () => {
    await renderApp({
      "GET /api/me": me(false),
      "GET /api/media-sources": [source],
      "GET /api/trackers/anilist": { authorisationAvailable: false },
      "GET /api/sync/activity": [],
    });

    expect(await screen.findByText(/AniList authorisation isn't set up/)).toBeInTheDocument();
  });

  it("shows the re-sign-in banner when Plex rejected the sign-in", async () => {
    await renderApp({ "GET /api/me": me(true), "GET /api/media-sources": [source] });

    expect(await screen.findByRole("alert")).toHaveTextContent("Plex rejected your sign-in");
    expect(screen.getByRole("button", { name: /sign in/i })).toBeInTheDocument();
  });

  it("does not show the banner when the sign-in is fine", async () => {
    await renderApp({ "GET /api/me": me(false), "GET /api/media-sources": [source] });

    await screen.findByRole("navigation", { name: "Main" });
    expect(screen.queryByText(/Plex rejected/)).not.toBeInTheDocument();
  });

  it("shows an alert when a page fails to load", async () => {
    await renderApp({ "GET /api/me": me(false), "GET /api/media-sources": [source], "GET /api/audit-records": { status: 500 } }, "/audit");

    expect(await screen.findByRole("alert")).toHaveTextContent("Could not load the audit log");
  });
});
