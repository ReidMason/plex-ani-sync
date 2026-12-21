import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { renderApp } from "@/test/renderApp";

describe("shell", () => {
  it("shows a spinner while loading", async () => {
    await renderApp({ "GET /api/me": () => new Promise(() => {}) });

    expect(await screen.findByRole("status", { name: "Loading" })).toBeInTheDocument();
  });

  it("links to in-app pages from the overview with real hrefs", async () => {
    await renderApp({ "GET /api/sync/activity": [], "GET /api/audit-records": [], "GET /api/sync/plan": { status: 404 }, "GET /api/schedule": { enabled: false, mode: "daily", timezone: "UTC" } });

    expect(await screen.findByRole("link", { name: "View audit log" })).toHaveAttribute("href", "/audit");
    expect(screen.getByRole("link", { name: "Manage servers" })).toHaveAttribute("href", "/media-sources");
  });
});
