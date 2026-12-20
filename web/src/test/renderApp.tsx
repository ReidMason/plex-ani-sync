import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";

import { type FakeRoutes, installFakeApi } from "@/test/fakeApi";

export async function renderApp(routes: FakeRoutes = {}, path = "/") {
  vi.resetModules();
  const { App } = await import("@/App");
  const { router } = await import("@/router");
  const api = installFakeApi(routes);
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  router.history.replace(path);
  render(
    <QueryClientProvider client={queryClient}>
      <App />
    </QueryClientProvider>,
  );
  await router.navigate({ to: path });
  return { api, user: userEvent.setup() };
}
