import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { renderApp } from "@/test/renderApp";

const routes = (enabled: boolean) => ({
  "GET /api/trackers/anilist": { username: "reid", authorised: true, authorisationAvailable: true, previousUsername: null },
  "GET /api/schedule": { enabled, mode: "dry_run", timezone: "UTC" },
  "PUT /api/schedule": { status: 204 },
  "GET /api/media-sources/1/libraries": [],
});

describe("scheduled sync", () => {
  it("disables the mode selector while scheduled sync is off", async () => {
    await renderApp(routes(false), "/settings");

    expect(await screen.findByRole("radio", { name: "Apply" })).toBeDisabled();
  });

  it("enables the mode selector once scheduled sync is on, and keeps the toggle usable while saving", async () => {
    await renderApp(routes(true), "/settings");

    const apply = await screen.findByRole("radio", { name: "Apply" });
    expect(apply).toBeEnabled();
    await userEvent.click(apply);
    expect(screen.getByRole("switch", { name: "Enable scheduled sync" })).toBeEnabled();
  });
});
