import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { FakeRoutes } from "@/test/fakeApi";
import { renderApp } from "@/test/renderApp";

const plex = { id: 1, url: "http://plex.local:32400", kind: "plex", needsSignIn: false, mirrorDirection: "off" };
const jellyfin = { id: 2, url: "http://jellyfin.local:8096", kind: "jellyfin", needsSignIn: false, mirrorDirection: "off" };
const startedAt = "2026-01-02T03:04:05Z";

const backup = (id: number, { url, kind }: typeof plex, items: number, trigger = "manual") => ({
  id,
  madeAt: new Date(Date.now() - 2 * 3_600_000).toISOString(),
  trigger,
  origin: { kind, address: url },
  items,
});

const linked = { username: "alice_anime", authorised: true, authorisationAvailable: true, previousUsername: null };
const aniListBackup = { ...backup(3, plex, 412), origin: { kind: "anilist", address: "alice_anime" } };

const openBackups = (routes: FakeRoutes = {}) => renderApp({ "GET /api/media-sources": [plex, jellyfin], ...routes }, "/backups");

const rows = async () => within(await screen.findByRole("table", { name: "Backups" })).getAllByRole("row").slice(1);

describe("Backups page", () => {
  it("is in the navigation", async () => {
    await openBackups();

    expect(await screen.findByRole("link", { name: "Backups" })).toHaveAttribute("href", "/backups");
  });

  it("lists each backup's origin, when and how it was made and how much it holds", async () => {
    await openBackups({ "GET /api/backups": [backup(2, jellyfin, 1, "daily"), backup(1, plex, 1204)] });
    await screen.findByText("http://jellyfin.local:8096", { selector: "td *" });

    const [first, second] = await rows();
    for (const text of ["2 hours ago", "Jellyfin", "http://jellyfin.local:8096", "Daily", "1 episode"]) expect(first).toHaveTextContent(text);
    for (const text of ["Plex", "http://plex.local:32400", "By hand", "1,204 episodes"]) expect(second).toHaveTextContent(text);
  });

  it("says which were made before a mirror", async () => {
    await openBackups({ "GET /api/backups": [backup(1, plex, 3, "before_mirror")] });
    await screen.findByText("http://plex.local:32400", { selector: "td *" });

    expect((await rows())[0]).toHaveTextContent("Before a Mirror");
  });

  it("says when there are none", async () => {
    await openBackups();
    expect(await screen.findByText("No backups yet.")).toBeVisible();
  });

  it("says when backups can't be loaded", async () => {
    await openBackups({ "GET /api/backups": { status: 500 } });
    expect(await screen.findByRole("alert")).toHaveTextContent("Could not load your backups");
  });

  it.each([
    { button: "Back up all", body: {} },
    { button: "Back up http://jellyfin.local:8096", body: { mediaSourceId: 2 } },
  ])("$button makes backups and lists them", async ({ button, body }) => {
    let made = false;
    let finish = () => {};
    const { api, user } = await openBackups({
      "GET /api/backups": () => (made ? [backup(1, jellyfin, 7)] : []),
      "POST /api/backups": () =>
        new Promise((resolve) => {
          finish = () => {
            made = true;
            resolve({ backups: [backup(1, jellyfin, 7)], unavailableMediaSources: [], failedTrackers: [] });
          };
        }),
    });

    await user.click(await screen.findByRole("button", { name: button }));

    expect(await screen.findByText(/Backing up\./)).toBeVisible();
    for (const other of screen.getAllByRole("button", { name: /^Back up/ })) expect(other).toBeDisabled();
    finish();
    expect(await screen.findByText("7 episodes")).toBeVisible();
    expect(screen.queryByText(/Backing up\./)).not.toBeInTheDocument();
    expect(await api.requestsTo("POST", "/api/backups")[0].json()).toEqual(body);
  });

  it("shows why a server couldn't be backed up, next to it", async () => {
    await openBackups({
      "GET /api/media-sources": [plex, { ...jellyfin, needsSignIn: true }],
      "GET /api/backups/status": {
        run: null,
        unavailableMediaSources: [
          { ...plex, reason: "It could not be reached" },
          { ...jellyfin, needsSignIn: true, reason: "Its sign-in no longer works" },
        ],
        failedTrackers: [],
      },
    });

    const unreachable = (await screen.findByText(/It could not be reached/)).closest("li")!;
    const expired = screen.getByText(/Its sign-in no longer works/).closest("li")!;
    expect(unreachable).toHaveTextContent("http://plex.local:32400");
    expect(within(unreachable).queryByRole("link")).not.toBeInTheDocument();
    expect(expired).toHaveTextContent("http://jellyfin.local:8096");
    expect(within(expired).getByRole("link", { name: "Sign in again" })).toHaveAttribute("href", "/media-sources");
  });

  it("says when the last backup of a server was tried", async () => {
    const failedAt = new Date(Date.now() - 2 * 3_600_000).toISOString();
    await openBackups({
      "GET /api/backups/status": { run: null, unavailableMediaSources: [{ ...plex, reason: "It could not be reached", failedAt }], failedTrackers: [] },
    });

    expect(await screen.findByText(/It could not be reached/)).toHaveTextContent("The last backup, tried 2 hours ago, was not made. It could not be reached.");
  });

  it("switches daily backups off and on", async () => {
    let enabled = true;
    const { api, user } = await openBackups({
      "GET /api/backups/daily": () => ({ enabled, timezone: "Europe/London" }),
      "PUT /api/backups/daily": async (request: Request) => {
        ({ enabled } = await request.clone().json());
        return null;
      },
    });
    const toggle = await screen.findByRole("switch", { name: "Make daily backups" });
    expect(toggle).toBeChecked();
    expect(screen.getByText(/after midnight \(Europe\/London\)/)).toBeVisible();

    await user.click(toggle);
    await waitFor(() => expect(toggle).not.toBeChecked());
    await user.click(toggle);
    await waitFor(() => expect(toggle).toBeChecked());

    const sent = await Promise.all(api.requestsTo("PUT", "/api/backups/daily").map((r) => r.json()));
    expect(sent).toEqual([{ enabled: false }, { enabled: true }]);
  });

  it("shows the switch as it was when saving fails", async () => {
    const { user } = await openBackups({ "PUT /api/backups/daily": { status: 500 } });
    const toggle = await screen.findByRole("switch", { name: "Make daily backups" });

    await user.click(toggle);

    expect(await screen.findByRole("alert")).toHaveTextContent("Saving failed");
    await waitFor(() => expect(toggle).toBeChecked());
  });

  it("says when it can't tell whether daily backups are on", async () => {
    await openBackups({ "GET /api/backups/daily": { status: 500 } });

    expect(await screen.findByRole("alert")).toHaveTextContent("Could not check whether daily backups are on");
    expect(screen.queryByRole("switch")).not.toBeInTheDocument();
  });

  it("explains when a sync is running", async () => {
    const { user } = await openBackups({ "POST /api/backups": { status: 409, body: { error: "sync_in_progress" } } });

    await user.click(await screen.findByRole("button", { name: "Back up all" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("A sync, Mirror, backup or restore is already running");
  });

  it("explains when what was to be backed up is gone", async () => {
    const { user } = await openBackups({ "GET /api/trackers/anilist": linked, "POST /api/backups": { status: 404, body: { error: "not_found" } } });

    await user.click(await screen.findByRole("button", { name: "Back up AniList" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("That server or AniList account is no longer linked. Reload the page");
  });

  it("shows a backup already running when opened, then its result", async () => {
    let ended = false;
    await openBackups({
      "GET /api/backups": () => (ended ? [backup(1, plex, 7)] : []),
      "GET /api/backups/status": () =>
        ended
          ? { run: null, unavailableMediaSources: [{ ...jellyfin, reason: "It could not be reached" }], failedTrackers: [] }
          : { run: { startedAt }, unavailableMediaSources: [], failedTrackers: [] },
    });

    expect(await screen.findByText(/Backing up\./)).toBeVisible();
    expect(screen.getByRole("button", { name: "Back up all" })).toBeDisabled();
    ended = true;

    expect(await screen.findByText("7 episodes", {}, { timeout: 4000 })).toBeVisible();
    expect(screen.getByText(/It could not be reached/)).toBeVisible();
    expect(screen.getByRole("button", { name: "Back up all" })).toBeEnabled();
  });

  it("downloads each backup, and says that files aren't encrypted", async () => {
    await openBackups({ "GET /api/backups": [backup(5, plex, 7)] });

    const download = await screen.findByRole("link", { name: "Download" });
    expect(download).toHaveAttribute("href", "/api/backups/5/file");
    expect(download).toHaveAttribute("download");
    expect(screen.getByText(/Downloaded files aren't encrypted/)).toBeVisible();
  });

  it("uploads a file as it is and lists it, even without a server", async () => {
    let uploaded = false;
    const { api, user } = await openBackups({
      "GET /api/media-sources": [],
      "GET /api/backups": () => (uploaded ? [backup(1, plex, 7, "uploaded")] : []),
      "POST /api/backups/file": () => {
        uploaded = true;
        return backup(1, plex, 7, "uploaded");
      },
    });

    await user.upload(await screen.findByLabelText("Backup file"), new File(["contents"], "backup.json.gz"));

    const [row] = await waitFor(async () => {
      const listed = await rows();
      expect(listed[0]).toHaveTextContent("7 episodes");
      return listed;
    });
    expect(row).toHaveTextContent("Uploaded");
    expect(await api.requestsTo("POST", "/api/backups/file")[0].text()).toBe("contents");
  });

  it.each([
    [400, "backup_unrecognised", "This file isn't a backup"],
    [400, "backup_damaged", "This file is damaged or incomplete"],
    [400, "backup_newer_version", "made by a newer version"],
    [400, "backup_unknown_kind", "something this version can't back up"],
    [400, "backup_invalid", "holds values that can't be right"],
    [413, "body_too_large", "This file is too large"],
  ])("says why a file was refused (%i %s)", async (status, error, message) => {
    const { user } = await openBackups({ "POST /api/backups/file": { status, body: { error } } });

    await user.upload(await screen.findByLabelText("Backup file"), new File(["contents"], "backup.json.gz"));

    expect(await screen.findByRole("alert")).toHaveTextContent(message);
  });

  it("says when the upload was cut off", async () => {
    const { user } = await openBackups({ "POST /api/backups/file": () => Promise.reject(new TypeError("Failed to fetch")) });

    await user.upload(await screen.findByLabelText("Backup file"), new File(["contents"], "backup.json.gz"));

    expect(await screen.findByRole("alert")).toHaveTextContent("The upload was cut off. The file may be too large");
  });

  it("deletes a backup only once confirmed", async () => {
    let deleted = false;
    const { api, user } = await openBackups({
      "GET /api/backups": () => (deleted ? [] : [backup(5, plex, 7)]),
      "DELETE /api/backups/5": () => {
        deleted = true;
        return null;
      },
    });

    await user.click(await screen.findByRole("button", { name: /^Delete/ }));
    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveTextContent("http://plex.local:32400");
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(api.requestsTo("DELETE", "/api/backups/5")).toHaveLength(0);

    await user.click(await screen.findByRole("button", { name: /^Delete/ }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Delete backup" }));

    expect(await screen.findByText("No backups yet.")).toBeVisible();
    expect(api.requestsTo("DELETE", "/api/backups/5")).toHaveLength(1);
  });

  it("says when deleting failed and keeps the backup", async () => {
    const { user } = await openBackups({ "GET /api/backups": [backup(5, plex, 7)], "DELETE /api/backups/5": { status: 500, body: { error: "internal" } } });

    await user.click(await screen.findByRole("button", { name: /^Delete/ }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Delete backup" }));

    expect(await screen.findByText("Deleting the backup failed (500)")).toBeVisible();
    expect(screen.getByText("7 episodes")).toBeInTheDocument();
  });

  it("asks for a server when there are none, and still lists backups", async () => {
    await openBackups({ "GET /api/media-sources": [], "GET /api/backups": [backup(1, plex, 7)] });

    expect(await screen.findByText("7 episodes")).toBeVisible();
    expect(screen.getByRole("link", { name: "Add a server" })).toHaveAttribute("href", "/media-sources/add");
    await waitFor(() => expect(screen.queryByRole("button", { name: /^Back up/ })).not.toBeInTheDocument());
  });

  it("lists AniList's backups by their entries, and says why one is incomplete", async () => {
    const incompleteReason = "AniList wasn't authorised, so only what is public was saved";
    await openBackups({ "GET /api/backups": [{ ...aniListBackup, incompleteReason }, { ...aniListBackup, id: 2, items: 1 }] });
    await screen.findByText("412 entries");

    const [incomplete, whole] = await rows();
    for (const text of ["AniList", "alice_anime", "412 entries", "Incomplete", incompleteReason]) expect(incomplete).toHaveTextContent(text);
    expect(whole).toHaveTextContent("1 entry");
    expect(whole).not.toHaveTextContent("Incomplete");
  });

  it("offers to restore a backup of a server or of AniList", async () => {
    await openBackups({ "GET /api/backups": [aniListBackup, backup(1, plex, 7)] });
    await screen.findByText("412 entries");

    const [ofAniList, ofPlex] = await rows();
    expect(within(ofAniList).getByRole("link", { name: "Restore" })).toBeVisible();
    expect(within(ofAniList).getByRole("link", { name: "Download" })).toBeVisible();
    expect(within(ofPlex).getByRole("link", { name: "Restore" })).toBeVisible();
  });

  it("backs up AniList alone", async () => {
    const { api, user } = await openBackups({
      "GET /api/trackers/anilist": linked,
      "POST /api/backups": { backups: [aniListBackup], unavailableMediaSources: [], failedTrackers: [] },
    });

    await user.click(await screen.findByRole("button", { name: "Back up AniList" }));

    await waitFor(() => expect(api.requestsTo("POST", "/api/backups")).toHaveLength(1));
    expect(await api.requestsTo("POST", "/api/backups")[0].json()).toEqual({ tracker: "anilist" });
  });

  it("shows why AniList couldn't be backed up, next to it", async () => {
    await openBackups({
      "GET /api/trackers/anilist": linked,
      "GET /api/backups/status": {
        run: null,
        unavailableMediaSources: [],
        failedTrackers: [{ kind: "anilist", username: "alice_anime", reason: "Its list is private" }],
      },
    });

    expect((await screen.findByText(/Its list is private/)).closest("li")).toHaveTextContent("alice_anime");
  });

  it("warns before backing up AniList that an unauthorised one will be incomplete", async () => {
    await openBackups({ "GET /api/trackers/anilist": { ...linked, authorised: false } });

    const row = (await screen.findByRole("button", { name: "Back up AniList" })).closest("li")!;
    expect(row).toHaveTextContent("only what is public");
    expect(within(row).getByRole("link", { name: "Authorise AniList" })).toHaveAttribute("href", "/settings");
  });

  it("can back up AniList without any servers", async () => {
    await openBackups({ "GET /api/media-sources": [], "GET /api/trackers/anilist": linked });

    expect(await screen.findByRole("button", { name: "Back up AniList" })).toBeEnabled();
    expect(screen.queryByText(/nothing to back up/)).not.toBeInTheDocument();
  });

  it("names the list when deleting its backup", async () => {
    const { user } = await openBackups({ "GET /api/backups": [aniListBackup] });

    await user.click(await screen.findByRole("button", { name: /^Delete/ }));

    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveTextContent("alice_anime");
    expect(dialog).toHaveTextContent("The list itself stays as it is");
  });
});
