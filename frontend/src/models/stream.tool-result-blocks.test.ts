import { describe, expect, it } from "vitest";
import { mergeStreamEntries, type StreamEntry } from "./stream";

const asEntries = (lines: unknown[]) => lines as unknown as StreamEntry[];

function findToolCall(lines: unknown[]) {
  const groups = mergeStreamEntries(asEntries(lines));
  for (const g of groups) {
    for (const item of g.items) {
      if (item.kind === "tool_call") return item;
    }
  }
  throw new Error("tool_call not found");
}

describe("tool_result content blocks", () => {
  it("shows tool_reference blocks as the loaded tool names", () => {
    const item = findToolCall([
      { type: "assistant", message: { role: "assistant", content: [{ type: "tool_use", id: "toolu_1", name: "ToolSearch", input: { query: "select:a,b" } }] }, parent_tool_use_id: null },
      {
        type: "user",
        message: {
          role: "user",
          content: [{
            type: "tool_result",
            tool_use_id: "toolu_1",
            content: [
              { type: "tool_reference", tool_name: "mcp__agmux__create_goal" },
              { type: "tool_reference", tool_name: "mcp__agmux__complete_goal" },
            ],
          }],
        },
        parent_tool_use_id: null,
      },
    ]);
    expect(item).toMatchObject({ result: "mcp__agmux__create_goal\nmcp__agmux__complete_goal" });
  });

  it("shows a placeholder for document blocks next to the text", () => {
    const item = findToolCall([
      { type: "assistant", message: { role: "assistant", content: [{ type: "tool_use", id: "toolu_2", name: "Read", input: { file_path: "/x.pdf" } }] }, parent_tool_use_id: null },
      {
        type: "user",
        message: {
          role: "user",
          content: [{
            type: "tool_result",
            tool_use_id: "toolu_2",
            content: [
              { type: "text", text: "PDF file read: /x.pdf (1.5MB)" },
              { type: "document", source: { type: "base64", media_type: "application/pdf", data: "JVBERi0=" } },
            ],
          }],
        },
        parent_tool_use_id: null,
      },
    ]);
    expect(item).toMatchObject({ result: "PDF file read: /x.pdf (1.5MB)\n[document: application/pdf]" });
  });
});

describe("tool_result consecutive text blocks", () => {
  const run = (blocks: unknown[]) =>
    findToolCall([
      { type: "assistant", message: { role: "assistant", content: [{ type: "tool_use", id: "toolu_3", name: "Agent", input: { prompt: "x" } }] }, parent_tool_use_id: null },
      { type: "user", message: { role: "user", content: [{ type: "tool_result", tool_use_id: "toolu_3", content: blocks }] }, parent_tool_use_id: null },
    ]);

  it("puts a line break between text blocks that do not end with one", () => {
    const item = run([
      { type: "text", text: "Did not commit, per instructions." },
      { type: "text", text: "agentId: a73c (use SendMessage to continue)" },
    ]);
    expect(item).toMatchObject({ result: "Did not commit, per instructions.\nagentId: a73c (use SendMessage to continue)" });
  });

  it("does not add an extra line break when one is already there", () => {
    const item = run([
      { type: "text", text: "report\n" },
      { type: "text", text: "agentId: a73c" },
    ]);
    expect(item).toMatchObject({ result: "report\nagentId: a73c" });
  });
});
