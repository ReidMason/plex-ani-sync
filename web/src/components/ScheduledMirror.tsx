import { useMutation, useQueryClient } from "@tanstack/react-query";

import { setScheduledMirror, useScheduledMirror } from "@/api";
import { Time } from "@/components/Time";
import { Alert, Card, CardContent, Heading, Skeleton, Text, Toggle } from "@reidmason/ui";

export function ScheduledMirror({ isSettingUp }: { isSettingUp: boolean }) {
  const queryClient = useQueryClient();
  const scheduled = useScheduledMirror();
  const save = useMutation({
    mutationFn: setScheduledMirror,
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: ["mirror-run"] });
      return queryClient.invalidateQueries({ queryKey: ["mirror-schedule"] });
    },
  });

  return (
    <section aria-labelledby="scheduled-mirror">
      <Card size="sm">
        <CardContent className="flex flex-col gap-3">
          <div className="flex min-w-0 flex-col gap-0.5">
            <Heading level={2} size={3} id="scheduled-mirror">
              Scheduled mirror
            </Heading>
            <Text tone="muted">
              Does what Mirror now does every day at midnight{scheduled.data && ` (${scheduled.data.timezone})`}, after the daily backup and before the scheduled
              sync. Every change is applied without asking. Make a plan first to see what it would do.
            </Text>
          </div>
          {scheduled.isPending && <Skeleton role="status" aria-label="Loading scheduled mirror" className="h-6 w-56" />}
          {scheduled.data && (
            <label className="flex w-fit cursor-pointer items-center gap-3 text-sm has-[:disabled]:cursor-not-allowed">
              <Toggle
                checked={save.isPending ? save.variables : scheduled.data.enabled}
                disabled={save.isPending}
                onCheckedChange={(enabled) => save.mutate(enabled)}
              />
              Enable scheduled mirror
            </label>
          )}
          {scheduled.data?.nextRunAt && !save.isPending && (
            <Text size="sm">
              Next run <Time value={scheduled.data.nextRunAt} />
            </Text>
          )}
          {isSettingUp && (
            <Text role="status" size="sm">
              Reading your servers to remember what is watched now. Nothing is changed on them.
            </Text>
          )}
          {scheduled.isError && <Alert variant="destructive">{scheduled.error.message}</Alert>}
          {save.isError && <Alert variant="destructive">{save.error.message}</Alert>}
        </CardContent>
      </Card>
    </section>
  );
}
