import { useQueryClient } from "@tanstack/react-query";

import type { Me } from "@/api";
import { usePlexSignIn } from "@/components/PlexSignIn";
import { refreshAll } from "@/refresh";
import { Banner, Button } from "@reidmason/ui";

export function ReSignInBanner({ plex }: { plex: Me["plex"] }) {
  const queryClient = useQueryClient();
  const signIn = usePlexSignIn(() => refreshAll(queryClient));
  if (!plex?.needsReSignIn) return null;
  return (
    <Banner
      variant="destructive"
      action={
        <Button disabled={signIn.isPending} onClick={() => signIn.mutate()}>
          {signIn.isPending ? "Waiting for Plex" : "Sign in to Plex"}
        </Button>
      }
    >
      {signIn.isError ? "Plex sign-in failed, try again" : "Plex rejected your sign-in. Sign in to Plex again to keep syncing."}
    </Banner>
  );
}
