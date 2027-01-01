import { describe, expect, it } from "vitest";
import { mergeStreamEntries, type StreamEntry } from "./stream";

const text = (t: string, isSynthetic?: boolean) => ({
  type: "user",
  message: { role: "user", content: [{ type: "text", text: t }] },
  parent_tool_use_id: null,
  ...(isSynthetic ? { isSynthetic } : {}),
});

function itemsAfterToolSearch(...injected: unknown[]) {
  const lines = [
    { type: "assistant", message: { role: "assistant", content: [{ type: "tool_use", id: "toolu_1", name: "ToolSearch", input: { query: "select:WebFetch" } }] }, parent_tool_use_id: null },
    { type: "user", message: { role: "user", content: [{ type: "tool_result", tool_use_id: "toolu_1", content: "No matching deferred tools found" }] }, parent_tool_use_id: null },
    ...injected,
  ];
  return mergeStreamEntries(lines as unknown as StreamEntry[]).flatMap((g) => g.items).filter((i) => i.kind !== "tool_call");
}

const mcpFailed = "<system-reminder>\nThese configured MCP servers failed to connect: claude.ai Example (404). A ToolSearch query that contains a server's name connects to it again.\n</system-reminder>";

describe("user text injected after a ToolSearch result", () => {
  it("hides only the \"Tool loaded.\" text", () => {
    expect(itemsAfterToolSearch(text("Tool loaded."))).toEqual([]);
    expect(itemsAfterToolSearch(text("Tool loaded.\n", true))).toEqual([]);
  });

  it("keeps harness notices", () => {
    const items = itemsAfterToolSearch(text(mcpFailed, true), text("<system-reminder>\nOther note.\n</system-reminder>", true));
    expect(items).toMatchObject([
      { kind: "system_event", eventType: "mcp_connect_failed", detail: "claude.ai Example (404)" },
      { kind: "system_event", eventType: "synthetic_user_text", detail: "Other note." },
    ]);
  });

  it("keeps a notice next to \"Tool loaded.\"", () => {
    expect(itemsAfterToolSearch(text("Tool loaded.", true), text(mcpFailed, true))).toMatchObject([{ eventType: "mcp_connect_failed" }]);
  });

  it("keeps a message the user sent", () => {
    expect(itemsAfterToolSearch(text("了解"))).toMatchObject([{ kind: "text", text: "了解" }]);
  });
});
