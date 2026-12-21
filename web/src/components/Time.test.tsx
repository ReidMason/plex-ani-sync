import { render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";

import { TooltipProvider } from "@reidmason/ui";

import { Time } from "@/components/Time";

afterEach(() => vi.useRealTimers());

it.each([
  ["2025-03-02T09:59:50Z", "just now"],
  ["2025-03-02T09:00:00Z", "1 hour ago"],
  ["2025-03-02T10:30:00Z", "in 30 minutes"],
  ["2025-03-01T10:00:00Z", "yesterday"],
])("renders %s as %s", (value, text) => {
  vi.useFakeTimers({ now: new Date("2025-03-02T10:00:00Z") });
  render(
    <TooltipProvider>
      <Time value={value} />
    </TooltipProvider>,
  );
  expect(screen.getByText(text)).toBeInTheDocument();
});
