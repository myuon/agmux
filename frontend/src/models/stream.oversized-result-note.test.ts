import { describe, expect, it } from "vitest";
import { mergeStreamEntries, rewriteOversizedResultNote, type StreamEntry } from "./stream";
import { OVERSIZED_RESULT_PATH, OVERSIZED_RESULT_TEXT, oversizedResultLines } from "../fixtures/scenarios/oversizedResult";

const EXPECTED = `結果が大きすぎるため（71,429 文字）、ファイルに保存されました\n${OVERSIZED_RESULT_PATH}`;

describe("rewriteOversizedResultNote", () => {
  it("keeps the size and the saved path, drops the instructions", () => {
    expect(rewriteOversizedResultNote(OVERSIZED_RESULT_TEXT)).toBe(EXPECTED);
  });

  it("works without the Format / jq lines", () => {
    const text = OVERSIZED_RESULT_TEXT.replace(/\nFormat: [^\n]*\nUse jq [^\n]*/, "");
    expect(rewriteOversizedResultNote(text)).toBe(EXPECTED);
  });

  it("leaves other text unchanged", () => {
    expect(rewriteOversizedResultNote("ok")).toBe("ok");
    const headOnly = `Error: result (10 characters) exceeds maximum allowed tokens. Output has been saved to /tmp/a.txt.`;
    expect(rewriteOversizedResultNote(headOnly)).toBe(headOnly);
  });
});

describe("MCP tool_result replaced by the oversized-result note", () => {
  it("shows the short note", () => {
    const groups = mergeStreamEntries(oversizedResultLines as unknown as StreamEntry[]);
    const item = groups.flatMap((g) => g.items).find((i) => i.kind === "tool_call");
    expect(item).toMatchObject({ kind: "tool_call", result: EXPECTED });
  });
});
