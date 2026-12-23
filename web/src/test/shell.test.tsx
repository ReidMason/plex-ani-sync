import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { renderApp } from "@/test/renderApp";

describe("shell", () => {
  it("renders the navigation before the account has loaded", async () => {
    await renderApp({ "GET /api/me": () => new Promise(() => {}) });

    expect(await screen.findByRole("link", { name: "Settings" })).toBeInTheDocument();
  });

  it("keeps block placeholders out of paragraphs while the account loads", async () => {
    await renderApp({ "GET /api/me": () => new Promise(() => {}) });
    await screen.findByRole("link", { name: "Settings" });

    expect(document.querySelectorAll("p div")).toHaveLength(0);
  });

  it("keeps block placeholders out of paragraphs while settings load", async () => {
    await renderApp({ "GET /api/schedule": () => new Promise(() => {}) }, "/settings");
    await screen.findByRole("status", { name: "Loading schedule" });

    expect(document.querySelectorAll("p div")).toHaveLength(0);
  });

  it("links to in-app pages from the overview with real hrefs", async () => {
    await renderApp({ "GET /api/sync/activity": [], "GET /api/audit-records": [], "GET /api/sync/plan": { status: 404 }, "GET /api/schedule": { enabled: false, mode: "daily", timezone: "UTC" } });

    expect(await screen.findByRole("link", { name: "View audit log" })).toHaveAttribute("href", "/audit");
    expect(screen.getByRole("link", { name: "Manage servers" })).toHaveAttribute("href", "/media-sources");
  });
});
