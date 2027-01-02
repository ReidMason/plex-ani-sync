import { useId, useState } from "react";

import type { AniListRestorePlan, EntryChange, RestoreApproval } from "@/api";
import { AppLink } from "@/components/AppLink";
import { entryFieldLabels, entryFieldText, heldFields } from "@/entryValues";
import { countOf } from "@/format";
import { tickOf } from "@/pages/Mirror";
import {
  Alert,
  Button,
  Checkbox,
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
  Heading,
  List,
  ListItem,
  SearchInput,
  Text,
} from "@reidmason/ui";

const entryCount = (count: number) => countOf(count, "entry", "entries");

const losesSomething = (e: EntryChange) => e.restored === null || e.removes.length > 0;

/** Differs once a failed change would lose something, so that it doesn't stay ticked. */
const tickId = (e: EntryChange) => `${losesSomething(e) ? "lose" : "add"} ${e.mediaId}`;

export function aniListPlanSummary({ entries, skipped }: AniListRestorePlan["anilist"]) {
  const losing = entries.filter(losesSomething).length;
  return `${entryCount(entries.length - losing)} to add back, ${entryCount(losing)} to overwrite or delete, ${entryCount(skipped.length)} skipped`;
}

export function NotAuthorised() {
  return (
    <Alert variant="warning">
      <span>
        AniList must be authorised before it can be restored, so that private entries and notes are seen and your list can be changed.{" "}
        <AppLink to="/settings">Authorise AniList</AppLink>
      </span>
    </Alert>
  );
}

function Values({ entry }: { entry: EntryChange }) {
  const { current, restored, changes, removes } = entry;
  const only = current && restored ? null : (restored ?? current);
  const rows = only
    ? heldFields(only).map((field) => ({ field, text: entryFieldText(only, field), loses: false }))
    : changes.map((field) => ({ field, text: `${entryFieldText(current!, field)} → ${entryFieldText(restored!, field)}`, loses: removes.includes(field) }));
  return (
    <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 text-sm">
      {rows.map(({ field, text, loses }) => (
        <div key={field} className="col-span-2 grid grid-cols-subgrid">
          <dt className="text-muted-foreground">{entryFieldLabels[field]}</dt>
          <dd className={`wrap-anywhere whitespace-pre-wrap ${loses ? "text-destructive" : ""}`}>{text}</dd>
        </div>
      ))}
    </dl>
  );
}

function Entry({ entry, ticked, disabled, onTick }: { entry: EntryChange; ticked: boolean; disabled: boolean; onTick: (ticked: boolean) => void }) {
  return (
    <ListItem className="items-start gap-3">
      <Checkbox aria-label={entry.title} className="mt-0.5" checked={ticked} disabled={disabled} onCheckedChange={(checked) => onTick(checked !== false)} />
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <Text className="font-medium">{entry.title}</Text>
        {entry.current === null && (
          <Text size="sm" tone="muted">
            Not on your list now
          </Text>
        )}
        {entry.restored === null && (
          <Text size="sm" className="text-destructive">
            Added since the backup. It would be deleted from your list, with everything on it:
          </Text>
        )}
        <Values entry={entry} />
        {entry.notRestorable?.map((reason) => (
          <Text key={reason} size="sm" tone="muted">
            Can't be restored: {reason}
          </Text>
        ))}
        {entry.failure && (
          <Text size="sm" className="text-destructive">
            {entry.failure}
          </Text>
        )}
      </div>
    </ListItem>
  );
}

interface ChangesProps {
  title: string;
  description: string;
  action: string;
  entries: EntryChange[];
  matches: (title: string) => boolean;
  isTicked: (e: EntryChange) => boolean;
  onTick: (entries: EntryChange[], ticked: boolean) => void;
  applying: boolean;
  authorised: boolean;
  onApprove: (mediaIds: number[]) => void;
}

function Changes({ title, description, action, entries, matches, isTicked, onTick, applying, authorised, onApprove }: ChangesProps) {
  const heading = useId();
  if (entries.length === 0) return null;
  const shown = entries.filter((e) => matches(e.title));
  const ticked = entries.filter(isTicked);
  const unticked = new Set(entries.filter((e) => !isTicked(e)).map(tickId));
  return (
    <section aria-labelledby={heading} className="flex flex-col gap-3">
      <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
        <Heading id={heading} level={2} size={3}>
          {title}
        </Heading>
        <Text size="sm" tone="muted">
          {ticked.length.toLocaleString()} of {entryCount(entries.length)} ticked
        </Text>
      </div>
      <Text size="sm" tone="muted">
        {description}
      </Text>
      <Button
        size="sm"
        className="self-start"
        disabled={applying || !authorised || ticked.length === 0}
        loading={applying}
        onClick={() => onApprove(ticked.map((e) => e.mediaId))}
      >
        {action} {entryCount(ticked.length)}
      </Button>
      {shown.length === 0 ? (
        <Text tone="muted">No changes match your search.</Text>
      ) : (
        <>
          <Checkbox
            label="Select all"
            checked={tickOf(shown.map(tickId), unticked)}
            disabled={applying}
            onCheckedChange={(checked) => onTick(shown, checked !== false)}
          />
          <List>
            {shown.map((e) => (
              <Entry key={e.mediaId} entry={e} ticked={isTicked(e)} disabled={applying} onTick={(checked) => onTick([e], checked)} />
            ))}
          </List>
        </>
      )}
    </section>
  );
}

function Skipped({ skipped, searching }: { skipped: AniListRestorePlan["anilist"]["skipped"]; searching: boolean }) {
  if (skipped.length === 0) return null;
  return (
    <Collapsible key={String(searching)} defaultOpen={searching}>
      <CollapsibleTrigger>Skipped ({entryCount(skipped.length)})</CollapsibleTrigger>
      <CollapsibleContent>
        <List>
          {skipped.map((e) => (
            <ListItem key={e.mediaId} className="flex-col items-start gap-1">
              <Text className="font-medium">{e.title}</Text>
              <Text size="sm">{e.reason}</Text>
            </ListItem>
          ))}
        </List>
      </CollapsibleContent>
    </Collapsible>
  );
}

interface AniListPlanProps {
  plan: AniListRestorePlan;
  applying: boolean;
  authorised: boolean;
  onApprove: (approval: RestoreApproval) => void;
}

export function AniListPlan({ plan, applying, authorised, onApprove }: AniListPlanProps) {
  const { username, account, incompleteReason, entries, skipped } = plan.anilist;
  const [chosen, setChosen] = useState<Record<string, boolean>>({});
  const [query, setQuery] = useState("");
  const searched = query.trim().toLowerCase();
  const matches = (title: string) => title.toLowerCase().includes(searched);
  const shared = {
    matches,
    applying,
    authorised,
    isTicked: (e: EntryChange) => chosen[tickId(e)] ?? (account === "same" && !losesSomething(e)),
    onTick: (changed: EntryChange[], ticked: boolean) => setChosen((prev) => ({ ...prev, ...Object.fromEntries(changed.map((e) => [tickId(e), ticked])) })),
    onApprove: (mediaIds: number[]) => onApprove({ planMadeAt: plan.madeAt, entries: mediaIds }),
  };
  return (
    <>
      {account === "different" && (
        <Alert variant="warning" className="wrap-anywhere">
          {`This backup is of ${plan.backup.origin.address}, but would be restored to ${username}. Nothing is ticked to start with, and entries that only ${username} has are left alone.`}
        </Alert>
      )}
      {incompleteReason && (
        <Alert variant="warning">{`This backup is incomplete. ${incompleteReason.replace(/\.$/, "")}. Restoring it deletes nothing, and clears nothing it may not have seen.`}</Alert>
      )}
      {entries.length > 0 ? (
        <Alert>
          AniList may post these changes to your activity feed, where your followers can see them. To avoid that, turn off list activity in your AniList
          settings first. This app doesn't change your AniList settings.
        </Alert>
      ) : (
        <Text tone="muted">
          {skipped.length > 0 ? "Nothing to restore, apart from what was skipped." : "Nothing differs from this backup, so there is nothing to restore."}
        </Text>
      )}
      {entries.length + skipped.length > 0 && (
        <SearchInput aria-label="Search entries" placeholder="Search entries" value={query} onChange={(e) => setQuery(e.target.value)} />
      )}
      <Changes
        title="Add back"
        description="Nothing on your list is lowered, cleared or overwritten by these."
        action="Add back"
        entries={entries.filter((e) => !losesSomething(e))}
        {...shared}
      />
      <Changes
        title="Overwrite or delete"
        description="These replace, lower or clear something that is on your list now, which is shown in red."
        action="Overwrite or delete"
        entries={entries.filter(losesSomething)}
        {...shared}
      />
      <Skipped skipped={skipped.filter((e) => matches(e.title))} searching={searched !== ""} />
    </>
  );
}
