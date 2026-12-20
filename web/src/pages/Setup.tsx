import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import type { ReactNode } from "react";

import { type MediaSource, useAniListStatus } from "@/api";
import { AddServer } from "@/components/AddServer";
import { AniListLink } from "@/components/AniListLink";
import { Brand } from "@/components/Brand";
import { PlexSignIn } from "@/components/PlexSignIn";
import { Button, Card, CardContent, Heading, List, ListItem, ListItemBody, ListItemLeading, StatusDot, Text } from "@reidmason/ui";
import { refreshAll } from "@/refresh";

const steps = ["Sign in to Plex", "Add a server", "Link AniList"];

function StepRail({ current }: { current: 1 | 2 | 3 }) {
  return (
    <ol className="flex items-center" aria-label="Setup progress">
      {steps.map((label, i) => {
        const n = i + 1;
        const done = n < current;
        const active = n === current;
        return (
          <li key={label} className="flex flex-1 items-center last:flex-none" aria-current={active ? "step" : undefined}>
            <span
              className={`flex size-8 shrink-0 items-center justify-center rounded-full border text-sm font-semibold ${
                done || active ? "border-primary bg-primary text-primary-foreground" : "border-border text-muted-foreground"
              }`}
            >
              {done ? "✓" : n}
            </span>
            <span className={`ml-3 text-sm font-medium ${active ? "text-foreground" : "text-muted-foreground"}`}>{label}</span>
            {n < steps.length && <span className={`mx-4 h-px flex-1 ${done ? "bg-primary" : "bg-border"}`} aria-hidden="true" />}
          </li>
        );
      })}
    </ol>
  );
}

function SetupFrame({ step, title, description, children }: { step: 1 | 2 | 3; title: string; description: string; children: ReactNode }) {
  return (
    <main className="flex min-h-screen flex-col items-center justify-center gap-8 p-6">
      <Brand />
      <Card className="w-full max-w-xl">
        <CardContent className="flex flex-col gap-6">
          <StepRail current={step} />
          <div className="flex flex-col gap-1">
            <Heading level={1}>{title}</Heading>
            <Text tone="muted">{description}</Text>
          </div>
          {children}
        </CardContent>
      </Card>
    </main>
  );
}

function CancelSetup() {
  const navigate = useNavigate();
  return (
    <div className="flex justify-end">
      <Button variant="outline" onClick={() => void navigate({ to: "/media-sources" })}>
        Cancel
      </Button>
    </div>
  );
}

export function SetupPlex() {
  const queryClient = useQueryClient();
  return (
    <SetupFrame step={1} title="Connect your Plex account" description="Plex Ani Sync reads your watch history through your Plex account.">
      <PlexSignIn onLinked={() => refreshAll(queryClient)} />
      <CancelSetup />
    </SetupFrame>
  );
}

export function SetupServers({ sources }: { sources: MediaSource[] }) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  return (
    <SetupFrame step={2} title="Add your Plex server" description="Enter the address of a server your Plex account can access.">
      {sources.length > 0 && (
        <List>
          {sources.map((s) => (
            <ListItem key={s.id}>
              <ListItemLeading>
                <StatusDot variant="success" role="img" aria-label="Connected" />
              </ListItemLeading>
              <ListItemBody className="font-mono text-sm break-all">{s.url}</ListItemBody>
            </ListItem>
          ))}
        </List>
      )}
      <AddServer onAdded={() => refreshAll(queryClient)} />
      <div className="flex justify-end gap-2">
        <Button variant="outline" onClick={() => void navigate({ to: sources.length === 0 ? "/media-sources" : "/" })}>
          Cancel
        </Button>
        <Button disabled={sources.length === 0} onClick={() => void navigate({ to: "/setup/anilist" })}>
          Continue
        </Button>
      </div>
    </SetupFrame>
  );
}

export function SetupAniList() {
  const navigate = useNavigate();
  const linked = useAniListStatus().data?.username;
  return (
    <SetupFrame
      step={3}
      title="Link your AniList account"
      description="Enter your public AniList username. Your anime list must be public so it can be read."
    >
      <AniListLink returnTo="setup" />
      <div className="flex justify-end gap-2">
        <Button variant="outline" onClick={() => void navigate({ to: "/setup/servers" })}>
          Back
        </Button>
        <Button variant="outline" onClick={() => void navigate({ to: "/" })}>
          Skip for now
        </Button>
        <Button disabled={!linked} onClick={() => void navigate({ to: "/" })}>
          Done
        </Button>
      </div>
    </SetupFrame>
  );
}
