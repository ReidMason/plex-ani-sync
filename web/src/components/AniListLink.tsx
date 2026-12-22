import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";

import { linkAniList, unlinkAniList, useAniListStatus } from "@/api";
import { AniListSetupNotice } from "@/components/AniListSetupNotice";
import { Alert, Button, Field, Input, Skeleton, SwapFade, Text, TextLink } from "@reidmason/ui";

const outcomeMessages: Record<string, string> = {
  denied: "AniList authorisation was denied. Your Tracker is unchanged",
  invalid: "AniList authorisation could not be verified. Your Tracker is unchanged. Try again",
  failed: "Could not complete authorisation with AniList. Your Tracker is unchanged. Try again",
};

function outcomeFromUrl(): { message: string; error: boolean } | null {
  const url = new URL(window.location.href);
  const result = url.searchParams.get("anilist");
  if (result === null) return null;
  url.searchParams.delete("anilist");
  window.history.replaceState(window.history.state, "", url);
  if (result === "authorised") return { message: "Authorised on AniList", error: false };
  const message = outcomeMessages[result];
  return message ? { message, error: true } : null;
}

export function AniListLink({ returnTo, guided = false }: { returnTo: "setup" | "settings"; guided?: boolean }) {
  const queryClient = useQueryClient();
  const current = useAniListStatus();
  const [username, setUsername] = useState("");
  const [outcome] = useState(outcomeFromUrl);
  const [previous, setPrevious] = useState<string | null>(null);
  const reportedPrevious = current.data?.previousUsername;
  useEffect(() => {
    if (reportedPrevious) setPrevious(reportedPrevious);
  }, [reportedPrevious]);
  const refresh = () => queryClient.invalidateQueries({ queryKey: ["anilist"] });
  const link = useMutation({
    mutationFn: () => linkAniList(username.trim()),
    onSuccess: () => {
      setUsername("");
      return refresh();
    },
  });
  const unlink = useMutation({ mutationFn: unlinkAniList, onSuccess: refresh });
  const revokeHint = (
    <Text size="xs" tone="muted">
      To also revoke access on AniList, visit{" "}
      <TextLink href="https://anilist.co/settings/apps" target="_blank" rel="noreferrer">
        anilist.co/settings/apps
      </TextLink>
      .
    </Text>
  );
  const linked = current.data?.username;
  const authorised = current.data?.authorised ?? false;
  const canAuthorise = current.data?.authorisationAvailable ?? false;

  const errors = (
    <>
      {link.isError && <Alert variant="destructive">{link.error.message}</Alert>}
      {unlink.isError && <Alert variant="destructive">{unlink.error.message}</Alert>}
    </>
  );
  const outcomeNotices = (
    <>
      {outcome && <Alert variant={outcome.error ? "destructive" : "success"}>{outcome.message}</Alert>}
      {previous && outcome && !outcome.error && (
        <Text size="sm" tone="muted">
          Your username changed from {previous} to the authorised account
        </Text>
      )}
    </>
  );

  if (current.isPending) {
    return (
      <SwapFade swapKey="loading" role="status" aria-label="Loading AniList account" className="flex flex-col gap-3">
        <Skeleton className="h-8 w-full" />
        <Skeleton className="h-4 w-72" />
        <Skeleton className="h-10 w-48" />
        <Skeleton className="h-[66px] w-full" />
      </SwapFade>
    );
  }

  if (guided) {
    return (
      <SwapFade swapKey="ready" className="flex flex-col gap-4">
        {outcomeNotices}
        {linked ? (
          <>
            <div className="flex items-center justify-between gap-3">
              <p className="text-sm">
                {authorised ? "Authorised as" : "Linked as"} <span className="font-medium">{linked}</span>
              </p>
              <Button variant="ghost" size="sm" disabled={unlink.isPending} onClick={() => unlink.mutate()}>
                Remove
              </Button>
            </div>
            {canAuthorise && (
              <div className="flex flex-col items-start gap-2">
                <Button asChild variant={authorised ? "outline" : "primary"}>
                  <a href={`/auth/anilist/start?return=${returnTo}`}>{authorised ? "Re-authorise on AniList" : "Authorise on AniList"}</a>
                </Button>
                {!authorised && (
                  <Text size="sm" tone="muted">
                    Authorise so syncing can update your list.
                  </Text>
                )}
              </div>
            )}
          </>
        ) : (
          <>
            <form
              className="flex flex-col gap-2"
              onSubmit={(e) => {
                e.preventDefault();
                link.mutate();
              }}
            >
              <Field label="AniList username">
                <div className="flex flex-col gap-2 sm:flex-row">
                  <Input value={username} onChange={(e) => setUsername(e.target.value)} />
                  <Button type="submit" disabled={link.isPending || username.trim() === ""} className="shrink-0">
                    {link.isPending ? "Checking username" : "Link"}
                  </Button>
                </div>
              </Field>
            </form>
            {unlink.isSuccess && (
              <div className="flex flex-col gap-1">
                <Text size="sm" tone="muted">
                  AniList Tracker removed
                </Text>
                {revokeHint}
              </div>
            )}
          </>
        )}
        {errors}
        {current.data && !canAuthorise && <AniListSetupNotice />}
      </SwapFade>
    );
  }

  return (
    <SwapFade swapKey="ready" className="flex flex-col gap-3">
      {outcome && <Alert variant={outcome.error ? "destructive" : "success"}>{outcome.message}</Alert>}
      {previous && outcome && !outcome.error && (
        <Text size="sm" tone="muted">
          Your username changed from {previous} to the authorised account
        </Text>
      )}
      {linked && (
        <div className="flex flex-col gap-3">
          <div className="flex items-center justify-between gap-3">
            <p className="text-sm">
              {authorised ? "Authorised as" : "Linked as"} <span className="font-medium">{linked}</span>
            </p>
            <Button variant="outline" size="sm" disabled={unlink.isPending} onClick={() => unlink.mutate()}>
              Remove
            </Button>
          </div>
          {!authorised && <Text size="sm" tone="muted">
              Authorise to enable syncing
            </Text>}
          {revokeHint}
        </div>
      )}
      {!linked && unlink.isSuccess && (
        <div className="flex flex-col gap-1">
          <Text size="sm" tone="muted">
            AniList Tracker removed
          </Text>
          {revokeHint}
        </div>
      )}
      {current.data && !canAuthorise && <AniListSetupNotice />}
      {canAuthorise && (
        <Button asChild variant={authorised ? "outline" : "primary"} className="self-start">
          <a href={`/auth/anilist/start?return=${returnTo}`}>{authorised ? "Re-authorise on AniList" : "Authorise on AniList"}</a>
        </Button>
      )}
      <form
        className="flex flex-col gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          link.mutate();
        }}
      >
        <Field label={linked ? "Change AniList username" : "AniList username"}>
          <div className="flex flex-col gap-2 sm:flex-row">
            <Input placeholder={linked ?? undefined} value={username} onChange={(e) => setUsername(e.target.value)} />
            <Button type="submit" disabled={link.isPending || username.trim() === ""} className="shrink-0">
              {link.isPending ? "Checking username" : linked ? "Change" : "Link"}
            </Button>
          </div>
        </Field>
        {link.isError && <Alert variant="destructive">{link.error.message}</Alert>}
        {unlink.isError && <Alert variant="destructive">{unlink.error.message}</Alert>}
      </form>
    </SwapFade>
  );
}
