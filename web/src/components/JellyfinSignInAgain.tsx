import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { checkJellyfinServer, useLibraries } from "@/api";
import { JellyfinSignIn } from "@/components/JellyfinSignIn";
import { Alert, Button, Text } from "@reidmason/ui";

export function JellyfinSignInAgain({ mediaSourceId }: { mediaSourceId: number }) {
  const queryClient = useQueryClient();
  const [refreshing, setRefreshing] = useState(false);
  const check = useMutation({ mutationFn: checkJellyfinServer });
  // Clears the status if the server accepts the old sign-in after all.
  useLibraries(mediaSourceId);

  const finish = async () => {
    setRefreshing(true);
    queryClient.removeQueries({ queryKey: ["anime"] });
    void queryClient.resetQueries({ queryKey: ["libraries", mediaSourceId] });
    await queryClient.invalidateQueries({ queryKey: ["media-sources"] });
    check.reset();
    setRefreshing(false);
  };

  if (refreshing)
    return (
      <Text size="sm" tone="muted" role="status">
        Signed in. Loading libraries
      </Text>
    );
  return (
    <div className="flex flex-col gap-4">
      <Text size="sm" tone="muted">
        Jellyfin no longer accepts this sign-in. Your chosen libraries are kept when you sign in again.
      </Text>
      {check.isError && <Alert variant="destructive">{check.error.message}</Alert>}
      {check.data ? (
        <JellyfinSignIn
          target={{ mediaSourceId }}
          quickConnectEnabled={check.data.quickConnectEnabled}
          submitLabel="Sign in"
          onSignedIn={() => void finish()}
        />
      ) : (
        <Button size="sm" className="self-start" disabled={check.isPending} onClick={() => check.mutate({ mediaSourceId })}>
          {check.isPending ? "Checking server" : "Sign in again"}
        </Button>
      )}
    </div>
  );
}
