import { describe, expect, it } from "vitest";
import { formatWebSearchLinks, mergeStreamEntries, type StreamEntry } from "./stream";

const head = 'Web search results for query: "x"\n\n';

describe("formatWebSearchLinks", () => {
  it("turns the JSON Links line into a title/URL list", () => {
    const input = `${head}Links: [{"title":"Elevator paradox","url":"https://en.wikipedia.org/wiki/Elevator_paradox"},{"title":"","url":"https://example.com"}]\n\nsummary`;
    expect(formatWebSearchLinks(input)).toBe(
      `${head}Links:\n- Elevator paradox\n  https://en.wikipedia.org/wiki/Elevator_paradox\n- https://example.com\n\nsummary`,
    );
  });

  it("shows an empty list as (なし)", () => {
    expect(formatWebSearchLinks(`${head}Links: []\n\nsummary`)).toBe(`${head}Links: (なし)\n\nsummary`);
  });

  it("formats every Links line when the result holds several searches", () => {
    const input = `${head}Links: [{"title":"a","url":"https://example.com/a"}]\n\nLinks: [{"title":"b","url":"https://example.com/b"}]\n\nLinks: []\n\nsummary`;
    expect(formatWebSearchLinks(input)).toBe(
      `${head}Links:\n- a\n  https://example.com/a\n\nLinks:\n- b\n  https://example.com/b\n\nLinks: (なし)\n\nsummary`,
    );
  });

  it("leaves other text and broken JSON unchanged", () => {
    const broken = `${head}Links: [{"title":"a","url":}]\n\nsummary`;
    expect(formatWebSearchLinks(broken)).toBe(broken);
    const other = 'Links: [{"title":"a","url":"https://example.com"}]';
    expect(formatWebSearchLinks(other)).toBe(other);
    const noUrl = `${head}Links: [{"title":"a"}]`;
    expect(formatWebSearchLinks(noUrl)).toBe(noUrl);
  });

  it("is applied to tool_result content", () => {
    const groups = mergeStreamEntries([
      { type: "assistant", message: { role: "assistant", content: [{ type: "tool_use", id: "t1", name: "WebSearch", input: { query: "x" } }] } },
      { type: "user", message: { role: "user", content: [{ type: "tool_result", tool_use_id: "t1", content: `${head}Links: [{"title":"a","url":"https://example.com/a"}]\n\nsummary` }] } },
    ] as unknown as StreamEntry[]);
    const s = JSON.stringify(groups);
    expect(s).not.toContain('{\\"title\\"');
    expect(s).toContain("- a\\n  https://example.com/a");
  });
});
