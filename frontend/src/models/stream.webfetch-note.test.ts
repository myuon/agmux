import { describe, expect, it } from "vitest";
import { mergeStreamEntries, rewriteWebFetchNote, type StreamEntry } from "./stream";

const NOTE =
  "[WebFetch note: this page's text is 126998 characters long and the answer above covers only characters 0 to 100000; the final 26998 were not read — to read on, call WebFetch again with the same url and offset: 100000.]";
const SHORT = "（ページ全体 126998 文字のうち 0〜100000 文字目までを読んだ結果。残り 26998 文字は未読）";

describe("rewriteWebFetchNote", () => {
  it("replaces the trailing note with a short truncation notice", () => {
    expect(rewriteWebFetchNote(`summary\n\n${NOTE}`)).toBe(`summary\n\n${SHORT}`);
    expect(rewriteWebFetchNote(`summary\n${NOTE}\n`)).toBe(`summary\n\n${SHORT}`);
  });

  it("leaves other text unchanged", () => {
    expect(rewriteWebFetchNote("summary")).toBe("summary");
    expect(rewriteWebFetchNote(`${NOTE}\nmore text`)).toBe(`${NOTE}\nmore text`);
  });
});

describe("mergeStreamEntries with WebFetch note", () => {
  it("rewrites the note in the tool result", () => {
    const entries: StreamEntry[] = [
      { type: "assistant", message: { role: "assistant", content: [{ type: "tool_use", id: "t1", name: "WebFetch", input: { url: "https://example.com", prompt: "p" } }] } },
      { type: "user", message: { role: "user", content: [{ type: "tool_result", tool_use_id: "t1", content: `summary\n\n${NOTE}` }] } },
    ] as StreamEntry[];
    const json = JSON.stringify(mergeStreamEntries(entries));
    expect(json).toContain("残り 26998 文字は未読");
    expect(json).not.toContain("call WebFetch again");
  });
});
