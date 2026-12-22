import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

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

const noPlex = { plex: null };

describe("setup: connect Plex", () => {
  it("leads with one sign-in action and says what happens next", async () => {
    await renderApp({ "GET /api/me": { ...fakeMe(), ...noPlex }, "GET /api/media-sources": [] }, "/setup/plex");

    expect(await screen.findByRole("heading", { level: 1, name: "Connect Plex" })).toBeInTheDocument();
    expect(screen.getByText("Step 1 of 3")).toBeInTheDocument();
    const progress = screen.getByRole("list", { name: "Setup progress" });
    const segments = within(progress).getAllByRole("listitem");
    expect(segments).toHaveLength(3);
    expect(segments[0]).toHaveAttribute("aria-current", "step");
    expect(segments[1]).not.toHaveAttribute("aria-current");
    expect(screen.getByRole("button", { name: "Sign in to Plex" })).toBeInTheDocument();
    expect(screen.getByText(/opens in a new tab/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Back" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Cancel" })).not.toBeInTheDocument();
  });

  it("offers cancel only when a setup already exists", async () => {
    const { user } = await renderApp({ "GET /api/me": fakeMe(true), "GET /api/media-sources/1/libraries": [] }, "/setup/plex");

    await user.click(await screen.findByRole("button", { name: "Cancel" }));

    expect(await screen.findByRole("heading", { level: 1, name: "Media sources" })).toBeInTheDocument();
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
