import { describe, expect, it } from "vitest";
import { mergeStreamEntries, rewriteWebFetchSplitNote, type StreamEntry } from "./stream";
import { webFetchSplitNoteLines } from "../fixtures/scenarios/webFetchSplitNote";

const NOTE =
  "[The verbatim page text stops here, 39956 of 125779 characters in; re-fetching this URL returns the same split. What follows is a model-extracted summary, for your request, of the remaining 85823 characters.]";
const MARKER = "（ここまで原文 39956 / 125779 文字。以下は残り 85823 文字の要約）";

describe("rewriteWebFetchSplitNote", () => {
  it("replaces a note in the middle of the text and keeps surrounding text", () => {
    const out = rewriteWebFetchSplitNote(`before\n\n${NOTE}\nsummary`);
    expect(out).toBe(`before\n\n${MARKER}\nsummary`);
  });

  it("leaves other text unchanged", () => {
    const text = "plain [bracket] text";
    expect(rewriteWebFetchSplitNote(text)).toBe(text);
  });
});

describe("mergeStreamEntries with WebFetch split note", () => {
  it("shows the marker instead of the harness note", () => {
    const groups = mergeStreamEntries(webFetchSplitNoteLines as unknown as StreamEntry[]);
    const json = JSON.stringify(groups);
    expect(json).toContain("ここまで原文 39956 / 125779 文字");
    expect(json).not.toContain("re-fetching this URL");
  });
});
