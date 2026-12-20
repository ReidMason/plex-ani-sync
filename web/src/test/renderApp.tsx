import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { App } from "@/App";
import { router } from "@/router";
import { type FakeRoutes, installFakeApi } from "@/test/fakeApi";

export async function renderApp(routes: FakeRoutes, path = "/") {
  const api = installFakeApi(routes);
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  await router.navigate({ to: path });
  render(
    <QueryClientProvider client={queryClient}>
      <App />
    </QueryClientProvider>,
  );
  return { api, user: userEvent.setup() };
}
