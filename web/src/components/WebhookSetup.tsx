import { Alert, Button, Collapsible, CollapsibleContent, CollapsibleTrigger, ConfirmDialog, DialogTrigger, Field, InlineCode, Input, Skeleton, Text, Textarea } from "@reidmason/ui";
import { type ReactNode, useId, useState } from "react";

import { type MediaSource, useReplaceWebhook, useWebhook } from "@/api";
import { jellyfinWebhookTemplate } from "@/components/jellyfinWebhookTemplate";
import { kindNames } from "@/components/MediaSourceKind";
import { Time } from "@/components/Time";

const setup: Record<MediaSource["kind"], { tells: string; needs: string; steps: ReactNode[] }> = {
  plex: {
    tells: "Plex can tell this app when you finish an episode.",
    needs: "The server's owner needs Plex Pass.",
    steps: ["In Plex, open your account settings and choose Webhooks.", "Choose Add Webhook, paste the address and save."],
  },
  jellyfin: {
    tells: "Jellyfin can tell this app when you finish an episode or mark one by hand.",
    needs: "Jellyfin needs its Webhook plugin, and only a Jellyfin administrator can set it up.",
    steps: [
      "Install Webhook from Jellyfin's plugin catalogue, then restart Jellyfin.",
      "In the plugin's settings, enter your Jellyfin address as Server Url.",
      "Choose Add Generic Destination and paste the address into Webhook Url.",
      "For Notification Type, tick only User Data Saved. For Item Type, tick only Episodes.",
      "For User Filter, tick your own Jellyfin user.",
      "Leave Send All Properties off, and turn on Do not send when message body is empty.",
      <>
        Choose Add Request Header, with the key <InlineCode>Content-Type</InlineCode> and the value <InlineCode>application/json</InlineCode>.
      </>,
      "Paste the template below into Template and save.",
    ],
  },
};

export function WebhookSetup({ source }: { source: MediaSource }) {
  const [open, setOpen] = useState(false);
  const webhook = useWebhook(source.id, { watching: open });
  const labelId = useId();
  const { tells, needs, steps } = setup[source.kind];

  return (
    <section aria-labelledby={labelId} className="flex flex-col gap-3">
      <p id={labelId} className="text-sm text-muted-foreground">
        Webhook
      </p>
      {webhook.isPending && <Skeleton role="status" aria-label="Loading the webhook" className="h-6 w-40" />}
      {webhook.isError && <Alert variant="destructive">{webhook.error.message}</Alert>}
      {webhook.data && (
        <>
          <Text size="sm">{webhook.data.lastMessageAt ? <>Last message: <Time value={webhook.data.lastMessageAt} /></> : "No message has arrived yet."}</Text>
          <Collapsible open={open} onOpenChange={setOpen}>
            <CollapsibleTrigger>Address and setup</CollapsibleTrigger>
            <CollapsibleContent>
              <div className="flex flex-col gap-4">
                <Text size="sm">
                  {tells} {needs}
                </Text>
                {webhook.data.url === null ? (
                  <Alert variant="warning">This address can't be read any more. Replace it, then paste the new one into {kindNames[source.kind]}.</Alert>
                ) : (
                  <Copyable label="Webhook address" value={webhook.data.url} hint="Keep it private. The server must be able to reach it." />
                )}
                <ol className="list-decimal space-y-2 pl-5 text-sm">
                  {steps.map((step, i) => (
                    <li key={i}>{step}</li>
                  ))}
                </ol>
                {source.kind === "jellyfin" && <Copyable label="Template" value={jellyfinWebhookTemplate} multiline />}
                <ReplaceAddress source={source} />
              </div>
            </CollapsibleContent>
          </Collapsible>
        </>
      )}
    </section>
  );
}

function Copyable({ label, value, hint, multiline = false }: { label: string; value: string; hint?: string; multiline?: boolean }) {
  const [result, setResult] = useState<"copied" | "failed">();
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value);
      setResult("copied");
    } catch {
      setResult("failed");
    }
  };
  const Control = multiline ? Textarea : Input;

  return (
    <div className="flex flex-col items-start gap-2">
      <Field label={label} hint={hint} className="w-full">
        <Control readOnly value={value} className="font-mono" onFocus={(e) => e.currentTarget.select()} />
      </Field>
      <div className="flex items-center gap-3">
        <Button variant="outline" size="sm" aria-label={`Copy ${label.toLowerCase()}`} onClick={() => void copy()}>
          Copy
        </Button>
        <Text size="sm" tone="muted" role="status">
          {result === "copied" && "Copied"}
          {result === "failed" && "Your browser didn't allow copying. Select the text and copy it yourself."}
        </Text>
      </div>
    </div>
  );
}

function ReplaceAddress({ source }: { source: MediaSource }) {
  const replace = useReplaceWebhook(source.id);
  return (
    <div className="flex flex-col items-start gap-3">
      <ConfirmDialog
        tone="destructive"
        title="Replace this webhook address?"
        description={`The old address stops working at once. Messages won't arrive until you paste the new one into ${kindNames[source.kind]}.`}
        confirmLabel="Replace address"
        // the failure is shown below; confirming must not throw
        onConfirm={() => replace.mutateAsync().then(() => {}, () => {})}
        trigger={
          <DialogTrigger asChild>
            <Button variant="outline" size="sm" disabled={replace.isPending}>
              Replace address
            </Button>
          </DialogTrigger>
        }
      />
      {replace.isError && <Alert variant="destructive">{replace.error.message}</Alert>}
    </div>
  );
}
