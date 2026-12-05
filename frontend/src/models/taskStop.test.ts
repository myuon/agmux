import { describe, expect, it } from "vitest";
import { summarizeTaskStopResult } from "./taskStop";

describe("summarizeTaskStopResult", () => {
  it("shows the task id and the command with real newlines", () => {
    const command = "cd /repo\nwhile true; do sleep 120; done";
    const result = JSON.stringify({
      message: `Successfully stopped task: b10v45hvn (${command})`,
      task_id: "b10v45hvn",
      task_type: "local_bash",
      command,
    });
    expect(summarizeTaskStopResult(result)).toBe(`タスクを停止しました（b10v45hvn）\n${command}`);
  });

  it("shows the description of a stopped agent", () => {
    const result =
      '{"message":"Successfully stopped task: aa0a3f5010883a55d (Measure opacity)","task_id":"aa0a3f5010883a55d","task_type":"local_agent","command":"Measure opacity"}';
    expect(summarizeTaskStopResult(result)).toBe("タスクを停止しました（aa0a3f5010883a55d）\nMeasure opacity");
  });

  it("omits the command line when there is no command", () => {
    expect(summarizeTaskStopResult('{"message":"Successfully stopped task: b1","task_id":"b1"}')).toBe(
      "タスクを停止しました（b1）",
    );
  });

  it("returns null for other text and other JSON", () => {
    expect(summarizeTaskStopResult("No task found with ID: b2q5yattz")).toBeNull();
    expect(summarizeTaskStopResult('{"message":"something else","task_id":"b1"}')).toBeNull();
    expect(summarizeTaskStopResult("null")).toBeNull();
  });
});
