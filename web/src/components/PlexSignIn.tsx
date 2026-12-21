import { useMutation } from "@tanstack/react-query";
import { useEffect, useRef } from "react";

import { createPin, pollPin } from "@/api";
import { Alert, Button, Text } from "@reidmason/ui";

const pollIntervalMs = 2000;

export function usePlexSignIn(onLinked: () => void) {
  const controller = useRef<AbortController | null>(null);
  useEffect(() => () => controller.current?.abort(), []);
  const signIn = useMutation({
    mutationFn: async () => {
      controller.current?.abort();
      const { signal } = (controller.current = new AbortController());
      const popup = window.open("about:blank", "_blank");
      try {
        const pin = await createPin();
        if (popup) popup.location.href = pin.authUrl;
        else window.open(pin.authUrl, "_blank");
        while (!signal.aborted) {
          await new Promise((resolve) => setTimeout(resolve, pollIntervalMs));
          if (signal.aborted) return;
          if ((await pollPin(pin, signal)) === "linked") return;
        }
      } finally {
        popup?.close();
      }
    },
    onSuccess: () => {
      if (!controller.current?.signal.aborted) onLinked();
    },
  });

  return signIn;
}

export function PlexSignIn({ onLinked }: { onLinked: () => void }) {
  const signIn = usePlexSignIn(onLinked);

  return (
    <div className="flex flex-col items-start gap-3">
      <Button disabled={signIn.isPending} onClick={() => signIn.mutate()}>
        {signIn.isPending ? "Waiting for Plex" : "Sign in to Plex"}
      </Button>
      <Text size="sm" tone="muted">
        Plex opens in a new tab. This page continues automatically.
      </Text>
      {signIn.isError && <Alert variant="destructive">Plex sign-in failed, try again</Alert>}
    </div>
  );
}
