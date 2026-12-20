import { useQueryClient } from "@tanstack/react-query";

import type { Me } from "@/api";
import { PlexSignIn } from "@/components/PlexSignIn";
import { refreshAll } from "@/refresh";
import { Banner } from "@reidmason/ui";

export function ReSignInBanner({ me }: { me: Me }) {
  const queryClient = useQueryClient();
  if (!me.plex?.needsReSignIn) return null;
  return (
    <Banner
      variant="destructive"
      className="mb-8"
      action={<PlexSignIn onLinked={() => refreshAll(queryClient)} />}
    >
      Plex rejected your sign-in. Sign in to Plex again to keep syncing.
    </Banner>
  );
}
