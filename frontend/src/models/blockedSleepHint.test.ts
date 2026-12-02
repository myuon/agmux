import { describe, expect, it } from "vitest";
import { stripBlockedSleepHint } from "./blockedSleepHint";
import { mergeStreamEntries, type StreamEntry } from "./stream";

const RAW =
  "Blocked: sleep 90 followed by: cat /tmp/tasks/be73bb53b.output tail -60. To wait for a condition, use Monitor with an until-loop (e.g. `until <check>; do sleep 2; done`). To wait for a command you started, use run_in_background: true. Do not chain shorter sleeps to work around this block.";

describe("stripBlockedSleepHint", () => {
  it("keeps only the Blocked sentence", () => {
    expect(stripBlockedSleepHint(RAW)).toBe("Blocked: sleep 90 followed by: cat /tmp/tasks/be73bb53b.output tail -60.");
  });

  it("keeps a multi-line blocked command", () => {
    const raw = "Blocked: sleep 30 followed by: for p in a b; do echo $p; done\nsysctl vm.swapusage. To wait for a condition, use Monitor with an until-loop.";
    expect(stripBlockedSleepHint(raw)).toBe("Blocked: sleep 30 followed by: for p in a b; do echo $p; done\nsysctl vm.swapusage.");
  });

  it("leaves other text unchanged", () => {
    expect(stripBlockedSleepHint("Blocked: something else.")).toBe("Blocked: something else.");
    expect(stripBlockedSleepHint("ok. To wait for a condition, use Monitor")).toBe("ok. To wait for a condition, use Monitor");
  });
});

describe("tool_result with a blocked sleep", () => {
  it("strips the tag and the model-facing hint", () => {
    const lines = [
      { type: "assistant", message: { role: "assistant", content: [{ type: "tool_use", id: "t1", name: "Bash", input: { command: "sleep 90 && cat x" } }] } },
      { type: "user", message: { role: "user", content: [{ type: "tool_result", tool_use_id: "t1", is_error: true, content: `<tool_use_error>${RAW}</tool_use_error>` }] } },
    ] as unknown as StreamEntry[];
    const json = JSON.stringify(mergeStreamEntries(lines));
    expect(json).toContain("Blocked: sleep 90 followed by: cat /tmp/tasks/be73bb53b.output tail -60.");
    expect(json).not.toContain("To wait for a condition");
  });
});
