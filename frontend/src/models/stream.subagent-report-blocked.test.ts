import { describe, expect, it } from "vitest";
import { mergeStreamEntries, rewriteSubagentReportFileBlocked, type StreamEntry } from "./stream";

const RAW =
  "<tool_use_error>Subagents should return findings as text, not write report files. Include this content in your final response instead.</tool_use_error>";
const SHORT = "サブエージェントによるレポートファイルの書き込みは拒否されました";

describe("rewriteSubagentReportFileBlocked", () => {
  it("replaces the exact model-facing instruction", () => {
    expect(
      rewriteSubagentReportFileBlocked(
        "Subagents should return findings as text, not write report files. Include this content in your final response instead.",
      ),
    ).toBe(SHORT);
  });

  it("leaves other text unchanged", () => {
    expect(rewriteSubagentReportFileBlocked("File created successfully")).toBe("File created successfully");
  });
});

describe("Write tool_result blocked for subagent report file", () => {
  it("shows a short note instead of the model-facing instruction", () => {
    const groups = mergeStreamEntries([
      {
        type: "assistant",
        message: {
          role: "assistant",
          content: [{ type: "tool_use", id: "t1", name: "Write", input: { file_path: "/tmp/summary.md", content: "# x" } }],
        },
      },
      {
        type: "user",
        message: { role: "user", content: [{ type: "tool_result", tool_use_id: "t1", is_error: true, content: RAW }] },
      },
    ] as unknown as StreamEntry[]);
    const item = groups.flatMap((g) => g.items).find((i) => i.kind === "tool_call");
    expect(item).toMatchObject({ kind: "tool_call", isError: true, result: SHORT });
  });
});
