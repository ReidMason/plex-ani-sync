import type { ReactNode } from "react";

import { Card, CardContent, Heading, Separator, Text } from "@reidmason/ui";

function StepProgress({ label, current, count }: { label: string; current: number; count: number }) {
  return (
    <ol className="flex gap-1.5" aria-label={label}>
      {Array.from({ length: count }, (_, i) => (
        <li
          key={i}
          aria-current={i + 1 === current ? "step" : undefined}
          className={`h-1 flex-1 rounded-full ${i + 1 <= current ? "bg-primary" : "bg-border"}`}
        />
      ))}
    </ol>
  );
}

export interface StepCardProps {
  progressLabel: string;
  step: number;
  stepCount: number;
  title: string;
  description: string;
  footer: ReactNode;
  children: ReactNode;
}

export function StepCard({ progressLabel, step, stepCount, title, description, footer, children }: StepCardProps) {
  return (
    <Card className="w-full max-w-lg">
      <CardContent className="flex flex-col gap-6">
        <StepProgress label={progressLabel} current={step} count={stepCount} />
        <div className="flex flex-col gap-1">
          <Text size="sm" tone="muted">
            Step {step} of {stepCount}
          </Text>
          <Heading level={1}>{title}</Heading>
          <Text tone="muted">{description}</Text>
        </div>
        {children}
        <Separator />
        <div className="flex items-center justify-between gap-3">{footer}</div>
      </CardContent>
    </Card>
  );
}
