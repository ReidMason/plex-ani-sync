import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { renderApp } from "@/test/renderApp";

const source = (id: number, kind: "plex" | "jellyfin") => ({ id, url: `http://${kind}.local`, kind, needsSignIn: false, mirrorDirection: "off" });
const address = (secret: string) => `https://app.example/api/webhooks/${secret}`;

const routes = {
  "GET /api/media-sources": [source(1, "plex"), source(2, "jellyfin")],
  "GET /api/media-sources/1/libraries": [],
  "GET /api/media-sources/2/libraries": [],
};

const cardOf = async (kind: string) => within((await screen.findByText(`http://${kind}.local`)).closest("li")!);

async function openSetup(kind: string, extra = {}) {
  const app = await renderApp({ ...routes, ...extra }, "/media-sources");
  const card = await cardOf(kind);
  await app.user.click(await card.findByRole("button", { name: "Address and setup" }));
  return { ...app, card };
}

describe("a server's webhook", () => {
  it("shows a Plex server's own address and that its owner needs Plex Pass", async () => {
    const { card } = await openSetup("plex");

    expect(card.getByLabelText("Webhook address")).toHaveValue(address("secret-1"));
    expect(card.getByText(/owner needs Plex Pass/)).toBeVisible();
    expect(card.queryByLabelText("Template")).not.toBeInTheDocument();
  });

  it("shows a Jellyfin administrator each setting and the template", async () => {
    const { card } = await openSetup("jellyfin");

    expect(card.getByLabelText("Webhook address")).toHaveValue(address("secret-2"));
    expect(card.getByText(/needs its Webhook plugin, and only a Jellyfin administrator/)).toBeVisible();
    for (const setting of [/Add Generic Destination/, /only User Data Saved.*only Episodes/, /Send All Properties off/, /Content-Type/]) {
      expect(card.getAllByRole("listitem").some((step) => setting.test(step.textContent))).toBe(true);
    }
    expect((card.getByLabelText("Template") as HTMLTextAreaElement).value).toContain("{{#if_equals SaveReason 'PlaybackProgress'}}");
  });

  it("says when the last message arrived, or that none has", async () => {
    const lastMessageAt = new Date(Date.now() - 5 * 60_000).toISOString();
    await renderApp({ ...routes, "GET /api/media-sources/1/webhook": { url: address("a"), lastMessageAt } }, "/media-sources");

    const arrived = await (await cardOf("plex")).findByText("5 minutes ago");
    expect(arrived).toHaveAttribute("datetime", lastMessageAt);
    expect(await (await cardOf("jellyfin")).findByText("No message has arrived yet.")).toBeVisible();
  });

  it("copies the address, or says so when the browser won't", async () => {
    const { card, user } = await openSetup("plex");
    const writeText = vi.spyOn(navigator.clipboard, "writeText");

    await user.click(card.getByRole("button", { name: "Copy webhook address" }));
    expect(writeText).toHaveBeenCalledWith(address("secret-1"));
    expect(await card.findByText("Copied")).toBeVisible();

    writeText.mockRejectedValueOnce(new Error("denied"));
    await user.click(card.getByRole("button", { name: "Copy webhook address" }));
    expect(await card.findByText(/didn't allow copying/)).toBeVisible();
  });

  it("replaces the address only once confirmed", async () => {
    const { api, card, user } = await openSetup("plex", { "POST /api/media-sources/1/webhook": { url: address("new"), lastMessageAt: null } });
    const replacing = () => api.requestsTo("POST", "/api/media-sources/1/webhook");

    await user.click(card.getByRole("button", { name: "Replace address" }));
    const dialog = within(await screen.findByRole("dialog"));
    expect(dialog.getByText(/old address stops working at once/)).toBeVisible();
    await user.click(dialog.getByRole("button", { name: "Cancel" }));
    expect(replacing()).toHaveLength(0);

    await user.click(card.getByRole("button", { name: "Replace address" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Replace address" }));

    await waitFor(() => expect(card.getByLabelText("Webhook address")).toHaveValue(address("new")));
    expect(replacing()).toHaveLength(1);
  });

  it("keeps the address and says why when replacing fails", async () => {
    const { card, user } = await openSetup("plex", { "POST /api/media-sources/1/webhook": { status: 500 } });

    await user.click(card.getByRole("button", { name: "Replace address" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Replace address" }));

    expect(await card.findByText("Replacing the address failed (500)")).toBeVisible();
    expect(card.getByLabelText("Webhook address")).toHaveValue(address("secret-1"));
  });

  it("asks for a replacement when the address can't be read", async () => {
    const { card } = await openSetup("plex", { "GET /api/media-sources/1/webhook": { url: null, lastMessageAt: null } });

    expect(card.getByText(/can't be read any more/)).toBeVisible();
    expect(card.getByRole("button", { name: "Replace address" })).toBeEnabled();
  });
});
