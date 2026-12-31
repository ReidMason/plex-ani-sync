import { Link } from "@tanstack/react-router";

import { type Kind, KindLogo, kindNames } from "@/components/MediaSourceKind";

const kindDescriptions: Record<Kind, string> = {
  plex: "Sign in with your Plex account, then pick from its servers.",
  jellyfin: "Enter your server's address, then approve a code or use your password.",
};

export function KindChoices({ to }: { to: "/media-sources/add" | "/setup/connect" }) {
  return (
    <ul className="flex flex-col gap-3">
      {(["plex", "jellyfin"] as const).map((kind) => (
        <li key={kind}>
          <Link
            to={to}
            search={{ kind }}
            aria-label={kindNames[kind]}
            aria-describedby={`${kind}-description`}
            className="flex items-center gap-4 rounded-lg border p-4 outline-none transition-colors hover:border-primary hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring"
          >
            <KindLogo kind={kind} />
            <span className="flex flex-col">
              <span className="font-medium">{kindNames[kind]}</span>
              <span id={`${kind}-description`} className="text-sm text-muted-foreground">
                {kindDescriptions[kind]}
              </span>
            </span>
          </Link>
        </li>
      ))}
    </ul>
  );
}

export function connectStep(kind: Kind, plexLinked: boolean): { title: string; description: string } {
  if (kind === "jellyfin") return { title: "Connect to Jellyfin", description: "Enter your server's address, then sign in." };
  if (!plexLinked) return { title: "Sign in to Plex", description: "Your Plex account lists the servers you can add." };
  return { title: "Choose your Plex servers", description: "Tick each server you want to read your watch history from." };
}
