import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { renderApp } from "@/test/renderApp";

const record = (id: number, title: string, createdAt: string, outcome: string, progress: number) => ({
  id,
  anilistId: id,
  title,
  trigger: "manual",
  createdAt,
  before: { status: "CURRENT", progress: 1 },
  after: { status: "CURRENT", progress },
  outcome,
});

const records = [
  record(1, "Bleach", "2025-03-02T10:00:00Z", "failed", 5),
  record(2, "Akira", "2025-03-03T10:00:00Z", "succeeded", 2),
  record(3, "Cowboy Bebop", "2025-03-01T10:00:00Z", "not_attempted", 9),
];

const shownTitles = () =>
  screen
    .getAllByRole("row")
    .slice(1)
    .map((row) => within(row).getAllByRole("cell")[1].textContent?.replace(/ · .*/, ""));

describe("audit log", () => {
  it("shows each record as a table row with its outcome", async () => {
    await renderApp({ "GET /api/audit-records": records }, "/audit");

    const row = (await screen.findByText("Bleach")).closest("tr")!;
    expect(within(row).getByText("Progress 1 → 5")).toBeInTheDocument();
    expect(within(row).getByText("Failed")).toBeInTheDocument();
    expect(within(screen.getByText("Akira").closest("tr")!).getByText("Succeeded")).toBeInTheDocument();
    expect(within(screen.getByText("Cowboy Bebop").closest("tr")!).getByText("Not attempted")).toBeInTheDocument();
  });

  it("shows the absolute time in a tooltip on the relative time", async () => {
    const { user } = await renderApp({ "GET /api/audit-records": records }, "/audit");

    const row = (await screen.findByText("Bleach")).closest("tr")!;
    const time = row.querySelector("time")!;
    expect(time).toHaveAttribute("datetime", "2025-03-02T10:00:00Z");
    await user.hover(time);

    expect((await screen.findAllByText(new Date("2025-03-02T10:00:00Z").toLocaleString())).length).toBeGreaterThan(0);
  });

  it("marks failed outcomes with a destructive badge", async () => {
    await renderApp({ "GET /api/audit-records": records }, "/audit");

    const failed = await screen.findByText("Failed");
    const succeeded = screen.getByText("Succeeded");
    expect(failed.className).not.toBe(succeeded.className);
    expect(failed.className).toContain("destructive");
  });

  it.each([
    ["Show", ["Akira", "Bleach", "Cowboy Bebop"], ["Cowboy Bebop", "Bleach", "Akira"]],
    ["When", ["Cowboy Bebop", "Bleach", "Akira"], ["Akira", "Bleach", "Cowboy Bebop"]],
    ["Change", ["Akira", "Bleach", "Cowboy Bebop"], ["Cowboy Bebop", "Bleach", "Akira"]],
    ["Outcome", ["Bleach", "Cowboy Bebop", "Akira"], ["Akira", "Cowboy Bebop", "Bleach"]],
  ])("sorts by %s", async (column, ascending, descending) => {
    const { user } = await renderApp({ "GET /api/audit-records": records }, "/audit");
    await screen.findByText("Bleach");

    await user.click(screen.getByRole("button", { name: column }));
    expect(shownTitles()).toEqual(ascending);
    expect(screen.getByRole("columnheader", { name: column })).toHaveAttribute("aria-sort", "ascending");

    await user.click(screen.getByRole("button", { name: column }));
    expect(shownTitles()).toEqual(descending);
    expect(screen.getByRole("columnheader", { name: column })).toHaveAttribute("aria-sort", "descending");
  });

  it("shows an empty state when nothing has been synced", async () => {
    await renderApp({ "GET /api/audit-records": [] }, "/audit");

    expect(await screen.findByText("Nothing has been synced yet.")).toBeInTheDocument();
  });
});
