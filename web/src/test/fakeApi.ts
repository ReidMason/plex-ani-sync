import { vi } from "vitest";

type FakeResponse = unknown | { status: number; body?: unknown } | ((request: Request) => unknown);
export type FakeRoutes = Record<string, FakeResponse>;

export const fakeMe = (needsReSignIn = false) => ({
  displayName: "Reid",
  version: "1.2.3",
  plex: { username: "reid", needsReSignIn },
});
const fakeMediaSource = {
  id: 1,
  url: "http://plex.local:32400",
  kind: "plex",
  needsSignIn: false,
  mirrorDirection: "off",
};

const defaultRoutes: FakeRoutes = {
  "GET /api/me": fakeMe(),
  "GET /api/media-sources": [fakeMediaSource],
  ...Object.fromEntries([1, 2, 3].map((id) => [`GET /api/media-sources/${id}/webhook`, { url: `https://app.example/api/webhooks/secret-${id}`, lastMessageAt: null }])),
  "GET /api/mirror/run": null,
  "GET /api/mirror/last-run": null,
  "GET /api/mirror/webhooks": { enabled: false },
  "GET /api/mirror/webhooks/last-failure": null,
  "GET /api/mirror/schedule": { enabled: false, timezone: "UTC", willRetry: false },
  "GET /api/backups": [],
  "GET /api/restore/plan": { status: 404, body: { error: "no_plan" } },
  "GET /api/restore/run": null,
  "GET /api/backups/daily": { enabled: true, timezone: "UTC" },
  "GET /api/backups/status": { run: null, unavailableMediaSources: [], failedTrackers: [] },
  "GET /api/trackers/anilist": { username: null, authorised: false, authorisationAvailable: true, previousUsername: null },
};

export interface FakeApi {
  requests: Request[];
  requestsTo(method: string, path: string): Request[];
}

function isStatusResponse(value: unknown): value is { status: number; body?: unknown } {
  return typeof value === "object" && value !== null && "status" in value && typeof value.status === "number";
}

export function installFakeApi(routes: FakeRoutes): FakeApi {
  const handlers = { ...defaultRoutes, ...routes };
  const api: FakeApi = {
    requests: [],
    requestsTo: (method, path) => api.requests.filter((r) => r.method === method && new URL(r.url).pathname === path),
  };

  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      // vitest's Request can't read jsdom's files
      const body = init?.body instanceof Blob ? await init.body.text() : init?.body;
      const request = new Request(new URL(String(input instanceof Request ? input.url : input), "http://localhost"), { ...init, body });
      api.requests.push(request);
      const key = `${request.method} ${new URL(request.url).pathname}`;
      if (!(key in handlers)) return Response.json({ error: `unhandled ${key}` }, { status: 501 });

      const route = handlers[key];
      const value = await (typeof route === "function" ? route(request) : route);
      if (isStatusResponse(value)) return Response.json(value.body ?? null, { status: value.status });
      return Response.json(value);
    }),
  );

  return api;
}
