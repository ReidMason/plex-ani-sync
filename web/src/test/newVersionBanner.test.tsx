import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { fakeMe } from "@/test/fakeApi";
import { renderApp } from "@/test/renderApp";

describe("new version banner", () => {
  it("offers a reload when the server runs a different version than the loaded bundle", async () => {
    await renderApp({ "GET /api/me": { ...fakeMe(), version: "v9.9.9" } });

    expect(await screen.findByText("A new version is available.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Reload" })).toBeInTheDocument();
  });

  it("stays hidden when the server matches the loaded bundle", async () => {
    await renderApp({ "GET /api/me": { ...fakeMe(), version: "dev" } });

    await screen.findByRole("navigation", { name: "Main" });
    expect(screen.queryByText("A new version is available.")).not.toBeInTheDocument();
  });
});
