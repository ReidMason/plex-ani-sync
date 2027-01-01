import { cleanup, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { fakeMe } from "@/test/fakeApi";
import { renderApp } from "@/test/renderApp";

const source = (id: number, url: string, needsSignIn: boolean) => ({ id, url, kind: "plex", needsSignIn, mirrorDirection: "off" });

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
    expect(cabin.getByText("Connected")).toBeInTheDocument();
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
    expect(attic.getByText("Connected")).toBeInTheDocument();
    expect(await attic.findByRole("button", { name: "Anime" })).toHaveAttribute("aria-pressed", "true");
  });
});

describe("choosing Anime Libraries", () => {
  const den = { id: 2, url: "http://den:8096", kind: "jellyfin", needsSignIn: false, mirrorDirection: "off" };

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

    await user.click(await row.findByRole("button", { name: "Anime" }));

    await waitFor(() => expect(api.requestsTo("GET", "/api/media-sources/2/libraries")).toHaveLength(2));
    expect(row.getByRole("button", { name: "Anime" })).toHaveAttribute("aria-pressed", "true");
    expect(row.getByRole("button", { name: "Shows" })).toHaveAttribute("aria-pressed", "false");
    expect(await api.requestsTo("PUT", "/api/media-sources/2/anime-libraries")[0].json()).toEqual({ keys: ["a"] });
  });

  it("warns about a chosen Library that is gone until it is deselected", async () => {
    let selected = ["a", "b"];
    const { api, user } = await renderApp(
      {
        ...routes,
        "GET /api/media-sources": [den],
        "GET /api/media-sources/2/libraries": () => [
          { key: "b", title: "Shows", selected: true, missing: false },
          ...(selected.includes("a") ? [{ key: "a", title: "Anime", selected: true, missing: true }] : []),
        ],
        "PUT /api/media-sources/2/anime-libraries": async (request: Request) => {
          selected = (await request.clone().json()).keys;
          return null;
        },
      },
      "/media-sources",
    );
    const row = await rowOf(den.url);
    expect(await row.findByText(/Anime is no longer on the server/)).toBeVisible();

    await user.click(row.getByRole("button", { name: "Anime" }));

    await waitFor(() => expect(row.queryByRole("button", { name: "Anime" })).not.toBeInTheDocument());
    expect(row.queryByText(/Anime is no longer on the server/)).not.toBeInTheDocument();
    expect(row.getByRole("button", { name: "Shows" })).toHaveAttribute("aria-pressed", "true");
    expect(await api.requestsTo("PUT", "/api/media-sources/2/anime-libraries")[0].json()).toEqual({ keys: ["b"] });
  });

  it("says when a Jellyfin server has no Libraries of shows", async () => {
    await renderApp({ ...routes, "GET /api/media-sources": [den] }, "/media-sources");

    expect(await (await rowOf(den.url)).findByText("No show libraries on this server.")).toBeVisible();
  });
});

describe("choosing how Media Sources take part in Mirror", () => {
  const attic = { ...source(1, "http://attic:32400", false), mirrorDirection: "both_ways" };
  const den = { id: 2, url: "http://den:8096", kind: "jellyfin", needsSignIn: true, mirrorDirection: "off" };
  const mirrorChoices = async (url: string) => within((await rowOf(url)).getByRole("radiogroup", { name: "Mirror" }));
  const choice = async (url: string, name: string) => (await mirrorChoices(url)).getByRole("radio", { name });

  it("has one choice of four for each server, each explained", async () => {
    await renderApp({ ...routes, "GET /api/media-sources": [attic, den] }, "/media-sources");

    for (const { url } of [attic, den]) {
      expect((await mirrorChoices(url)).getAllByRole("radio")).toHaveLength(4);
      expect(await choice(url, "Off")).toHaveAccessibleDescription(/doesn't read or change this server/);
      expect(await choice(url, "Both ways")).toHaveAccessibleDescription(/and the other way round/);
      expect(await choice(url, "Copy from only")).toHaveAccessibleDescription(/never changes this one/);
      expect(await choice(url, "Copy to only")).toHaveAccessibleDescription(/only here stays here/);
    }
    expect(await choice(attic.url, "Both ways")).toBeChecked();
    expect(await choice(den.url, "Off")).toBeChecked();
  });

  it.each([
    ["Both ways", "both_ways"],
    ["Copy from only", "copy_from"],
    ["Copy to only", "copy_to"],
  ])("remembers %s and can go back to Off", async (label, direction) => {
    let saved = "off";
    const { api, user } = await renderApp(
      {
        ...routes,
        "GET /api/media-sources": () => [attic, { ...den, mirrorDirection: saved }],
        "PUT /api/media-sources/2/mirror": async (request: Request) => {
          saved = (await request.clone().json()).direction;
          return null;
        },
      },
      "/media-sources",
    );
    await choice(den.url, label);
    const listed = api.requestsTo("GET", "/api/media-sources").length;

    await user.click(await choice(den.url, label));

    await waitFor(() => expect(api.requestsTo("GET", "/api/media-sources").length).toBeGreaterThan(listed));
    expect(await choice(den.url, label)).toBeChecked();
    expect(await choice(attic.url, "Both ways")).toBeChecked();
    expect(await api.requestsTo("PUT", "/api/media-sources/2/mirror")[0].json()).toEqual({ direction });

    await user.click(await choice(den.url, "Off"));

    await waitFor(() => expect(saved).toBe("off"));
    expect(await choice(den.url, "Off")).toBeChecked();
  });

  it("saves quick changes one at a time, so the last one is kept", async () => {
    const answers: (() => void)[] = [];
    let saved = "off";
    const { api, user } = await renderApp(
      {
        ...routes,
        "GET /api/media-sources": () => [attic, { ...den, mirrorDirection: saved }],
        "PUT /api/media-sources/2/mirror": async (request: Request) => {
          const { direction } = await request.clone().json();
          await new Promise<void>((resolve) => answers.push(resolve));
          saved = direction;
          return null;
        },
      },
      "/media-sources",
    );

    await user.click(await choice(den.url, "Both ways"));
    await user.click(await choice(den.url, "Copy from only"));

    await waitFor(() => expect(answers).toHaveLength(1));
    expect(api.requestsTo("PUT", "/api/media-sources/2/mirror")).toHaveLength(1);
    answers[0]();
    await waitFor(() => expect(answers).toHaveLength(2));
    expect(await choice(den.url, "Copy from only")).toBeChecked();
    answers[1]();
    await waitFor(() => expect(saved).toBe("copy_from"));
    expect(await choice(den.url, "Copy from only")).toBeChecked();
  });

  it.each(["both_ways", "copy_from", "copy_to", "off"])("offers the libraries to mirror unless it is off, with %s", async (mirrorDirection) => {
    await renderApp(
      {
        ...routes,
        "GET /api/media-sources": [{ ...attic, mirrorDirection }],
        "GET /api/media-sources/1/libraries": [{ key: "a", title: "Anime", selected: true, mirrored: true, missing: false }],
      },
      "/media-sources",
    );
    const row = await rowOf(attic.url);
    await row.findByRole("group", { name: /to sync to AniList/ });

    const toMirror = row.queryByRole("group", { name: "Libraries to mirror" });
    if (mirrorDirection === "off") expect(toMirror).not.toBeInTheDocument();
    else expect(within(toMirror!).getByRole("button", { name: "Anime" })).toHaveAttribute("aria-pressed", "true");
  });

  it("chooses the libraries to mirror apart from those to sync", async () => {
    let mirrored: string[] = [];
    const { api, user } = await renderApp(
      {
        ...routes,
        "GET /api/media-sources": [attic, { ...den, needsSignIn: false }],
        "GET /api/media-sources/1/libraries": () => [
          { key: "a", title: "Anime", selected: true, mirrored: mirrored.includes("a"), missing: false },
          { key: "b", title: "Drama", selected: false, mirrored: mirrored.includes("b"), missing: false },
        ],
        "GET /api/media-sources/2/libraries": [{ key: "c", title: "Shows", selected: false, mirrored: false, missing: false }],
        "PUT /api/media-sources/1/mirror-libraries": async (request: Request) => {
          mirrored = (await request.clone().json()).keys;
          return null;
        },
      },
      "/media-sources",
    );
    const row = await rowOf(attic.url);
    const toMirror = within(await row.findByRole("group", { name: "Libraries to mirror" }));
    expect(toMirror.getByText(/Nothing is mirrored on this server/)).toBeVisible();

    await user.click(toMirror.getByRole("button", { name: "Drama" }));

    await waitFor(() => expect(api.requestsTo("GET", "/api/media-sources/1/libraries")).toHaveLength(2));
    expect(await api.requestsTo("PUT", "/api/media-sources/1/mirror-libraries")[0].json()).toEqual({ keys: ["b"] });
    expect(toMirror.getByRole("button", { name: "Drama" })).toHaveAttribute("aria-pressed", "true");
    expect(toMirror.getByRole("button", { name: "Anime" })).toHaveAttribute("aria-pressed", "false");
    const toSync = within(row.getByRole("group", { name: /to sync to AniList/ }));
    expect(toSync.getByRole("button", { name: "Anime" })).toHaveAttribute("aria-pressed", "true");
    expect(toSync.getByRole("button", { name: "Drama" })).toHaveAttribute("aria-pressed", "false");
    const leftOut = await rowOf(den.url);
    expect(await leftOut.findByRole("button", { name: "Shows" })).toBeVisible();
    expect(leftOut.queryByRole("group", { name: "Libraries to mirror" })).not.toBeInTheDocument();
  });

  it("warns by each choice that every server's sign-in should be the same person's", async () => {
    await renderApp({ ...routes, "GET /api/media-sources": [attic, den] }, "/media-sources");

    for (const { url } of [attic, den]) {
      expect((await rowOf(url)).getByRole("radiogroup", { name: "Mirror" })).toHaveAccessibleDescription(/should be signed in as the same person/);
    }
  });

  it("says so and goes back when the choice can't be saved", async () => {
    const { user } = await renderApp(
      { ...routes, "GET /api/media-sources": [attic, den], "PUT /api/media-sources/2/mirror": { status: 500, body: { error: "internal_error" } } },
      "/media-sources",
    );

    await user.click(await choice(den.url, "Copy to only"));

    expect(await (await rowOf(den.url)).findByText("Saving the Mirror choice failed (500)")).toBeVisible();
    await waitFor(async () => expect(await choice(den.url, "Off")).toBeChecked());
  });
});

describe("adding a Jellyfin server", () => {
  const jellyfin = { id: 2, url: "http://den:8096/jellyfin", kind: "jellyfin", needsSignIn: false, mirrorDirection: "off" };

  const quickConnectPath = "/api/media-sources/jellyfin/quick-connect";
  const plexOnly = [source(1, "http://attic:32400", false)];
  const checks = (quickConnectEnabled: boolean) => ({
    ...routes,
    "GET /api/media-sources": plexOnly,
    "POST /api/media-sources/jellyfin/check": { url: "https://den:8096/jellyfin", quickConnectEnabled },
  });

  type User = Awaited<ReturnType<typeof renderApp>>["user"];

  const enterAddress = async (user: User) => {
    await user.click(await screen.findByRole("link", { name: "Jellyfin" }));
    await user.type(await screen.findByLabelText("Jellyfin server address"), "den:8096/jellyfin");
    await user.click(screen.getByRole("button", { name: "Continue" }));
  };

  const enterPassword = async (user: User) => {
    await user.type(await screen.findByLabelText("Username"), "reid");
    await user.type(screen.getByLabelText("Password"), "hunter2");
    await user.click(screen.getByRole("button", { name: "Add server" }));
  };

  it("asks which of its Libraries are anime, then lists it beside the Plex server", async () => {
    let added = false;
    const { api, user } = await renderApp(
      {
        ...checks(false),
        "GET /api/media-sources": () => (added ? [...plexOnly, jellyfin] : plexOnly),
        "GET /api/media-sources/2/libraries": [{ key: "b", title: "Shows", selected: false, missing: false }],
        "POST /api/media-sources/jellyfin": () => {
          added = true;
          return { status: 201, body: jellyfin };
        },
      },
      "/media-sources/add",
    );

    await enterAddress(user);
    await enterPassword(user);

    expect(await screen.findByRole("heading", { level: 1, name: "Choose your anime libraries" })).toBeVisible();
    expect(await screen.findByRole("button", { name: "Shows" })).toBeVisible();
    expect(screen.queryByText("http://attic:32400")).not.toBeInTheDocument();
    expect(screen.queryByLabelText("Password")).not.toBeInTheDocument();
    await user.click(screen.getByRole("link", { name: "Done" }));

    expect((await rowOf("http://den:8096/jellyfin")).getByRole("heading", { name: "Jellyfin" })).toBeVisible();
    expect((await rowOf("http://attic:32400")).getByRole("heading", { name: "Plex" })).toBeVisible();
    expect(await api.requestsTo("POST", "/api/media-sources/jellyfin")[0].json()).toEqual({
      url: "https://den:8096/jellyfin",
      username: "reid",
      password: "hunter2",
    });
    expect(screen.queryByLabelText("Jellyfin server address")).not.toBeInTheDocument();
  });

  it("offers only the password when Quick Connect is disabled", async () => {
    const { api, user } = await renderApp(checks(false), "/media-sources/add");

    await enterAddress(user);

    expect(await screen.findByLabelText("Password")).toBeVisible();
    expect(screen.queryByText(/Quick Connect/)).not.toBeInTheDocument();
    expect(api.requestsTo("POST", quickConnectPath)).toHaveLength(0);
  });

  it("shows a code first and adds the server once it is approved", async () => {
    let approved = false;
    const { api, user } = await renderApp(
      {
        ...checks(true),
        "GET /api/media-sources": () => (approved ? [...plexOnly, jellyfin] : plexOnly),
        [`POST ${quickConnectPath}`]: { code: "482913", request: "sealed" },
        [`POST ${quickConnectPath}/poll`]: () => ({ status: 200, body: approved ? { status: "approved", mediaSource: jellyfin } : { status: "pending" } }),
      },
      "/media-sources/add",
    );

    await enterAddress(user);
    expect(await screen.findByText("482913")).toBeVisible();
    expect(screen.getByRole("link", { name: "Open Quick Connect in Jellyfin" })).toHaveAttribute(
      "href",
      "https://den:8096/jellyfin/web/#/quickconnect?code=482913",
    );
    expect(screen.queryByLabelText("Password")).not.toBeInTheDocument();
    await waitFor(() => expect(api.requestsTo("POST", `${quickConnectPath}/poll`)).not.toHaveLength(0));
    approved = true;

    expect(await screen.findByText("http://den:8096/jellyfin", undefined, { timeout: 4000 })).toBeVisible();
    expect(screen.queryByText("482913")).not.toBeInTheDocument();
    expect(await api.requestsTo("POST", `${quickConnectPath}/poll`)[0].json()).toEqual({ url: "https://den:8096/jellyfin", request: "sealed" });
  });

  it("replaces an expired code with a new one", async () => {
    let started = 0;
    const { user } = await renderApp(
      {
        ...checks(true),
        [`POST ${quickConnectPath}`]: () => {
          started += 1;
          return started === 1 ? { code: "111111", request: "first" } : { code: "222222", request: "second" };
        },
        [`POST ${quickConnectPath}/poll`]: async (request: Request) =>
          (await request.json()).request === "first"
            ? { status: 404, body: { error: "quick_connect_expired" } }
            : { status: 200, body: { status: "pending" } },
      },
      "/media-sources/add",
    );

    await enterAddress(user);
    expect(await screen.findByRole("alert")).toHaveTextContent("That code has expired");
    expect(screen.queryByText("111111")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Get a new code" }));

    expect(await screen.findByText("222222")).toBeVisible();
    await waitFor(() => expect(screen.queryByRole("alert")).not.toBeInTheDocument());
  });

  it.each([
    ["before a code is given out", "", 0],
    ["while the code waits for approval", "/poll", 1],
  ])("carries on with a password when Quick Connect is turned off %s", async (_, refusedAt, polls) => {
    let added = false;
    const { api, user } = await renderApp(
      {
        ...checks(true),
        "GET /api/media-sources": () => (added ? [...plexOnly, jellyfin] : plexOnly),
        [`POST ${quickConnectPath}`]: { code: "482913", request: "sealed" },
        [`POST ${quickConnectPath}${refusedAt}`]: { status: 409, body: { error: "quick_connect_disabled" } },
        "POST /api/media-sources/jellyfin": () => {
          added = true;
          return { status: 201, body: jellyfin };
        },
      },
      "/media-sources/add",
    );

    await enterAddress(user);
    expect(await screen.findByRole("alert")).toHaveTextContent("Quick Connect is turned off on that server. Use a password instead");
    expect(screen.queryByText("482913")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /new code|Quick Connect/ })).not.toBeInTheDocument();
    await enterPassword(user);

    expect(await screen.findByText("http://den:8096/jellyfin")).toBeVisible();
    expect(api.requestsTo("POST", `${quickConnectPath}/poll`)).toHaveLength(polls);
  });

  it("keeps the code and keeps checking while the server can't be reached", async () => {
    let polls = 0;
    const { user } = await renderApp(
      {
        ...checks(true),
        [`POST ${quickConnectPath}`]: { code: "482913", request: "sealed" },
        [`POST ${quickConnectPath}/poll`]: () => {
          polls += 1;
          return polls === 1 ? { status: 502, body: { error: "unreachable" } } : { status: 200, body: { status: "pending" } };
        },
      },
      "/media-sources/add",
    );

    await enterAddress(user);

    expect(await screen.findByText("Can't reach the server right now. Still trying")).toBeVisible();
    expect(screen.getByText("482913")).toBeVisible();
    expect(await screen.findByText("Waiting for approval", undefined, { timeout: 4000 })).toBeVisible();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("can switch from the code to a password and back", async () => {
    const { user } = await renderApp(
      {
        ...checks(true),
        [`POST ${quickConnectPath}`]: { code: "482913", request: "sealed" },
        [`POST ${quickConnectPath}/poll`]: { status: 200, body: { status: "pending" } },
      },
      "/media-sources/add",
    );
    await enterAddress(user);

    await user.click(await screen.findByRole("button", { name: "Use a password instead" }));
    expect(screen.getByLabelText("Password")).toBeVisible();
    expect(screen.queryByText("482913")).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Use Quick Connect instead" }));
    expect(await screen.findByText("482913")).toBeVisible();
  });

  it("drops the code when the address changes", async () => {
    const { user } = await renderApp(
      {
        ...checks(true),
        [`POST ${quickConnectPath}`]: { code: "482913", request: "sealed" },
        [`POST ${quickConnectPath}/poll`]: { status: 200, body: { status: "pending" } },
      },
      "/media-sources/add",
    );
    await enterAddress(user);
    await screen.findByText("482913");

    await user.type(screen.getByLabelText("Jellyfin server address"), "2");

    expect(screen.queryByText("482913")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Continue" })).toBeEnabled();
  });

  it.each([
    [400, "invalid_url", "Enter an http or https address, such as 192.168.1.5:8096"],
    [502, "unreachable", "Could not reach that server. Check the address and that Jellyfin is running"],
    [422, "not_jellyfin_server", "That address answered, but not as a Jellyfin server. If it redirects, enter the address it leads to"],
    [422, "jellyfin_too_old", "That server is older than Jellyfin 12.0. Upgrade it, then try again"],
    [422, "jellyfin_setup_unfinished", "That Jellyfin server hasn't been set up yet. Finish its setup, then try again"],
    [409, "already_added", "That server is already added"],
  ])("explains a %i %s before asking for a sign-in", async (status, error, message) => {
    const { user } = await renderApp(
      { ...checks(true), "POST /api/media-sources/jellyfin/check": { status, body: { error } } },
      "/media-sources/add",
    );

    await enterAddress(user);

    expect(await screen.findByRole("alert")).toHaveTextContent(message);
    expect(screen.getByLabelText("Jellyfin server address")).toHaveValue("den:8096/jellyfin");
    expect(screen.queryByLabelText("Password")).not.toBeInTheDocument();
  });

  it.each([
    [403, "wrong_credentials", "Jellyfin rejected that username or password"],
    [403, "no_access", "Jellyfin refused that user. Check the user is enabled and allowed to connect from here"],
  ])("explains a %i %s", async (status, error, message) => {
    const { user } = await renderApp({ ...checks(false), "POST /api/media-sources/jellyfin": { status, body: { error } } }, "/media-sources/add");

    await enterAddress(user);
    await enterPassword(user);

    expect(await screen.findByRole("alert")).toHaveTextContent(message);
    expect(screen.getByLabelText("Username")).toHaveValue("reid");
  });

  it("goes back to choosing the kind of server", async () => {
    const { user } = await renderApp(checks(true), "/media-sources");
    await user.click(await screen.findByRole("link", { name: "Add a server" }));
    await user.click(await screen.findByRole("link", { name: "Jellyfin" }));

    await user.click(await screen.findByRole("link", { name: "Back" }));

    expect(await screen.findByRole("link", { name: "Plex" })).toBeVisible();
    expect(screen.queryByLabelText("Jellyfin server address")).not.toBeInTheDocument();
  });
});

describe("removing a Media Source", () => {
  it("asks first, then takes it off the page and offers to add another", async () => {
    let sources = [{ id: 2, url: "http://den:8096", kind: "jellyfin", needsSignIn: false, mirrorDirection: "off" }];
    const { api, user } = await renderApp(
      {
        ...routes,
        "GET /api/me": { displayName: "Reid", version: "1.2.3" },
        "GET /api/media-sources": () => sources,
        "DELETE /api/media-sources/2": () => {
          sources = [];
          return null;
        },
      },
      "/media-sources",
    );

    await user.click((await rowOf("http://den:8096")).getByRole("button", { name: "Remove" }));
    const dialog = within(await screen.findByRole("dialog", { name: "Remove this Jellyfin server?" }));
    expect(dialog.getByText("http://den:8096")).toBeVisible();
    await user.click(dialog.getByRole("button", { name: "Cancel" }));
    expect(api.requestsTo("DELETE", "/api/media-sources/2")).toHaveLength(0);

    await user.click((await rowOf("http://den:8096")).getByRole("button", { name: "Remove" }));
    await user.click(await screen.findByRole("button", { name: "Remove server" }));

    expect(await screen.findByText("No media sources yet.")).toBeVisible();
    await user.click(screen.getByRole("link", { name: "Add a server" }));
    expect(await screen.findByRole("link", { name: "Jellyfin" })).toBeVisible();
  });

  it("keeps it on the page and says so when that fails", async () => {
    const { user } = await renderApp({ ...routes, "DELETE /api/media-sources/1": { status: 500 } }, "/media-sources");

    await user.click((await rowOf("http://plex.local:32400")).getByRole("button", { name: "Remove" }));
    await user.click(await screen.findByRole("button", { name: "Remove server" }));

    expect(await screen.findByRole("alert")).toBeVisible();
    expect(await rowOf("http://plex.local:32400")).toBeDefined();
  });
});

describe("signing in to a Jellyfin server again", () => {
  const den = (needsSignIn: boolean) => ({ id: 2, url: "http://den:8096", kind: "jellyfin", needsSignIn, mirrorDirection: "off" });
  const signInPath = "/api/media-sources/jellyfin/2";

  const expired = (quickConnectEnabled: boolean) => {
    const state = { signedIn: false };
    return {
      state,
      routes: {
        ...routes,
        "GET /api/media-sources": () => [source(1, "http://attic:32400", false), den(!state.signedIn)],
        "GET /api/media-sources/2/libraries": () =>
          state.signedIn ? [{ key: "a", title: "Anime", selected: true }] : { status: 403, body: { error: "no_access" } },
        [`POST ${signInPath}/check`]: { url: "http://den:8096", quickConnectEnabled },
      },
    };
  };

  const expectSignedInWithLibrariesKept = async () => {
    const row = await rowOf("http://den:8096");
    expect(await row.findByRole("button", { name: "Anime" }, { timeout: 4000 })).toHaveAttribute("aria-pressed", "true");
    expect(row.queryByText("Needs sign-in")).not.toBeInTheDocument();
    expect(row.queryByRole("button", { name: "Sign in again" })).not.toBeInTheDocument();
  };

  it("offers it only on the source that needs it", async () => {
    await renderApp(expired(true).routes, "/media-sources");

    expect((await rowOf("http://den:8096")).getByRole("button", { name: "Sign in again" })).toBeVisible();
    expect(screen.getAllByRole("button", { name: "Sign in again" })).toHaveLength(1);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("keeps the Anime Libraries after approving a code", async () => {
    const { state, routes: expiredRoutes } = expired(true);
    let approved = false;
    const { api, user } = await renderApp(
      {
        ...expiredRoutes,
        [`POST ${signInPath}/quick-connect`]: { code: "482913", request: "sealed" },
        [`POST ${signInPath}/quick-connect/poll`]: () => {
          state.signedIn = approved;
          return { status: 200, body: approved ? { status: "approved", mediaSource: den(false) } : { status: "pending" } };
        },
      },
      "/media-sources",
    );

    await user.click(await screen.findByRole("button", { name: "Sign in again" }));
    expect(await (await rowOf("http://den:8096")).findByText("482913")).toBeVisible();
    expect(screen.getByRole("link", { name: "Open Quick Connect in Jellyfin" })).toHaveAttribute("href", "http://den:8096/web/#/quickconnect?code=482913");
    await waitFor(() => expect(api.requestsTo("POST", `${signInPath}/quick-connect/poll`)).not.toHaveLength(0));
    approved = true;

    await expectSignedInWithLibrariesKept();
    expect(await api.requestsTo("POST", `${signInPath}/quick-connect/poll`)[0].json()).toEqual({ request: "sealed" });
  });

  it("keeps the Anime Libraries after a password", async () => {
    const { state, routes: expiredRoutes } = expired(false);
    let attempts = 0;
    const { api, user } = await renderApp(
      {
        ...expiredRoutes,
        [`POST ${signInPath}/sign-in`]: () => {
          attempts += 1;
          if (attempts === 1) return { status: 403, body: { error: "wrong_credentials" } };
          state.signedIn = true;
          return { status: 200, body: den(false) };
        },
      },
      "/media-sources",
    );

    await user.click(await screen.findByRole("button", { name: "Sign in again" }));
    const row = await rowOf("http://den:8096");
    await user.type(await row.findByLabelText("Username"), "reid");
    await user.type(row.getByLabelText("Password"), "hunter2");
    await user.click(row.getByRole("button", { name: "Sign in" }));
    expect(await row.findByRole("alert")).toHaveTextContent("Jellyfin rejected that username or password");
    await user.click(row.getByRole("button", { name: "Sign in" }));

    await expectSignedInWithLibrariesKept();
    expect(await api.requestsTo("POST", `${signInPath}/sign-in`)[0].json()).toEqual({ username: "reid", password: "hunter2" });
  });

  it("carries on with a password when Quick Connect is turned off while the code waits for approval", async () => {
    const { state, routes: expiredRoutes } = expired(true);
    const { user } = await renderApp(
      {
        ...expiredRoutes,
        [`POST ${signInPath}/quick-connect`]: { code: "482913", request: "sealed" },
        [`POST ${signInPath}/quick-connect/poll`]: { status: 409, body: { error: "quick_connect_disabled" } },
        [`POST ${signInPath}/sign-in`]: () => {
          state.signedIn = true;
          return { status: 200, body: den(false) };
        },
      },
      "/media-sources",
    );

    await user.click(await screen.findByRole("button", { name: "Sign in again" }));
    const row = await rowOf("http://den:8096");
    expect(await row.findByRole("alert")).toHaveTextContent("Quick Connect is turned off on that server. Use a password instead");
    await user.type(row.getByLabelText("Username"), "reid");
    await user.type(row.getByLabelText("Password"), "hunter2");
    await user.click(row.getByRole("button", { name: "Sign in" }));

    await expectSignedInWithLibrariesKept();
  });

  it("explains when the server was removed in the meantime", async () => {
    const { user } = await renderApp({ ...expired(false).routes, [`POST ${signInPath}/check`]: { status: 404, body: { error: "not_found" } } }, "/media-sources");

    await user.click(await screen.findByRole("button", { name: "Sign in again" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("That server is no longer one of your media sources. Reload the page");
  });

  it("can be tried again when the server can't be reached", async () => {
    let down = true;
    const { user } = await renderApp(
      { ...expired(false).routes, [`POST ${signInPath}/check`]: () => (down ? { status: 502, body: { error: "unreachable" } } : { url: "http://den:8096", quickConnectEnabled: false }) },
      "/media-sources",
    );

    await user.click(await screen.findByRole("button", { name: "Sign in again" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Could not reach that server");
    down = false;
    await user.click(screen.getByRole("button", { name: "Sign in again" }));

    expect(await screen.findByLabelText("Password")).toBeVisible();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("is offered once loading the Libraries finds the sign-in rejected, and not when it works again", async () => {
    let rejected = false;
    let accepts = false;
    const { state, routes: expiredRoutes } = expired(true);
    const page = {
      ...expiredRoutes,
      "GET /api/media-sources": () => [den(rejected)],
      "GET /api/media-sources/2/libraries": () => {
        rejected = !accepts;
        return accepts ? [{ key: "a", title: "Anime", selected: true }] : { status: 403, body: { error: "no_access" } };
      },
    };
    await renderApp(page, "/media-sources");
    expect(await screen.findByRole("button", { name: "Sign in again" })).toBeVisible();
    cleanup();

    accepts = state.signedIn = true;
    await renderApp(page, "/media-sources");

    await expectSignedInWithLibrariesKept();
  });
});

describe("adding Plex to a Jellyfin setup", () => {
  const den = { id: 2, url: "http://den:8096", kind: "jellyfin", needsSignIn: false, mirrorDirection: "off" };
  const noPlex = { displayName: "Reid", version: "1.2.3" };

  it.each([
    ["without a Plex Account", noPlex],
    ["whose unused Plex Account needs sign-in", fakeMe(true)],
  ])("lets a User %s sign in to Plex, add a server and choose its Libraries", async (_, before) => {
    vi.stubGlobal("open", vi.fn(() => null));
    let linked = false;
    let added = false;
    const { user } = await renderApp(
      {
        ...routes,
        "GET /api/me": () => (linked ? fakeMe() : before),
        "GET /api/media-sources": () => (added ? [den, source(1, "http://attic:32400", false)] : [den]),
        "GET /api/media-sources/1/libraries": [{ key: "1", title: "Anime", selected: false, missing: false }],
        "POST /api/media-sources": () => {
          added = true;
          return { status: 201, body: source(1, "http://attic:32400", false) };
        },
        "POST /api/plex/pins": { id: 1, code: "abc", authUrl: "http://plex.test/auth" },
        "POST /api/plex/pins/1/poll": () => {
          linked = true;
          return { status: 200, body: { status: "linked" } };
        },
        "GET /api/plex/servers": [
          { id: "s1", name: "Attic", owned: true, mediaSourceId: null, mediaSourceUrl: null, defaultUrl: "http://attic:32400", connections: [] },
        ],
      },
      "/media-sources/add",
    );
    await user.click(await screen.findByRole("link", { name: "Plex" }));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    await user.click(await screen.findByRole("button", { name: "Sign in to Plex" }));

    const attic = await screen.findByRole("checkbox", { name: "Attic" }, { timeout: 4000 });
    expect(screen.getByRole("button", { name: "Continue" })).toBeDisabled();
    await user.click(attic);
    await waitFor(() => expect(screen.getByRole("button", { name: "Continue" })).toBeEnabled());
    await user.click(screen.getByRole("button", { name: "Continue" }));

    expect(await screen.findByRole("button", { name: "Anime" })).toBeVisible();
    expect(screen.queryByText("http://den:8096")).not.toBeInTheDocument();
  });
});
