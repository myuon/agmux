import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { startDiffPolling } from "./useSessionDiff";

// Minimal document stub: visibilityState + visibilitychange events.
function stubDocument() {
  const target = new EventTarget();
  const doc = Object.assign(target, { visibilityState: "visible" as "visible" | "hidden" });
  vi.stubGlobal("document", doc);
  return {
    setHidden(hidden: boolean) {
      doc.visibilityState = hidden ? "hidden" : "visible";
      target.dispatchEvent(new Event("visibilitychange"));
    },
  };
}

describe("startDiffPolling", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it("loads immediately and then every interval", () => {
    stubDocument();
    const load = vi.fn();
    const stop = startDiffPolling(load, 1000);
    expect(load).toHaveBeenCalledTimes(1);
    vi.advanceTimersByTime(3000);
    expect(load).toHaveBeenCalledTimes(4);
    stop();
  });

  it("stops polling once stopped (diff view closed)", () => {
    stubDocument();
    const load = vi.fn();
    const stop = startDiffPolling(load, 1000);
    stop();
    vi.advanceTimersByTime(5000);
    expect(load).toHaveBeenCalledTimes(1);
  });

  it("pauses while the tab is hidden and refreshes once on resume", () => {
    const doc = stubDocument();
    const load = vi.fn();
    const stop = startDiffPolling(load, 1000);
    doc.setHidden(true);
    vi.advanceTimersByTime(5000);
    expect(load).toHaveBeenCalledTimes(1);
    doc.setHidden(false);
    expect(load).toHaveBeenCalledTimes(2);
    vi.advanceTimersByTime(1000);
    expect(load).toHaveBeenCalledTimes(3);
    stop();
  });

  it("does not fire after stop even on visibility changes", () => {
    const doc = stubDocument();
    const load = vi.fn();
    const stop = startDiffPolling(load, 1000);
    stop();
    doc.setHidden(true);
    doc.setHidden(false);
    expect(load).toHaveBeenCalledTimes(1);
  });
});
