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

describe("choosing Anime Libraries", () => {
  const den = { id: 2, url: "http://den:8096", kind: "jellyfin", needsSignIn: false };

  it("works for a Jellyfin server beside a Plex one", async () => {
    let selected: string[] = [];
    const { api, user } = await renderApp(
      {
        ...routes,
        "GET /api/media-sources": [source(1, "http://attic:32400", false), den],
        "GET /api/media-sources/1/libraries": [{ key: "2", title: "Anime", selected: true }],
        "GET /api/media-sources/2/libraries": () => [
          { key: "a", title: "Anime", selected: selected.includes("a") },
          { key: "b", title: "Shows", selected: selected.includes("b") },
        ],
        "PUT /api/media-sources/2/anime-libraries": async (request: Request) => {
          selected = (await request.clone().json()).keys;
          return null;
        },
      },
      "/media-sources",
    );
    const row = await rowOf(den.url);

    await user.click(await row.findByRole("checkbox", { name: "Anime" }));

    await waitFor(() => expect(api.requestsTo("GET", "/api/media-sources/2/libraries")).toHaveLength(2));
    expect(row.getByRole("checkbox", { name: "Anime" })).toBeChecked();
    expect(row.getByRole("checkbox", { name: "Shows" })).not.toBeChecked();
    expect(await api.requestsTo("PUT", "/api/media-sources/2/anime-libraries")[0].json()).toEqual({ keys: ["a"] });
  });

  it("says when a Jellyfin server has no Libraries of shows", async () => {
    await renderApp({ ...routes, "GET /api/media-sources": [den] }, "/media-sources");

    expect(await (await rowOf(den.url)).findByText("No show libraries on this server.")).toBeVisible();
  });
});

describe("adding a Jellyfin server", () => {
  const jellyfin = { id: 2, url: "http://den:8096/jellyfin", kind: "jellyfin", needsSignIn: false };

  const fillIn = async (user: Awaited<ReturnType<typeof renderApp>>["user"]) => {
    await user.click(await screen.findByRole("radio", { name: "Jellyfin" }));
    await user.type(screen.getByLabelText("Jellyfin server address"), "den:8096/jellyfin");
    await user.type(screen.getByLabelText("Username"), "reid");
    await user.type(screen.getByLabelText("Password"), "hunter2");
    await user.click(screen.getByRole("button", { name: "Add server" }));
  };

  it("lists it as Jellyfin beside a Plex server and forgets the password", async () => {
    let added = false;
    const { api, user } = await renderApp(
      {
        ...routes,
        "GET /api/media-sources": () => (added ? [source(1, "http://attic:32400", false), jellyfin] : [source(1, "http://attic:32400", false)]),
        "POST /api/media-sources/jellyfin": () => {
          added = true;
          return { status: 201, body: jellyfin };
        },
      },
      "/media-sources",
    );

    await fillIn(user);

    expect((await rowOf("http://den:8096/jellyfin")).getByText("Jellyfin")).toBeVisible();
    expect((await rowOf("http://attic:32400")).getByText("Plex")).toBeVisible();
    expect(await api.requestsTo("POST", "/api/media-sources/jellyfin")[0].json()).toEqual({
      url: "den:8096/jellyfin",
      username: "reid",
      password: "hunter2",
    });
    expect(screen.getByLabelText("Password")).toHaveValue("");
  });

  it.each([
    [400, "invalid_url", "Enter an http or https address, such as 192.168.1.5:8096"],
    [502, "unreachable", "Could not reach that server. Check the address and that Jellyfin is running"],
    [422, "not_jellyfin_server", "That address answered, but not as a Jellyfin server. If it redirects, enter the address it leads to"],
    [422, "jellyfin_too_old", "That server is older than Jellyfin 12.0. Upgrade it, then try again"],
    [422, "jellyfin_setup_unfinished", "That Jellyfin server hasn't been set up yet. Finish its setup, then try again"],
    [403, "wrong_credentials", "Jellyfin rejected that username or password"],
    [403, "no_access", "Jellyfin refused that user. Check the user is enabled and allowed to connect from here"],
    [409, "already_added", "That server is already added"],
  ])("explains a %i %s", async (status, error, message) => {
    const { user } = await renderApp(
      {
        ...routes,
        "GET /api/media-sources": [source(1, "http://attic:32400", false)],
        "POST /api/media-sources/jellyfin": { status, body: { error } },
      },
      "/media-sources",
    );

    await fillIn(user);

    expect(await screen.findByRole("alert")).toHaveTextContent(message);
    expect(screen.getByLabelText("Jellyfin server address")).toHaveValue("den:8096/jellyfin");
  });

  it("is offered first without a Plex Account, and removes the server again", async () => {
    let sources = [jellyfin];
    const { user } = await renderApp(
      {
        "GET /api/me": { displayName: "Reid", version: "1.2.3" },
        "GET /api/media-sources": () => sources,
        "GET /api/media-sources/2/libraries": [],
        "DELETE /api/media-sources/2": () => {
          sources = [];
          return null;
        },
      },
      "/media-sources",
    );
    expect(await screen.findByLabelText("Jellyfin server address")).toBeVisible();

    await user.click((await rowOf("http://den:8096/jellyfin")).getByRole("button", { name: "Remove" }));

    await waitFor(() => expect(screen.queryByText("http://den:8096/jellyfin")).not.toBeInTheDocument());
  });
});
