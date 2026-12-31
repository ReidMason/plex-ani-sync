import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useMemo, useState } from "react";

import { AppLink } from "@/components/AppLink";
import { Time } from "@/components/Time";
import { UnavailableWarning } from "@/components/UnavailableWarning";
import { changeNoun } from "@/format";
import { refreshSignIn } from "@/refresh";
import {
  type ApplyResult,
  type SyncPlan,
  applySync,
  syncNow,
  useAniListStatus,
  useHasAnimeLibraries,
  useStoredSyncPlan,
} from "@/api";
import {
  Alert,
  Badge,
  BulkHeader,
  Button,
  Card,
  CardContent,
  Chip,
  ChipGroup,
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
  TextLink,
  toast,
  useBulkSelection,
} from "@reidmason/ui";

const selectionId = (anilistId: number) => String(anilistId);

type Change = SyncPlan["changes"][number];

function seasonLabel({ seasons, runs }: Pick<Change, "seasons" | "runs">) {
  const name = (n: number) => (n === 0 ? "Specials" : `Season ${n}`);
  if (!runs) return seasons.map(name).join(", ");
  return runs
    .map((r) => {
      if (!r.partial) return name(r.season);
      return `${name(r.season)} ep ${r.first === r.last ? r.first : `${r.first}–${r.last}`}`;
    })
    .join(", ");
}

const statusLabels: Record<string, string> = {
  CURRENT: "Watching",
  COMPLETED: "Completed",
  DROPPED: "Dropped",
  PAUSED: "On hold",
  PLANNING: "Planning",
  REPEATING: "Rewatching",
};

function State({ state, proposed }: { state: Change["current"]; proposed?: boolean }) {
  if (!state) return <Badge size="sm">Not on list</Badge>;
  return (
    <Badge size="sm" variant={proposed ? "primary" : "neutral"}>
      {statusLabels[state.status] ?? state.status}, {state.progress} {state.progress === 1 ? "episode" : "episodes"}
    </Badge>
  );
}

function Plan({ plan, authorised, needsAuthorisation }: { plan: SyncPlan; authorised: boolean; needsAuthorisation: boolean }) {
  const [outcomes, setOutcomes] = useState<Record<number, ApplyResult>>({});
  const [retryAt, setRetryAt] = useState<string | null>(null);
  const [query, setQuery] = useState("");
  const matches = (title: string) => title.toLowerCase().includes(query.trim().toLowerCase());
  const [listing, setListing] = useState<"all" | "new" | "existing">("all");
  const [status, setStatus] = useState<string | null>(null);
  const statuses = [...new Set(plan.changes.map((c) => c.proposed.status))];
  const filtered = query.trim() !== "" || listing !== "all" || status !== null;
  const changes = plan.changes.filter(
    (c) =>
      outcomes[c.anilistId]?.result !== "synced" &&
      matches(c.title) &&
      (listing === "all" || (listing === "new") === (c.current === null)) &&
      (status === null || c.proposed.status === status),
  );
  const ids = useMemo(() => changes.map((c) => selectionId(c.anilistId)), [changes]);
  const selection = useBulkSelection(ids);
  const deselect = (anilistId: number) => {
    const id = selectionId(anilistId);
    if (selection.isSelected(id)) selection.toggle(id);
  };
  const apply = useMutation({
    mutationFn: (targets: Change[]) =>
      applySync(targets.map((c) => ({ anilistId: c.anilistId, status: c.proposed.status, progress: c.proposed.progress }))),
    onSuccess: ({ results, until }) => {
      setOutcomes((prev) => ({ ...prev, ...Object.fromEntries(results.map((r) => [r.anilistId, r])) }));
      setRetryAt(until ?? null);
      const synced = results.filter((r) => r.result === "synced").length;
      const failed = results.filter((r) => r.result === "failed").length;
      if (synced > 0) toast.success(`Synced ${synced} ${changeNoun(synced)} to AniList`);
      if (failed > 0) toast.error(`${failed} ${changeNoun(failed)} failed to sync`);
      for (const r of results) {
        if (r.result !== "not_attempted") deselect(r.anilistId);
      }
    },
  });
  const [syncing, setSyncing] = useState<"all" | "selected" | "row">("all");
  const busy = apply.isPending;
  const loadingFor = (from: typeof syncing) => busy && syncing === from;
  const error = apply.error?.message ?? null;
  const skipped = plan.skipped.filter((s) => matches(s.title));
  function sync(targets: Change[], from: "all" | "selected" | "row") {
    setSyncing(from);
    apply.mutate(targets);
  }

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-3">
        <SearchInput aria-label="Search shows" placeholder="Search shows" value={query} onChange={(e) => setQuery(e.target.value)} />
        {plan.changes.length > 0 && (
          <div className="flex flex-wrap items-center gap-2">
            <ChipGroup
              type="single"
              aria-label="Show"
              value={listing}
              onValueChange={(value) => setListing((value as typeof listing | undefined) ?? "all")}
            >
              <Chip value="all">All</Chip>
              <Chip value="new">New to list</Chip>
              <Chip value="existing">Already on list</Chip>
            </ChipGroup>
            {statuses.length > 1 && (
              <>
                <span aria-hidden className="mx-1 h-4 border-l border-border" />
                <ChipGroup type="single" aria-label="New status" value={status ?? undefined} onValueChange={(value) => setStatus(value ?? null)}>
                  {statuses.map((st) => (
                    <Chip key={st} value={st}>
                      {statusLabels[st] ?? st}
                    </Chip>
                  ))}
                </ChipGroup>
              </>
            )}
          </div>
        )}
      </div>
      <section className="flex flex-col gap-2">
        <div className="flex items-center justify-between gap-4">
          <Heading level={2} size={3}>Changes ({changes.length})</Heading>
          {changes.length > 0 && (
            <Button size="sm" disabled={!authorised || busy} loading={loadingFor("all")} onClick={() => sync(changes, "all")}>
              Sync all ({changes.length})
            </Button>
          )}
        </div>
        {needsAuthorisation && (
          <Alert variant="warning">
            Syncing is disabled until you <TextLink href="/auth/anilist/start?return=settings">authorise AniList</TextLink>.
          </Alert>
        )}
        {error && <Alert variant="destructive">{error}</Alert>}
        {changes.length === 0 ? (
          <Text tone="muted">
            {filtered ? "No changes match your search or filters." : "Nothing to change. AniList already matches your media sources."}
          </Text>
        ) : (
          <List
            header={
              <BulkHeader selection={selection} className="h-auto min-h-12 flex-wrap gap-y-1 py-2">
                <Button
                  size="sm"
                  variant="outline"
                  disabled={!authorised || busy}
                  loading={loadingFor("selected")}
                  onClick={() => sync(changes.filter((c) => selection.isSelected(selectionId(c.anilistId))), "selected")}
                >
                  Sync selected
                </Button>
              </BulkHeader>
            }
          >
            {changes.map((c) => {
              const outcome = outcomes[c.anilistId];
              return (
                <ListItem
                  key={c.anilistId}
                  className="items-start"
                  selected={selection.isSelected(selectionId(c.anilistId))}
                  onSelectedChange={() => selection.toggle(selectionId(c.anilistId))}
                  selectLabel={`Select ${c.title}`}
                >
                  <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                    <Text className="font-medium">
                      {c.title}
                      <Text as="span" tone="muted" className="font-normal">
                        {" · "}
                        <TextLink href={`https://anilist.co/anime/${c.anilistId}`} target="_blank" rel="noreferrer">
                          {seasonLabel(c)} ↗
                        </TextLink>
                      </Text>
                    </Text>
                    <p className="flex flex-wrap items-center gap-2">
                      <State state={c.current} />
                      <span aria-hidden className="text-muted-foreground">
                        →
                      </span>
                      <State state={c.proposed} proposed />
                    </p>
                    {outcome?.result === "failed" && <Alert variant="destructive">Failed: {outcome.reason}</Alert>}
                    {outcome?.result === "not_attempted" && (
                      <Alert variant="warning">
                        Not sent because AniList is busy.{" "}
                        {retryAt ? (
                          <>
                            Try again after <Time value={retryAt} />.
                          </>
                        ) : (
                          "Try again shortly."
                        )}
                      </Alert>
                    )}
                  </div>
                  <Button size="sm" variant="outline" disabled={!authorised || busy} loading={loadingFor("row") && apply.variables?.[0] === c} onClick={() => sync([c], "row")}>
                    Sync
                  </Button>
                </ListItem>
              );
            })}
          </List>
        )}
      </section>
      {skipped.length > 0 && (
        <Collapsible>
          <CollapsibleTrigger>Skipped ({skipped.length})</CollapsibleTrigger>
          <CollapsibleContent>
            <List>
              {skipped.map((s, i) => (
                <ListItem key={`${s.title}-${i}`} className="flex-col items-start gap-1">
                  <Text className="font-medium">{s.title}</Text>
                  <Alert variant="destructive">{s.reason}</Alert>
                </ListItem>
              ))}
            </List>
          </CollapsibleContent>
        </Collapsible>
      )}
    </div>
  );
}

export function Sync() {
  const queryClient = useQueryClient();
  const sync = useMutation({
    mutationFn: syncNow,
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["sync-plan"] }),
    onSettled: () => refreshSignIn(queryClient),
  });
  const stored = useStoredSyncPlan();
  const status = useAniListStatus();
  const hasAnimeLibraries = useHasAnimeLibraries();
  const noAnimeLibraries = hasAnimeLibraries === false;

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="Sync" description="Build a plan of what would change on AniList, then choose which changes to sync." />
      <Card size="sm">
        <CardContent className="flex flex-col gap-3">
          <div className="flex items-center justify-between gap-4">
            <div className="flex flex-col gap-0.5">
              <Heading level={2} size={3}>Plan</Heading>
              {stored.isPending ? (
                <Skeleton role="status" aria-label="Loading plan" className="h-6 w-64" />
              ) : stored.data ? (
                <Text tone="muted">
                  Built <Time value={stored.data.computedAt} /> · {stored.data.trigger} · {stored.data.written > 0 && `${stored.data.written} applied, `}
                  {stored.data.changes.length} to change, {stored.data.skipped.length} skipped
                </Text>
              ) : (
                stored.isSuccess && (
                  <Text tone="muted">No plan yet. Build one to see what would change on AniList.</Text>
                )
              )}
            </div>
            {stored.isPending ? (
              <Skeleton className="h-10 w-32" />
            ) : (
            <Button
              variant={stored.data ? "outline" : "primary"}
              disabled={noAnimeLibraries}
              loading={sync.isPending}
              onClick={() => sync.mutate()}
            >
              {stored.data ? "Refresh plan" : "Build sync plan"}
            </Button>
            )}
          </div>
          {noAnimeLibraries ? (
            <SwapFade swapKey="no-libraries">
              <Alert variant="warning">
                No libraries are marked as anime, so there is nothing to plan.{" "}
                <AppLink to="/media-sources">Choose anime libraries</AppLink>
              </Alert>
            </SwapFade>
          ) : (
            <Text size="xs" tone="muted">
              Building a plan only reads AniList. Nothing is written until you sync a change below.
            </Text>
          )}
        </CardContent>
      </Card>
      {sync.isError && <Alert variant="destructive">{sync.error.message}</Alert>}
      {stored.data && (
        <SwapFade swapKey="plan" className="flex flex-col gap-6">
      <UnavailableWarning sources={stored.data.unavailableMediaSources}>
        This plan only covers your other media sources. Changes to paused or dropped are held back until every source can be read.
      </UnavailableWarning>
      {stored.data?.notice === "not_authorised" && (
        <Alert variant="warning">
          The last scheduled sync could not write to AniList because it is not authorised, so it only refreshed this preview.{" "}
          <AppLink to="/settings">Authorise AniList</AppLink>
        </Alert>
      )}
      {stored.data && (stored.data.written > 0 || stored.data.failed.length > 0) && (
        <Alert variant={stored.data.failed.length > 0 ? "warning" : "success"}>
          Wrote {stored.data.written} changes to AniList.
          {stored.data.failed.length > 0 && ` Failed: ${stored.data.failed.map((f) => f.title).join(", ")}.`}
        </Alert>
      )}
          <Plan
            key={stored.data.computedAt}
            plan={stored.data}
            authorised={status.data?.authorised ?? false}
            needsAuthorisation={status.isSuccess && !status.data.authorised}
          />
        </SwapFade>
      )}
    </div>
  );
}
