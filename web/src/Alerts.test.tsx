import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { fakeMe } from "@/test/fakeApi";
import { renderApp } from "@/test/renderApp";

describe("notices and errors", () => {
  it("shows the AniList setup notice when authorisation is unavailable", async () => {
    await renderApp({
      "GET /api/trackers/anilist": { authorisationAvailable: false },
      "GET /api/sync/activity": [],
    });

    expect(await screen.findByText(/AniList authorisation isn't set up/)).toBeInTheDocument();
  });

  it("shows the re-sign-in banner when Plex rejected the sign-in", async () => {
    await renderApp({ "GET /api/me": fakeMe(true) });

    expect(await screen.findByRole("alert")).toHaveTextContent("Plex rejected your sign-in");
    expect(screen.getByRole("button", { name: /sign in/i })).toBeInTheDocument();
  });

  it("does not show the banner when the sign-in is fine", async () => {
    await renderApp();

    await screen.findByRole("navigation", { name: "Main" });
    expect(screen.queryByText(/Plex rejected/)).not.toBeInTheDocument();
  });

  it("shows an alert when a page fails to load", async () => {
    await renderApp({ "GET /api/audit-records": { status: 500 } }, "/audit");

    expect(await screen.findByRole("alert")).toHaveTextContent("Could not load the audit log");
  });
});
