import { useMutation, useQueryClient } from "@tanstack/react-query";

import { type WebhookFailure, setWebhookMirror, useScheduledMirror, useWebhookFailure, useWebhookMirror } from "@/api";
import { AppLink } from "@/components/AppLink";
import { Place } from "@/components/Place";
import { Time } from "@/components/Time";
import { Alert, Badge, Card, CardContent, Heading, Skeleton, Text, Toggle } from "@reidmason/ui";

function LastFailure({ failure }: { failure: WebhookFailure }) {
  return (
    <Alert variant="destructive" className="wrap-anywhere">
      <div className="flex flex-col gap-1">
        <Heading level={3} size={4}>
          Last change that failed
        </Heading>
        <Text size="sm">
          {failure.showTitle || "A show"}
          {failure.episode && (
            <>
              {" "}
              · <Place episode={failure.episode} />
            </>
          )}
          {failure.markAs === "unwatched" && (
            <>
              {" "}
              <Badge variant="warning">Mark unwatched</Badge>
            </>
          )}
        </Text>
        <Text size="sm">{failure.reason}</Text>
        <Text size="sm" tone="muted">
          {failure.mediaSource.url} · <Time value={failure.failedAt} />
        </Text>
      </div>
    </Alert>
  );
}

export function WebhookMirror() {
  const queryClient = useQueryClient();
  const webhook = useWebhookMirror();
  const scheduled = useScheduledMirror();
  const failure = useWebhookFailure();
  const save = useMutation({
    mutationFn: setWebhookMirror,
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: ["mirror-run"] });
      return queryClient.invalidateQueries({ queryKey: ["mirror-webhooks"] });
    },
  });

  return (
    <section aria-labelledby="webhook-mirror">
      <Card size="sm">
        <CardContent className="flex flex-col gap-3">
          <div className="flex min-w-0 flex-col gap-0.5">
            <Heading level={2} size={3} id="webhook-mirror">
              Webhook mirror
            </Heading>
            <Text tone="muted">
              Mirrors an episode soon after you finish or unwatch it, once its server sends a webhook message. Every change is applied without asking.{" "}
              <AppLink to="/media-sources">Set up webhooks</AppLink>
            </Text>
          </div>
          {webhook.isPending && <Skeleton role="status" aria-label="Loading webhook mirror" className="h-6 w-56" />}
          {webhook.data && (
            <label className="flex w-fit cursor-pointer items-center gap-3 text-sm has-[:disabled]:cursor-not-allowed">
              <Toggle
                checked={save.isPending ? save.variables : webhook.data.enabled}
                disabled={save.isPending}
                onCheckedChange={(enabled) => save.mutate(enabled)}
              />
              Enable webhook mirror
            </label>
          )}
          {webhook.data?.enabled && scheduled.data?.enabled === false && (
            <Alert variant="info">
              Missed messages, failed changes and episodes marked by hand on Plex wait until you use Mirror now. Turn on the scheduled mirror too, so they are
              picked up every night.
            </Alert>
          )}
          {failure.data && <LastFailure failure={failure.data} />}
          {failure.isError && <Alert variant="destructive">{failure.error.message}</Alert>}
          {webhook.isError && <Alert variant="destructive">{webhook.error.message}</Alert>}
          {save.isError && <Alert variant="destructive">{save.error.message}</Alert>}
        </CardContent>
      </Card>
    </section>
  );
}
