import { describe, expect, it } from "vitest";
import { extractActiveTasks, isSubagentOwnedTaskEvent, mergeStreamEntries, type StreamEntry } from "./stream";

const asEntries = (lines: unknown[]) => lines as unknown as StreamEntry[];

// A subagent launched by another subagent: CLI sets spawn_depth >= 2 and
// parent_task_id, but not owned_by_subagent.
const grandchildStarted = {
  type: "system",
  subtype: "task_started",
  task_id: "gc",
  tool_use_id: "toolu_gc",
  task_type: "local_agent",
  description: "日本取引所APIの調査",
  spawn_depth: 2,
  parent_task_id: "child",
};

describe("nested subagent task_* events", () => {
  it("treats spawn_depth >= 2 / parent_task_id as subagent-owned", () => {
    expect(isSubagentOwnedTaskEvent(grandchildStarted)).toBe(true);
    expect(isSubagentOwnedTaskEvent({ spawn_depth: 3 })).toBe(true);
    expect(isSubagentOwnedTaskEvent({ parent_task_id: "x" })).toBe(true);
    expect(isSubagentOwnedTaskEvent({ spawn_depth: 1 })).toBe(false);
    expect(isSubagentOwnedTaskEvent({})).toBe(false);
  });

  it("does not show the grandchild's task events on the main timeline", () => {
    const groups = mergeStreamEntries(
      asEntries([
        grandchildStarted,
        // The server annotates later lines of the task with owned_by_subagent.
        { owned_by_subagent: true, type: "system", subtype: "task_notification", task_id: "gc", status: "completed", summary: "report" },
      ]),
    );
    expect(groups.flatMap((g) => g.items)).toEqual([]);
  });

  it("does not list the grandchild as a main active task", () => {
    expect(extractActiveTasks(asEntries([grandchildStarted]))).toEqual([]);
  });
});
