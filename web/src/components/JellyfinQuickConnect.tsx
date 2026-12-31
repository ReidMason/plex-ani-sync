import { useQuery } from "@tanstack/react-query";
import { useEffect } from "react";

import { type JellyfinTarget, pollQuickConnect, QuickConnectDisabled, startQuickConnect } from "@/api";
import { Alert, Button, Skeleton, Text, TextLink } from "@reidmason/ui";

const pollIntervalMs = 2000;

function useQuickConnect(target: JellyfinTarget, onApproved: () => void) {
  const started = useQuery({
    queryKey: ["quick-connect", target],
    queryFn: () => startQuickConnect(target),
    retry: false,
    staleTime: Infinity,
    gcTime: 0,
  });
  const request = started.data?.request ?? "";
  const poll = useQuery({
    queryKey: ["quick-connect-poll", target, request],
    queryFn: ({ signal }) => pollQuickConnect(target, request, signal),
    enabled: request !== "",
    retry: false,
    gcTime: 0,
    refetchInterval: ({ state }) => (state.status === "error" || state.data === "approved" ? false : pollIntervalMs),
    refetchIntervalInBackground: true,
    refetchOnWindowFocus: ({ state }) => state.status !== "error",
  });
  const approved = poll.data === "approved";
  useEffect(() => {
    if (approved) onApproved();
  }, [approved, onApproved]);
  return { started, poll };
}

interface JellyfinQuickConnectProps {
  target: JellyfinTarget;
  serverUrl: string;
  onApproved: () => void;
  onDisabled: (explanation: string) => void;
}

export function JellyfinQuickConnect({ target, serverUrl, onApproved, onDisabled }: JellyfinQuickConnectProps) {
  const { started, poll } = useQuickConnect(target, onApproved);
  const error = started.error ?? poll.error;
  useEffect(() => {
    if (error instanceof QuickConnectDisabled) onDisabled(error.message);
  }, [error, onDisabled]);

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
        <TextLink
          className="self-start"
          href={`${serverUrl}/web/#/quickconnect?${new URLSearchParams({ code: started.data.code }).toString()}`}
          target="_blank"
          rel="noreferrer"
        >
          Open Quick Connect in Jellyfin
        </TextLink>
      )}
      {started.data && (
        <Text size="sm" tone="muted" role="status">
          {poll.data === "unreachable" ? "Can't reach the server right now. Still trying" : "Waiting for approval"}
        </Text>
      )}
    </div>
  );
}
