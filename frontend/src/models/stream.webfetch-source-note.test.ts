import { describe, expect, it } from "vitest";
import { mergeStreamEntries, rewriteWebFetchSourceNote, type StreamEntry } from "./stream";

const note = (url: string) => `[WebFetch note: this answer is from ${url}]`;

describe("rewriteWebFetchSourceNote", () => {
  it("replaces the leading note with a short source line", () => {
    expect(rewriteWebFetchSourceNote(`${note("https://example.com/a")}\n\nanswer`)).toBe("（取得元: https://example.com/a）\n\nanswer");
  });

  it("keeps URLs containing brackets intact", () => {
    const url = "https://example.com/list?type[]=1&sub[]=103";
    expect(rewriteWebFetchSourceNote(`${note(url)}\n\n[link] answer`)).toBe(`（取得元: ${url}）\n\n[link] answer`);
  });

  it("leaves other text unchanged", () => {
    const quoted = `text\n${note("https://example.com/a")}\n\nanswer`;
    expect(rewriteWebFetchSourceNote(quoted)).toBe(quoted);
    const inline = `${note("https://example.com/a")} trailing`;
    expect(rewriteWebFetchSourceNote(inline)).toBe(inline);
    expect(rewriteWebFetchSourceNote("answer")).toBe("answer");
  });
});

describe("mergeStreamEntries with WebFetch source note", () => {
  it("rewrites both the leading source note and the trailing truncation note", () => {
    const truncated =
      "[WebFetch note: this page's text is 126998 characters long and the answer above covers only characters 0 to 100000; the final 26998 were not read — to read on, call WebFetch again with the same url and offset: 100000.]";
    const entries = [
      { type: "assistant", message: { role: "assistant", content: [{ type: "tool_use", id: "t1", name: "WebFetch", input: { url: "https://example.com/a", prompt: "p" } }] } },
      { type: "user", message: { role: "user", content: [{ type: "tool_result", tool_use_id: "t1", content: `${note("https://example.com/a")}\n\nanswer\n\n${truncated}` }] } },
    ] as StreamEntry[];
    const json = JSON.stringify(mergeStreamEntries(entries));
    expect(json).toContain("（取得元: https://example.com/a）");
    expect(json).toContain("残り 26998 文字は未読");
    expect(json).not.toContain("WebFetch note");
  });
});
