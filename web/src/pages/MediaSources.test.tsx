import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { fakeMe } from "@/test/fakeApi";
import { renderApp } from "@/test/renderApp";

const source = (id: number, url: string, needsSignIn: boolean) => ({ id, url, kind: "plex", needsSignIn });

const routes = {
  "GET /api/plex/servers": [],
  "GET /api/media-sources/1/libraries": [],
  "GET /api/media-sources/2/libraries": [],
};

const rowOf = async (url: string) => within((await screen.findByText(url)).closest("li")!);

describe("media source status", () => {
  it("says which Media Sources need sign-in", async () => {
    await renderApp(
      { ...routes, "GET /api/media-sources": [source(1, "http://attic:32400", true), source(2, "http://cabin:32400", false)] },
      "/media-sources",
    );

    const attic = await rowOf("http://attic:32400");
    const cabin = await rowOf("http://cabin:32400");
    expect(attic.getByText("Needs sign-in")).toBeVisible();
    expect(cabin.queryByText("Needs sign-in")).not.toBeInTheDocument();
    expect(cabin.getByRole("img", { name: "Connected" })).toBeInTheDocument();
  });

  it("clears the status and keeps the Media Sources once signed in to Plex again", async () => {
    vi.stubGlobal("open", vi.fn(() => null));
    let linked = false;
    const { user } = await renderApp(
      {
        ...routes,
        "GET /api/me": () => fakeMe(!linked),
        "GET /api/media-sources": () => [source(1, "http://attic:32400", !linked)],
        "GET /api/media-sources/1/libraries": () =>
          linked ? [{ key: "2", title: "Anime", selected: true }] : { status: 403, body: { error: "no_access" } },
        "POST /api/plex/pins": { id: 1, code: "abc", authUrl: "http://plex.test/auth" },
        "POST /api/plex/pins/1/poll": () => {
          linked = true;
          return { body: { status: "linked" }, status: 200 };
        },
      },
      "/media-sources",
    );
    expect((await rowOf("http://attic:32400")).getByText("Needs sign-in")).toBeVisible();

    await user.click(screen.getByRole("button", { name: "Sign in to Plex" }));

    await waitFor(() => expect(screen.queryByText("Needs sign-in")).not.toBeInTheDocument(), { timeout: 4000 });
    const attic = await rowOf("http://attic:32400");
    expect(attic.getByRole("img", { name: "Connected" })).toBeInTheDocument();
    expect(await attic.findByRole("checkbox", { name: "Anime" })).toBeChecked();
  });
});
