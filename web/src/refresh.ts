import type { QueryClient } from "@tanstack/react-query";

export function refreshSignIn(queryClient: QueryClient) {
  void queryClient.invalidateQueries({ queryKey: ["me"] });
  void queryClient.invalidateQueries({ queryKey: ["media-sources"] });
}

export function refreshAll(queryClient: QueryClient) {
  refreshSignIn(queryClient);
  void queryClient.invalidateQueries({ queryKey: ["libraries"] });
}
