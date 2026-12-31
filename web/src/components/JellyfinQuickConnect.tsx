import { useQuery } from "@tanstack/react-query";
import { useEffect } from "react";

import { pollQuickConnect, startQuickConnect } from "@/api";
import { Alert, Button, Skeleton, Text } from "@reidmason/ui";

const pollIntervalMs = 2000;

function useQuickConnect(url: string, onApproved: () => void) {
  const started = useQuery({
    queryKey: ["quick-connect", url],
    queryFn: () => startQuickConnect(url),
    retry: false,
    staleTime: Infinity,
    gcTime: 0,
  });
  const request = started.data?.request ?? "";
  const poll = useQuery({
    queryKey: ["quick-connect-poll", url, request],
    queryFn: ({ signal }) => pollQuickConnect(url, request, signal),
    enabled: request !== "",
    retry: false,
    gcTime: 0,
    refetchInterval: ({ state }) => (state.status === "error" || state.data === "added" ? false : pollIntervalMs),
    refetchIntervalInBackground: true,
    refetchOnWindowFocus: ({ state }) => state.status !== "error",
  });
  const approved = poll.data === "added";
  useEffect(() => {
    if (approved) onApproved();
  }, [approved, onApproved]);
  return { started, poll };
}

export function JellyfinQuickConnect({ url, onApproved }: { url: string; onApproved: () => void }) {
  const { started, poll } = useQuickConnect(url, onApproved);
  const error = started.error ?? poll.error;

  if (error) {
    return (
      <div className="flex flex-col items-start gap-3">
        <Alert variant="destructive">{error.message}</Alert>
        <Button disabled={started.isFetching} onClick={() => void started.refetch()}>
          Get a new code
        </Button>
      </div>
    );
  }
  return (
    <div className="flex flex-col gap-3">
      <Text size="sm">In Jellyfin, open your user menu, choose Quick Connect and enter this code.</Text>
      {started.data ? (
        <output className="font-mono text-3xl font-semibold tracking-widest">{started.data.code}</output>
      ) : (
        <Skeleton className="h-9 w-40" role="status" aria-label="Getting a code" />
      )}
      {started.data && (
        <Text size="sm" tone="muted" role="status">
          {poll.data === "unreachable" ? "Can't reach the server right now. Still trying" : "Waiting for approval"}
        </Text>
      )}
    </div>
  );
}
