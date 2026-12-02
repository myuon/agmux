import { describe, expect, it } from "vitest";
import { mergeStreamEntries, stripWebSearchReminder, type StreamEntry } from "./stream";

const REMINDER = "REMINDER: You MUST include the sources above in your response to the user using markdown hyperlinks.";
const body = 'Web search results for query: "x"\n\nLinks: [{"title":"a","url":"https://example.com"}]\n\nsummary';

describe("stripWebSearchReminder", () => {
  it("removes the trailing reminder from WebSearch results", () => {
    expect(stripWebSearchReminder(`${body}\n\n\n${REMINDER}`)).toBe(body);
    expect(stripWebSearchReminder(`${body}\n\n${REMINDER}\n`)).toBe(body);
  });

  it("leaves other text unchanged", () => {
    expect(stripWebSearchReminder(body)).toBe(body);
    expect(stripWebSearchReminder(`other output\n${REMINDER}`)).toBe(`other output\n${REMINDER}`);
    expect(stripWebSearchReminder(`${body}\n${REMINDER}\nmore`)).toBe(`${body}\n${REMINDER}\nmore`);
  });

  it("is applied to tool_result content", () => {
    const groups = mergeStreamEntries([
      { type: "assistant", message: { role: "assistant", content: [{ type: "tool_use", id: "t1", name: "WebSearch", input: { query: "x" } }] } },
      { type: "user", message: { role: "user", content: [{ type: "tool_result", tool_use_id: "t1", content: `${body}\n\n\n${REMINDER}` }] } },
    ] as unknown as StreamEntry[]);
    expect(JSON.stringify(groups)).not.toContain("REMINDER: You MUST");
    expect(JSON.stringify(groups)).toContain("summary");
  });
});
