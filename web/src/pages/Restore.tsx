import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useId, useState } from "react";

import {
  type Backup,
  type MediaSource,
  type RestoreApproval,
  type RestoreEpisode,
  type RestoreApplied,
  type RestoreShow,
  type RestoreSkipped,
  type ServerRestorePlan,
  RestoreTargetUnavailable,
  applyRestorePlan,
  makeRestorePlan,
  useAniListStatus,
  useBackups,
  useMediaSources,
  useRestorePlan,
  useRestoreRun,
} from "@/api";
import { AppLink } from "@/components/AppLink";
import { MediaSourceKind, kindNames } from "@/components/MediaSourceKind";
import { Place } from "@/components/Place";
import { Time } from "@/components/Time";
import { countOf } from "@/format";
import { episodeCount } from "@/pages/Mirror";
import { AniListPlan, NotAuthorised, aniListPlanSummary } from "@/pages/RestoreAniList";
import { refreshSignIn } from "@/refresh";
import { tickOf } from "@/ticks";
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
  RadioGroup,
  RadioItem,
  SearchInput,
  Skeleton,
  SwapFade,
  Text,
  toast,
} from "@reidmason/ui";

const episodesOf = (shows: { episodes: RestoreEpisode[] }[]) => shows.flatMap((show) => show.episodes);

const idsOf = (shows: RestoreShow[]) => episodesOf(shows).map((e) => e.itemId);

const isDoubtful = (account: ServerRestorePlan["mediaSource"]["account"]) => account === "different" || account === "unknown";

interface Ticks {
  unticked: Set<string>;
  setTicked: (ids: string[], ticked: boolean) => void;
}

function useTicks({ additions, removals, account }: ServerRestorePlan["mediaSource"]): Ticks {
  const [unticked, setUnticked] = useState(() => new Set([...idsOf(removals), ...(isDoubtful(account) ? idsOf(additions) : [])]));
  return {
    unticked,
    setTicked: (ids, ticked) => {
      const changed = new Set(ids);
      setUnticked((prev) => (ticked ? new Set([...prev].filter((id) => !changed.has(id))) : new Set([...prev, ...changed])));
    },
  };
}

function Failures({ episodes }: { episodes: RestoreEpisode[] }) {
  const reasons = [...new Set(episodes.flatMap((e) => e.failure ?? []))];
  return reasons.map((reason) => (
    <Text key={reason} size="sm" className="pb-2 text-destructive">
      {countOf(episodeCount(episodes.filter((e) => e.failure === reason)), "episode")} not marked: {reason}
    </Text>
  ));
}

function Show({ show, value, ticks, disabled }: { show: RestoreShow; value: string; ticks: Ticks; disabled: boolean }) {
  const ids = idsOf([show]);
  return (
    <ListItem className="items-start gap-3">
      <Checkbox
        aria-label={show.title}
        className="mt-3"
        checked={tickOf(ids, ticks.unticked)}
        disabled={disabled}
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
        <Failures episodes={show.episodes} />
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
                  disabled={disabled}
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
  approval: Approval;
}

interface Approval {
  label: (episodes: string) => string;
  applying: boolean;
  onApprove: (itemIds: string[]) => void;
}

function Changes({ title, description, shows, matches, ticks, approval }: ChangesProps) {
  const heading = useId();
  if (shows.length === 0) return null;
  const shown = shows.map((show, i) => ({ show, key: String(i) })).filter(({ show }) => matches(show.title));
  const shownIds = idsOf(shown.map(({ show }) => show));
  const all = episodesOf(shows);
  const ticked = all.filter((e) => !ticks.unticked.has(e.itemId));
  const disabled = approval.applying;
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
      <Button size="sm" className="self-start" disabled={disabled || ticked.length === 0} loading={approval.applying} onClick={() => approval.onApprove(ticked.map((e) => e.itemId))}>
        {approval.label(countOf(episodeCount(ticked), "episode"))}
      </Button>
      {shown.length === 0 ? (
        <Text tone="muted">No changes match your search.</Text>
      ) : (
        <>
          <Checkbox
            label="Select all"
            checked={tickOf(shownIds, ticks.unticked)}
            disabled={disabled}
            onCheckedChange={(checked) => ticks.setTicked(shownIds, checked !== false)}
          />
          <Accordion type="multiple" className="border-0">
            <List>
              {shown.map(({ show, key }) => (
                <Show key={key} show={show} value={key} ticks={ticks} disabled={disabled} />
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

function AccountWarning({ account, target }: Pick<ServerRestorePlan["mediaSource"], "account" | "target">) {
  if (!isDoubtful(account)) return null;
  const madeWithAnother =
    target.kind === "plex"
      ? "This backup was made with another Plex account than the one you use now, so it can be someone else's history."
      : "This backup was made as another Jellyfin user than the one you're signed in as now, so it can be someone else's history.";
  return (
    <Alert variant="warning">
      {account === "different"
        ? madeWithAnother
        : "It isn't known which Plex account this backup was made with, or which one you use now, so it can be someone else's history."}{" "}
      Nothing is ticked to start with.
    </Alert>
  );
}

const serverName = ({ url, kind }: { url: string; kind: Backup["origin"]["kind"] }) => `${url} (${kindNames[kind]})`;

function OtherServerNotice({ plan: { backup, mediaSource } }: { plan: ServerRestorePlan }) {
  if (mediaSource.sameServer) return null;
  return (
    <Alert className="wrap-anywhere">
      {`The history in this backup is from ${serverName({ url: backup.origin.address, kind: backup.origin.kind })}. It would be written to another server, ${serverName(mediaSource.target)}, for the account you use there.`}
    </Alert>
  );
}

const originalServer = "original";

function TargetChoice({ sources, value, disabled, onChange }: { sources: MediaSource[]; value: string; disabled: boolean; onChange: (value: string) => void }) {
  const heading = useId();
  return (
    <div className="flex flex-col gap-2">
      <Heading id={heading} level={2} size={3}>
        Restore to
      </Heading>
      <RadioGroup aria-labelledby={heading} value={value} disabled={disabled} onValueChange={onChange}>
        <RadioItem value={originalServer} label="The server it was backed up from" description="Recognised by its own ID, at any address" />
        {sources.map((s) => (
          <RadioItem key={s.id} value={String(s.id)} label={<span className="break-all">{serverName(s)}</span>} />
        ))}
      </RadioGroup>
    </div>
  );
}

interface PlanProps {
  plan: ServerRestorePlan;
  applying: boolean;
  onApprove: (approval: RestoreApproval) => void;
}

function Plan({ plan, applying, onApprove }: PlanProps) {
  const { additions, removals, skipped, account, target, sameServer } = plan.mediaSource;
  const ticks = useTicks(plan.mediaSource);
  const [query, setQuery] = useState("");
  const searched = query.trim().toLowerCase();
  const matches = (title: string) => title.toLowerCase().includes(searched);
  const differs = additions.length + removals.length > 0;
  return (
    <>
      <OtherServerNotice plan={plan} />
      {differs && <AccountWarning account={account} target={target} />}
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
        description={`Watched in the backup, but not on the server now. Marking these as watched can also clear their resume positions on the server.${target.kind === "plex" ? " Plex will show these as watched today. AniList syncs use the real dates instead." : ""}`}
        shows={additions}
        matches={matches}
        ticks={ticks}
        approval={{
          label: (episodes) => `Mark ${episodes} as watched`,
          applying,
          onApprove: (itemIds) => onApprove({ planMadeAt: plan.madeAt, additions: itemIds }),
        }}
      />
      <Changes
        title="Mark as unwatched"
        description={`${sameServer ? "Watched since the backup." : "Watched on this server, but not in the backup of the other one, so it may be this server's own history."} Marking these as unwatched also clears their play dates, play counts and resume positions on the server. If Mirror copies from this server, its next run also marks them as unwatched on the others.`}
        shows={removals}
        matches={matches}
        ticks={ticks}
        approval={{
          label: (episodes) => `Mark ${episodes} as unwatched`,
          applying,
          onApprove: (itemIds) => onApprove({ planMadeAt: plan.madeAt, removals: itemIds }),
        }}
      />
      <Skipped skipped={skipped.filter((s) => matches(s.title))} searching={searched !== ""} />
    </>
  );
}

function planSummary({ additions, removals, skipped }: ServerRestorePlan["mediaSource"]) {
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

function Failed({ error }: { error: Error }) {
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

function announce({ plan, written, notNeeded, failed }: RestoreApplied, markedAs: "watched" | "unwatched") {
  if (plan.anilist) {
    const entries = (count: number) => countOf(count, "entry", "entries");
    if (written > 0) toast.success(`Restored ${entries(written)}`);
    if (notNeeded > 0) toast.info(`${entries(notNeeded)} ${notNeeded === 1 ? "was" : "were"} already as in the backup`);
    if (failed > 0) toast.error(`${entries(failed)} could not be restored`);
    return;
  }
  if (written > 0) toast.success(`Marked ${countOf(written, "episode")} as ${markedAs}`);
  if (notNeeded > 0) toast.info(`${countOf(notNeeded, "episode")} no longer needed marking`);
  if (failed > 0) toast.error(`${countOf(failed, "episode")} could not be marked`);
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
  const apply = useMutation({
    mutationFn: applyRestorePlan,
    onSuccess: (applied, { removals }) => {
      queryClient.setQueryData(["restore-plan"], applied.plan);
      announce(applied, removals ? "unwatched" : "watched");
    },
    onError: () => queryClient.invalidateQueries({ queryKey: ["restore-plan"] }),
    onSettled: () => {
      for (const key of ["restore-run", "backups", "backup-status", "anime", "mirror-records", "audit-records"]) void queryClient.invalidateQueries({ queryKey: [key] });
      refreshSignIn(queryClient);
    },
  });
  const elsewhere = useRunFromElsewhere(useRestoreRun(), "restore-plan", make.isPending || apply.isPending);
  const making = make.isPending || elsewhere.kind === "plan";
  const applying = apply.isPending || elsewhere.kind === "apply";
  const plan = stored.data;
  const chosen = backups.data?.find((b) => b.id === (backupId ?? plan?.backup.id));
  const ofAniList = chosen?.origin.kind === "anilist";
  const aniList = useAniListStatus();
  const authorised = aniList.data?.authorised === true;
  const listed = useMediaSources(true);
  const sources = listed.data ?? [];
  const planned = plan && plan.backup.id === chosen?.id && plan.mediaSource && !plan.mediaSource.sameServer ? String(plan.mediaSource.target.id) : originalServer;
  const [picked, setPicked] = useState<string>();
  const wanted = picked ?? planned;
  const targetId = sources.find((s) => String(s.id) === wanted)?.id;

  const approve = (approval: RestoreApproval) => {
    make.reset();
    elsewhere.dismiss();
    apply.mutate(approval);
  };

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="Restore" description="See what would bring a server or your AniList list back to a backup." />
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
              disabled={!chosen || stored.isPending || listed.isPending || elsewhere.isPending || applying || (ofAniList && !authorised)}
              loading={making}
              onClick={() => {
                elsewhere.dismiss();
                apply.reset();
                if (chosen) make.mutate({ backupId: chosen.id, mediaSourceId: ofAniList ? undefined : targetId });
              }}
            >
              {plan ? "Make a new plan" : "Make a plan"}
            </Button>
          </div>
          {chosen && !ofAniList && (
            <TargetChoice sources={sources} value={targetId === undefined ? originalServer : wanted} disabled={making || applying} onChange={setPicked} />
          )}
          {(ofAniList || plan?.anilist) && aniList.isSuccess && !authorised && <NotAuthorised />}
          {(making || applying) && (
            <Text role="status" size="sm">
              {making ? "Making a plan." : plan?.anilist ? "Backing up AniList, then restoring entries." : "Backing up the server, then marking the episodes you chose."} You can leave this page and it will carry on.
            </Text>
          )}
          {plan === null && !making && <Text tone="muted">No plan yet. Make one to see what would change.</Text>}
          <Text size="xs" tone="muted">
            {ofAniList
              ? "Making a plan only reads your list. AniList is backed up just before anything is changed."
              : "Making a plan only reads your server. The server is backed up just before anything is changed."}
          </Text>
        </CardContent>
      </Card>
      {stored.isError && <Alert variant="destructive">{stored.error.message}</Alert>}
      {backups.isError && <Alert variant="destructive">{backups.error.message}</Alert>}
      {elsewhere.madeNoPlan && !make.isError && <Alert variant="destructive">The last attempt ended without making a plan. Make a new one to see why.</Alert>}
      {make.isError && <Failed error={make.error} />}
      {apply.isError && <Failed error={apply.error} />}
      {plan && !making && (
        <SwapFade swapKey={plan.madeAt} className="flex flex-col gap-6">
          <div className="flex flex-col gap-1">
            <Text>
              Made <Time value={plan.madeAt} /> · {plan.anilist ? aniListPlanSummary(plan.anilist) : planSummary(plan.mediaSource)}
            </Text>
            <Text size="sm" tone="muted" className="wrap-anywhere">
              Would change <span className="font-mono">{plan.anilist ? plan.anilist.username : plan.mediaSource.target.url}</span>, from{" "}
              {(plan.anilist ? plan.anilist.account === "same" : plan.mediaSource.sameServer) ? "its backup" : `the backup of ${plan.backup.origin.address}`} made on{" "}
              {new Date(plan.backup.madeAt).toLocaleString()}
            </Text>
          </div>
          {plan.anilist ? (
            <AniListPlan key={plan.madeAt} plan={plan} applying={applying} authorised={authorised} onApprove={approve} />
          ) : (
            <Plan key={plan.madeAt} plan={plan} applying={applying} onApprove={approve} />
          )}
        </SwapFade>
      )}
    </div>
  );
}
