import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

import { fakeMe } from "@/test/fakeApi";
import { renderApp } from "@/test/renderApp";

const server = (overrides = {}) => ({
  id: "s1",
  name: "Living room",
  owned: true,
  mediaSourceId: null,
  mediaSourceUrl: null,
  defaultUrl: "http://plex.local:32400",
  connections: [{ url: "http://plex.local:32400", local: true, reachable: true }],
  ...overrides,
});

const noPlex = { displayName: "Reid", version: "1.2.3" };
const attic = { id: 1, url: "http://attic:32400", kind: "plex", needsSignIn: false };
const den = { id: 2, url: "http://den:8096", kind: "jellyfin", needsSignIn: false };
const denLibraries = { "GET /api/media-sources/2/libraries": [{ key: "a", title: "Anime", selected: false }] };
const noTracker = { username: null, authorised: false, authorisationAvailable: true, previousUsername: null };

describe("setup: connect a media server", () => {
  it("asks for Plex or Jellyfin first, and can go back to that", async () => {
    const { user } = await renderApp({ "GET /api/me": noPlex, "GET /api/media-sources": [] }, "/setup/connect");

    expect(await screen.findByRole("heading", { level: 1, name: "Connect a media server" })).toBeInTheDocument();
    expect(screen.getByText("Step 1 of 3")).toBeInTheDocument();
    const progress = screen.getByRole("list", { name: "Setup progress" });
    const segments = within(progress).getAllByRole("listitem");
    expect(segments).toHaveLength(3);
    expect(segments[0]).toHaveAttribute("aria-current", "step");
    expect(segments[1]).not.toHaveAttribute("aria-current");
    expect(screen.getByRole("link", { name: "Jellyfin" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Back" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Cancel" })).not.toBeInTheDocument();

    await user.click(screen.getByRole("link", { name: "Plex" }));
    expect(await screen.findByRole("button", { name: "Sign in to Plex" })).toBeInTheDocument();
    expect(screen.getByText(/opens in a new tab/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Back" }));

    expect(await screen.findByRole("link", { name: "Jellyfin" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Sign in to Plex" })).not.toBeInTheDocument();
  });

  it("offers cancel only when a setup already exists", async () => {
    const { user } = await renderApp({ "GET /api/me": fakeMe(true), "GET /api/media-sources/1/libraries": [] }, "/setup/connect");

    await user.click(await screen.findByRole("button", { name: "Cancel" }));

    expect(await screen.findByRole("heading", { level: 1, name: "Media sources" })).toBeInTheDocument();
  });
});

describe("setup with only Plex", () => {
  it("goes from signing in, through choosing a server, to the overview", async () => {
    vi.stubGlobal("open", vi.fn(() => null));
    let linked = false;
    let added = false;
    const { user } = await renderApp({
      "GET /api/me": () => (linked ? fakeMe() : noPlex),
      "GET /api/media-sources": () => (added ? [attic] : []),
      "POST /api/plex/pins": { id: 1, code: "abc", authUrl: "http://plex.test/auth" },
      "POST /api/plex/pins/1/poll": () => {
        linked = true;
        return { status: 200, body: { status: "linked" } };
      },
      "GET /api/plex/servers": [
        server({ name: "Attic", defaultUrl: attic.url, connections: [{ url: attic.url, local: true, reachable: true }] }),
      ],
      "POST /api/media-sources": () => {
        added = true;
        return { status: 201, body: attic };
      },
      "GET /api/trackers/anilist": noTracker,
    });

    await user.click(await screen.findByRole("link", { name: "Plex" }));
    await user.click(await screen.findByRole("button", { name: "Sign in to Plex" }));
    await screen.findByRole("heading", { level: 1, name: "Choose your server" }, { timeout: 4000 });
    await user.click(await screen.findByRole("checkbox", { name: "Attic" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Continue" })).toBeEnabled());
    await user.click(screen.getByRole("button", { name: "Continue" }));
    await user.click(await screen.findByRole("button", { name: "Skip for now" }));

    expect(await screen.findByRole("heading", { level: 1, name: "Overview" })).toBeInTheDocument();
  });
});

describe("setup with only Jellyfin", () => {
  it.each([
    ["a password", false],
    ["Quick Connect", true],
  ])("goes from signing in with %s, through choosing Anime Libraries, to the overview", async (_, quickConnectEnabled) => {
    let added = false;
    const add = (body: object) => () => {
      added = true;
      return { status: 201, body };
    };
    const { api, user } = await renderApp({
      ...denLibraries,
      "GET /api/me": noPlex,
      "GET /api/media-sources": () => (added ? [den] : []),
      "POST /api/media-sources/jellyfin/check": { url: "http://den:8096", quickConnectEnabled },
      "POST /api/media-sources/jellyfin": add(den),
      "POST /api/media-sources/jellyfin/quick-connect": { code: "482913", request: "sealed" },
      "POST /api/media-sources/jellyfin/quick-connect/poll": add({ status: "approved", mediaSource: den }),
      "PUT /api/media-sources/2/anime-libraries": null,
      "GET /api/trackers/anilist": noTracker,
    });

    await user.click(await screen.findByRole("link", { name: "Jellyfin" }));
    expect(screen.queryByRole("button", { name: "Sign in to Plex" })).not.toBeInTheDocument();
    await user.type(await screen.findByLabelText("Jellyfin server address"), "den:8096");
    await user.click(screen.getByRole("button", { name: "Continue" }));
    if (!quickConnectEnabled) {
      await user.type(await screen.findByLabelText("Username"), "reid");
      await user.type(screen.getByLabelText("Password"), "hunter2");
      await user.click(screen.getByRole("button", { name: "Add server" }));
    }

    expect(await screen.findByRole("heading", { level: 1, name: "Choose your anime libraries" })).toBeInTheDocument();
    expect(screen.getByText("Step 2 of 3")).toBeInTheDocument();
    expect(screen.getByText("http://den:8096")).toBeInTheDocument();
    await user.click(await screen.findByRole("button", { name: "Anime" }));
    await user.click(screen.getByRole("button", { name: "Continue" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Link AniList" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Skip for now" }));

    expect(await screen.findByRole("heading", { level: 1, name: "Overview" })).toBeInTheDocument();
    expect(await api.requestsTo("PUT", "/api/media-sources/2/anime-libraries")[0].json()).toEqual({ keys: ["a"] });
    expect(api.requests.filter((r) => new URL(r.url).pathname.startsWith("/api/plex"))).toHaveLength(0);
  });

  it("can return to the AniList step after authorising there", async () => {
    await renderApp(
      { "GET /api/me": noPlex, "GET /api/media-sources": [den], "GET /api/trackers/anilist": { ...noTracker, username: "reid", authorised: true } },
      "/setup/anilist",
    );

    expect(await screen.findByText("Authorised as")).toBeInTheDocument();
  });

  it("can be run again without a Plex sign-in", async () => {
    const { user } = await renderApp({ ...denLibraries, "GET /api/me": noPlex, "GET /api/media-sources": [den] });

    await user.click(await screen.findByRole("link", { name: "Run setup again" }));

    expect(await screen.findByRole("heading", { level: 1, name: "Choose your anime libraries" })).toBeInTheDocument();
  });

  it("starts from the first step again once the last Media Source is removed", async () => {
    let sources = [den];
    const { user } = await renderApp(
      {
        ...denLibraries,
        "GET /api/me": noPlex,
        "GET /api/media-sources": () => sources,
        "DELETE /api/media-sources/2": () => {
          sources = [];
          return null;
        },
      },
      "/media-sources",
    );

    await user.click(await screen.findByRole("button", { name: "Remove" }));
    await user.click(await screen.findByRole("button", { name: "Remove server" }));
    expect(await screen.findByText("No media sources yet.")).toBeInTheDocument();
    await user.click(screen.getByRole("link", { name: "Overview" }));

    expect(await screen.findByRole("heading", { level: 1, name: "Connect a media server" })).toBeInTheDocument();
  });
});

describe("setup with an existing Plex Account", () => {
  it.each([
    ["was linked but no server added", fakeMe(), [], "/", "Choose your server"],
    ["has a server and runs setup again", fakeMe(), [attic], "/setup/connect", "Choose your server"],
    ["has a server and opens the old address of the first step", fakeMe(), [attic], "/setup/plex", "Choose your server"],
    ["has both kinds", fakeMe(), [attic, den], "/setup/connect", "Choose your server"],
    ["needs sign-in and has no server", fakeMe(true), [], "/", "Connect a media server"],
    ["needs sign-in and has a Plex server", fakeMe(true), [attic], "/setup/servers", "Connect a media server"],
    ["needs sign-in and is linking AniList", fakeMe(true), [attic], "/setup/anilist", "Connect a media server"],
  ])("that %s lands on the right step", async (_, me, sources, path, heading) => {
    await renderApp({ "GET /api/me": me, "GET /api/media-sources": sources, "GET /api/plex/servers": [server()] }, path);

    expect(await screen.findByRole("heading", { level: 1, name: heading })).toBeInTheDocument();
  });

  it("offers to sign in to Plex again beside Jellyfin's Anime Libraries, without requiring it", async () => {
    await renderApp({ ...denLibraries, "GET /api/me": fakeMe(true), "GET /api/media-sources": [attic, den] }, "/setup/servers");

    expect(await screen.findByRole("heading", { level: 1, name: "Choose your anime libraries" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Sign in to Plex" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Continue" })).toBeEnabled();
    expect(screen.queryByText(attic.url)).not.toBeInTheDocument();
  });
});

describe("setup: choose your server", () => {
  it("hides manual entry until asked and keeps continue disabled until a server is selected", async () => {
    const { user } = await renderApp(
      { "GET /api/media-sources": [], "GET /api/plex/servers": [server()], "POST /api/media-sources": { id: 1, url: "http://plex.local:32400", kind: "plex" } },
      "/setup/servers",
    );

    expect(await screen.findByRole("heading", { level: 1, name: "Choose your server" })).toBeInTheDocument();
    expect(screen.getByText("Step 2 of 3")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Continue" })).toBeDisabled();
    expect(screen.queryByLabelText("Plex server address")).not.toBeInTheDocument();

    await user.click(await screen.findByRole("button", { name: "Server not listed? Add by address" }));
    expect(await screen.findByLabelText("Plex server address")).toBeInTheDocument();
  });

  it("shows the selected address under the name and enables continue", async () => {
    await renderApp(
      { "GET /api/plex/servers": [server({ mediaSourceId: 1, mediaSourceUrl: "http://plex.local:32400" })] },
      "/setup/servers",
    );

    const row = (await screen.findByText("Living room")).closest("li")!;
    expect(within(row).getByText("http://plex.local:32400")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Continue" })).toBeEnabled();
  });

  it("explains an unreachable server inline instead of in a separate panel", async () => {
    await renderApp(
      { "GET /api/plex/servers": [server({ defaultUrl: null, connections: [] })] },
      "/setup/servers",
    );

    const row = (await screen.findByText("Living room")).closest("li")!;
    expect(within(row).getByText(/Not reachable from here/)).toBeInTheDocument();
    await userEvent.hover(within(row).getByText(/Not reachable from here/));
    expect(await screen.findByRole("tooltip")).toHaveTextContent(/Custom server access URLs/);
    expect(screen.queryByRole("button", { name: "Why is a server not reachable?" })).not.toBeInTheDocument();
  });

  it("goes back to media sources when the setup has no servers yet", async () => {
    const { user } = await renderApp({ "GET /api/media-sources": [], "GET /api/plex/servers": [server()] }, "/setup/servers");

    await user.click(await screen.findByRole("button", { name: "Back" }));

    expect(await screen.findByRole("heading", { level: 1, name: "Media sources" })).toBeInTheDocument();
  });
});

describe("setup: link AniList", () => {
  const anilist = (status: object) => ({ "GET /api/trackers/anilist": { username: null, authorised: false, authorisationAvailable: true, previousUsername: null, ...status } });

  it("asks for a username first and hides authorisation until linked", async () => {
    await renderApp(anilist({}), "/setup/anilist");

    expect(await screen.findByRole("heading", { level: 1, name: "Link AniList" })).toBeInTheDocument();
    expect(screen.getByText("Step 3 of 3")).toBeInTheDocument();
    expect(await screen.findByLabelText("AniList username")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Link" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Authorise on AniList" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Skip for now" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Finish" })).toBeDisabled();
  });

  it("summarises a linked account with authorise as the next action", async () => {
    await renderApp(anilist({ username: "reid" }), "/setup/anilist");

    expect(await screen.findByText("Linked as")).toBeInTheDocument();
    expect(screen.getByText("reid")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Authorise on AniList" })).toBeInTheDocument();
    expect(screen.queryByLabelText(/AniList username/)).not.toBeInTheDocument();
    expect(screen.queryByText(/anilist.co\/settings\/apps/)).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Finish" })).toBeEnabled();
  });

  it("shows the setup notice instead of authorise when authorisation is unavailable", async () => {
    await renderApp(anilist({ username: "reid", authorisationAvailable: false }), "/setup/anilist");

    expect(await screen.findByText(/AniList authorisation isn't set up/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /Authorise/ })).not.toBeInTheDocument();
  });

  it("goes back to the server step", async () => {
    const { user } = await renderApp({ ...anilist({}), "GET /api/plex/servers": [server()] }, "/setup/anilist");

    await user.click(await screen.findByRole("button", { name: "Back" }));

    expect(await screen.findByRole("heading", { level: 1, name: "Choose your server" })).toBeInTheDocument();
  });
});
