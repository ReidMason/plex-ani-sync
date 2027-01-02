import { type UseQueryResult, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";

interface Run {
  kind: string;
  startedAt: string;
}

/** Follows a run this page didn't start, or started before the User left it, and says whether it ended without making its plan. */
export function useRunFromElsewhere<T extends Run>({ data, isPending }: UseQueryResult<T | null>, planKey: string, startedHere: boolean) {
  const queryClient = useQueryClient();
  const [madeNoPlan, setMadeNoPlan] = useState(false);
  const followed = useRef<Run | null>(null);
  const run = startedHere ? null : data;

  useEffect(() => {
    if (startedHere) followed.current = null;
    else if (run) followed.current = run;
    else if (run === null && followed.current) {
      const ended = followed.current;
      followed.current = null;
      void queryClient.refetchQueries({ queryKey: [planKey] }).then(() => {
        const plan = queryClient.getQueryData<{ madeAt: string } | null>([planKey]);
        setMadeNoPlan(ended.kind === "plan" && (!plan || new Date(plan.madeAt) < new Date(ended.startedAt)));
      });
    }
  }, [run, startedHere, planKey, queryClient]);

  return { kind: run?.kind, isPending, madeNoPlan, dismiss: () => setMadeNoPlan(false) };
}
