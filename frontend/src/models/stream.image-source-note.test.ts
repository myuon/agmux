import { describe, expect, it } from "vitest";
import { mergeStreamEntries, type StreamEntry } from "./stream";

const asEntries = (lines: unknown[]) => lines as unknown as StreamEntry[];
const NOTE = "[Image: source: /Users/u/.claude/projects/p/s/tool-results/mcp-claude_ai_Claude_Docs-blob-1793625010121-urs8b1.png]";
const IMG = { type: "image", source: { type: "base64", media_type: "image/png", data: "iVBORw0KGgo=" } };

function toolCall(content: unknown[]) {
  const groups = mergeStreamEntries(asEntries([
    { type: "assistant", message: { role: "assistant", content: [{ type: "tool_use", id: "toolu_1", name: "mcp__claude_ai_Claude_Docs__read", input: {} }] }, parent_tool_use_id: null },
    { type: "user", message: { role: "user", content: [{ type: "tool_result", tool_use_id: "toolu_1", content }] }, parent_tool_use_id: null },
  ]));
  for (const g of groups) for (const item of g.items) if (item.kind === "tool_call") return item;
  throw new Error("tool_call not found");
}

describe("[Image: source: ...] note in tool_result", () => {
  it("drops the note block when an image block is present", () => {
    const item = toolCall([IMG, { type: "text", text: NOTE }, { type: "text", text: '{"verdict":"allow"}' }]);
    expect(item).toMatchObject({ result: '{"verdict":"allow"}' });
    expect((item as { resultImages?: unknown[] }).resultImages).toHaveLength(1);
  });

  it("keeps the note when there is no image block", () => {
    const item = toolCall([{ type: "text", text: NOTE }]);
    expect(item).toMatchObject({ result: NOTE });
  });

  it("keeps the same string quoted inside other text", () => {
    const quoted = `see ${NOTE} here`;
    const item = toolCall([IMG, { type: "text", text: quoted }]);
    expect(item).toMatchObject({ result: quoted });
  });
});
