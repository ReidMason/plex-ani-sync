import "@testing-library/jest-dom/vitest";
import { cleanup } from "@testing-library/react";
import { toast } from "@reidmason/ui";
import { afterEach, beforeEach, vi } from "vitest";

// jsdom has no EventSource; the activity stream is not under test
class SilentEventSource {
  onmessage: ((event: MessageEvent) => void) | null = null;
  onerror: (() => void) | null = null;
  addEventListener() {}
  close() {}
}

class NoopResizeObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
}

beforeEach(() => {
  vi.stubGlobal("EventSource", SilentEventSource);
  // @reidmason/ui 0.3.0 observes element sizes; jsdom has no ResizeObserver
  vi.stubGlobal("ResizeObserver", NoopResizeObserver);
  // jsdom does not implement scrollTo
  window.scrollTo = () => {};
});

afterEach(() => {
  cleanup();
  // the toast store is a module singleton shared across tests
  toast.dismiss();
  vi.unstubAllGlobals();
});
