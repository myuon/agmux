import { describe, expect, it } from "vitest";
import { applyStreamCursor } from "./streamCursor";

describe("applyStreamCursor", () => {
  it("keeps new lines and advances the cursor", () => {
    const r = applyStreamCursor(["a", "b"], 12, 10);
    expect(r.fresh).toEqual(["a", "b"]);
    expect(r.nextCursor).toBe(12);
    expect(r.reset).toBe(false);
  });

  it("drops lines already applied by an earlier broadcast on catch-up (#1029)", () => {
    // Initial load: total 10. A broadcast delivers lines 10, 11.
    let cursor: number | null = 10;
    const live = applyStreamCursor(["user", "assistant"], 12, cursor);
    expect(live.fresh).toEqual(["user", "assistant"]);
    cursor = live.nextCursor;
    // Tab resumes; catch-up fetches ?after=cursor and returns lines 12, 13 only
    // if the cursor advanced. Simulate the server returning from the old
    // cursor too (lines 10..13) to make sure overlap is dropped.
    const catchUp = applyStreamCursor(["user", "assistant", "tool", "result"], 14, cursor);
    expect(catchUp.fresh).toEqual(["tool", "result"]);
    expect(catchUp.nextCursor).toBe(14);
  });

  it("drops a duplicated broadcast entirely", () => {
    const r = applyStreamCursor(["a"], 11, 11);
    expect(r.fresh).toEqual([]);
    expect(r.nextCursor).toBe(11);
  });

  it("resets when total shrinks", () => {
    const r = applyStreamCursor(["x"], 1, 50);
    expect(r.fresh).toEqual(["x"]);
    expect(r.reset).toBe(true);
    expect(r.nextCursor).toBe(1);
  });

  it("does not move the cursor back for transient-only updates", () => {
    const r = applyStreamCursor([], 20, 20);
    expect(r.fresh).toEqual([]);
    expect(r.nextCursor).toBe(20);
  });

  it("starts from total when there is no cursor", () => {
    const r = applyStreamCursor(["a"], 5, null);
    expect(r.fresh).toEqual(["a"]);
    expect(r.nextCursor).toBe(5);
  });
});
