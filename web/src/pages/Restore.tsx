import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useId, useState } from "react";

import {
  type Backup,
  type RestoreEpisode,
  type RestorePlan,
  type RestoreShow,
  type RestoreSkipped,
  RestoreTargetUnavailable,
  makeRestorePlan,
  useBackups,
  useRestorePlan,
  useRestoreRun,
} from "@/api";
import { AppLink } from "@/components/AppLink";
import { MediaSourceKind } from "@/components/MediaSourceKind";
import { Time } from "@/components/Time";
import { countOf } from "@/format";
import { Place, episodeCount, tickOf } from "@/pages/Mirror";
import { refreshSignIn } from "@/refresh";
import { useRunFromElsewhere } from "@/useRunFromElsewhere";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
  Alert,
  Button,
  Card,
  CardContent,
  Checkbox,
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
  Heading,
  List,
  ListItem,
  PageHeader,
  SearchInput,
  Skeleton,
  SwapFade,
  Text,
} from "@reidmason/ui";

const episodesOf = (shows: { episodes: RestoreEpisode[] }[]) => shows.flatMap((show) => show.episodes);

const idsOf = (shows: RestoreShow[]) => episodesOf(shows).map((e) => e.itemId);

interface Ticks {
  unticked: Set<string>;
  setTicked: (ids: string[], ticked: boolean) => void;
}

function useTicks({ additions, removals, account }: RestorePlan["mediaSource"]): Ticks {
  const [unticked, setUnticked] = useState(() => new Set([...idsOf(removals), ...(account === "same" ? [] : idsOf(additions))]));
  return {
    unticked,
    setTicked: (ids, ticked) => {
      const changed = new Set(ids);
      setUnticked((prev) => (ticked ? new Set([...prev].filter((id) => !changed.has(id))) : new Set([...prev, ...changed])));
    },
  };
}

function Show({ show, value, ticks }: { show: RestoreShow; value: string; ticks: Ticks }) {
  const ids = idsOf([show]);
  return (
    <ListItem className="items-start gap-3">
      <Checkbox
        aria-label={show.title}
        className="mt-3"
        checked={tickOf(ids, ticks.unticked)}
        onCheckedChange={(checked) => ticks.setTicked(ids, checked !== false)}
      />
      <AccordionItem value={value} className="min-w-0 flex-1">
        <AccordionTrigger>
          <span className="flex flex-wrap items-baseline gap-x-3 gap-y-1 whitespace-normal">
            {show.title}{" "}
            <Text as="span" size="sm" tone="muted" className="font-normal">
              {show.library} · {countOf(episodeCount(show.episodes), "episode")}
            </Text>
          </span>
        </AccordionTrigger>
        <AccordionContent>
          <ul className="flex flex-col gap-2 text-sm">
            {show.episodes.map((e) => (
              <li key={e.itemId}>
                <Checkbox
                  label={
                    <>
                      <Place episode={e} />
                      {e.lastPlayedAt && <span className="text-muted-foreground"> (last played {new Date(e.lastPlayedAt).toLocaleDateString()})</span>}
                    </>
                  }
                  checked={!ticks.unticked.has(e.itemId)}
                  onCheckedChange={(checked) => ticks.setTicked([e.itemId], checked !== false)}
                />
              </li>
            ))}
          </ul>
        </AccordionContent>
      </AccordionItem>
    </ListItem>
  );
}

interface ChangesProps {
  title: string;
  description: string;
  shows: RestoreShow[];
  matches: (title: string) => boolean;
  ticks: Ticks;
}

function Changes({ title, description, shows, matches, ticks }: ChangesProps) {
  const heading = useId();
  if (shows.length === 0) return null;
  const shown = shows.map((show, i) => ({ show, key: String(i) })).filter(({ show }) => matches(show.title));
  const shownIds = idsOf(shown.map(({ show }) => show));
  const all = episodesOf(shows);
  const ticked = all.filter((e) => !ticks.unticked.has(e.itemId));
  return (
    <section aria-labelledby={heading} className="flex flex-col gap-3">
      <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
        <Heading id={heading} level={2} size={3}>
          {title}
        </Heading>
        <Text size="sm" tone="muted">
          {episodeCount(ticked).toLocaleString()} of {countOf(episodeCount(all), "episode")} ticked
        </Text>
      </div>
      <Text size="sm" tone="muted">
        {description}
      </Text>
      {shown.length === 0 ? (
        <Text tone="muted">No changes match your search.</Text>
      ) : (
        <>
          <Checkbox label="Select all" checked={tickOf(shownIds, ticks.unticked)} onCheckedChange={(checked) => ticks.setTicked(shownIds, checked !== false)} />
          <Accordion type="multiple" className="border-0">
            <List>
              {shown.map(({ show, key }) => (
                <Show key={key} show={show} value={key} ticks={ticks} />
              ))}
            </List>
          </Accordion>
        </>
      )}
    </section>
  );
}

function Skipped({ skipped, searching }: { skipped: RestoreSkipped[]; searching: boolean }) {
  if (skipped.length === 0) return null;
  return (
    <Collapsible key={String(searching)} defaultOpen={searching}>
      <CollapsibleTrigger>Skipped ({countOf(episodeCount(skipped.flatMap((s) => s.episodes)), "episode")})</CollapsibleTrigger>
      <CollapsibleContent>
        <List>
          {skipped.map((s, i) => (
            <ListItem key={i} className="flex-col items-start gap-1">
              <Text className="font-medium">{s.title}</Text>
              <Text size="sm" tone="muted">
                {s.library}
              </Text>
              <Text size="sm">{s.reason}</Text>
              <ul className="flex flex-col gap-1 text-sm">
                {s.episodes.map((e, n) => (
                  <li key={n}>
                    <Place episode={e} />
                    {e.watched && <span className="text-muted-foreground"> (watched in the backup)</span>}
                  </li>
                ))}
              </ul>
            </ListItem>
          ))}
        </List>
      </CollapsibleContent>
    </Collapsible>
  );
}

function AccountWarning({ account }: Pick<RestorePlan["mediaSource"], "account">) {
  if (account === "same") return null;
  return (
    <Alert variant="warning">
      {account === "different"
        ? "This backup was made with another Plex account than the one you use now, so it can be someone else's history."
        : "It isn't known which Plex account this backup was made with, or which one you use now, so it can be someone else's history."}{" "}
      Nothing is ticked to start with.
    </Alert>
  );
}

function Plan({ plan }: { plan: RestorePlan }) {
  const { additions, removals, skipped, account } = plan.mediaSource;
  const ticks = useTicks(plan.mediaSource);
  const [query, setQuery] = useState("");
  const searched = query.trim().toLowerCase();
  const matches = (title: string) => title.toLowerCase().includes(searched);
  const differs = additions.length + removals.length > 0;
  return (
    <>
      {differs && <AccountWarning account={account} />}
      {differs && <Alert variant="info">Restoring isn't available yet, so this plan only shows what would change. What you tick isn't kept when you leave.</Alert>}
      {!differs && (
        <Text tone="muted">
          {skipped.length > 0 ? "Nothing to restore, apart from what was skipped." : "Nothing differs from this backup, so there is nothing to restore."}
        </Text>
      )}
      {(differs || skipped.length > 0) && (
        <SearchInput aria-label="Search shows" placeholder="Search shows" value={query} onChange={(e) => setQuery(e.target.value)} />
      )}
      <Changes
        title="Mark as watched"
        description="Watched in the backup, but not on the server now."
        shows={additions}
        matches={matches}
        ticks={ticks}
      />
      <Changes
        title="Mark as unwatched"
        description="Watched since the backup. Marking these as unwatched removes their play counts and dates from the server."
        shows={removals}
        matches={matches}
        ticks={ticks}
      />
      <Skipped skipped={skipped.filter((s) => matches(s.title))} searching={searched !== ""} />
    </>
  );
}

function planSummary({ additions, removals, skipped }: RestorePlan["mediaSource"]) {
  const added = countOf(episodeCount(episodesOf(additions)), "episode");
  const removed = countOf(episodeCount(episodesOf(removals)), "episode");
  const notMatched = countOf(episodeCount(skipped.flatMap((s) => s.episodes)), "episode");
  return `${added} to mark as watched, ${removed} to mark as unwatched, ${notMatched} skipped`;
}

function ChosenBackup({ backup }: { backup: Pick<Backup, "madeAt" | "origin"> }) {
  return (
    <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
      <MediaSourceKind kind={backup.origin.kind} />
      <span className="font-mono text-sm break-all">{backup.origin.address}</span>
      <Text as="span" size="sm" tone="muted">
        backed up <Time value={backup.madeAt} />
      </Text>
    </span>
  );
}

function FailedToMake({ error }: { error: Error }) {
  if (!(error instanceof RestoreTargetUnavailable)) return <Alert variant="destructive">{error.message}</Alert>;
  return (
    <Alert variant="destructive" className="wrap-anywhere">
      <span>
        {error.message} {error.unavailable.map((s) => `${s.url}: ${s.reason}.`).join(" ")}{" "}
        {error.unavailable.some((s) => s.needsSignIn) && <AppLink to="/media-sources">Sign in again</AppLink>}
      </span>
    </Alert>
  );
}

export function Restore({ backupId }: { backupId?: number }) {
  const queryClient = useQueryClient();
  const stored = useRestorePlan();
  const backups = useBackups();
  const make = useMutation({
    mutationFn: makeRestorePlan,
    onSuccess: (plan) => queryClient.setQueryData(["restore-plan"], plan),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: ["restore-run"] });
      refreshSignIn(queryClient);
    },
  });
  const elsewhere = useRunFromElsewhere(useRestoreRun(), "restore-plan", make.isPending);
  const making = make.isPending || elsewhere.kind === "plan";
  const plan = stored.data;
  const chosen = backups.data?.find((b) => b.id === (backupId ?? plan?.backup.id));

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="Restore" description="See what would bring a server back to a backup." />
      <Card size="sm">
        <CardContent className="flex flex-col gap-3">
          <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-3">
            <div className="flex min-w-0 flex-col gap-1">
              <Heading level={2} size={3}>
                From this backup
              </Heading>
              {(stored.isPending || backups.isPending) && <Skeleton role="status" aria-label="Loading backup" className="h-6 w-64 max-w-full" />}
              {chosen && <ChosenBackup backup={chosen} />}
              {stored.isSuccess && backups.isSuccess && <AppLink to="/backups">{chosen ? "Choose another backup" : "Choose a backup"}</AppLink>}
            </div>
            <Button
              variant={plan ? "outline" : "primary"}
              disabled={!chosen || stored.isPending || elsewhere.isPending}
              loading={making}
              onClick={() => {
                elsewhere.dismiss();
                if (chosen) make.mutate(chosen.id);
              }}
            >
              {plan ? "Make a new plan" : "Make a plan"}
            </Button>
          </div>
          {making && (
            <Text role="status" size="sm">
              Making a plan. You can leave this page and it will carry on.
            </Text>
          )}
          {plan === null && !making && <Text tone="muted">No plan yet. Make one to see what would change.</Text>}
          <Text size="xs" tone="muted">
            Making a plan only reads your server.
          </Text>
        </CardContent>
      </Card>
      {stored.isError && <Alert variant="destructive">{stored.error.message}</Alert>}
      {backups.isError && <Alert variant="destructive">{backups.error.message}</Alert>}
      {elsewhere.madeNoPlan && !make.isError && <Alert variant="destructive">The last attempt ended without making a plan. Make a new one to see why.</Alert>}
      {make.isError && <FailedToMake error={make.error} />}
      {plan && !making && (
        <SwapFade swapKey={plan.madeAt} className="flex flex-col gap-6">
          <div className="flex flex-col gap-1">
            <Text>
              Made <Time value={plan.madeAt} /> · {planSummary(plan.mediaSource)}
            </Text>
            <Text size="sm" tone="muted" className="wrap-anywhere">
              Would change <span className="font-mono">{plan.mediaSource.target.url}</span>, from its backup made on {new Date(plan.backup.madeAt).toLocaleString()}
            </Text>
          </div>
          <Plan key={plan.madeAt} plan={plan} />
        </SwapFade>
      )}
    </div>
  );
}
