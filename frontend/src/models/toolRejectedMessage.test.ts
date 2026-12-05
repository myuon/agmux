import { describe, expect, it } from "vitest";
import { toolRejectedLines } from "../fixtures/scenarios/toolRejected";
import { mergeStreamEntries, type StreamEntry } from "./stream";
import { rewriteToolRejectedMessage } from "./toolRejectedMessage";

const HEAD =
  "The user doesn't want to proceed with this tool use. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file).";
const STOP = `${HEAD} STOP what you are doing and wait for the user to tell you how to proceed.`;
const NOTE =
  "\n\nNote: The user's next message may contain a correction or preference. Pay close attention — if they explain what went wrong or how they'd prefer you to work, consider saving that to memory for future sessions.";

describe("rewriteToolRejectedMessage", () => {
  it("replaces the fixed text with a short message", () => {
    for (const raw of [HEAD, STOP, STOP + NOTE]) {
      expect(rewriteToolRejectedMessage(raw)).toBe("ユーザーがツールの実行を拒否しました");
    }
  });

  it("keeps the user's reason", () => {
    const raw = `${HEAD} To tell you how to proceed, the user said:\n先にテストを書いて\n\n理由は後で`;
    const expected = "ユーザーがツールの実行を拒否しました:\n先にテストを書いて\n\n理由は後で";
    expect(rewriteToolRejectedMessage(raw)).toBe(expected);
    expect(rewriteToolRejectedMessage(raw + NOTE)).toBe(expected);
  });

  it("leaves other text unchanged", () => {
    const corrected = `${STOP} Correction to the text above: this call was stopped while running, not refused before it ran.`;
    for (const raw of ["ok", `grep result: ${STOP}`, corrected, `file body${NOTE}`]) {
      expect(rewriteToolRejectedMessage(raw)).toBe(raw);
    }
  });

  it("is applied to tool_result", () => {
    const items = mergeStreamEntries(toolRejectedLines as unknown as StreamEntry[]).flatMap((g) => g.items);
    expect(items.filter((i) => i.kind === "tool_call")).toMatchObject([
      { isError: true, result: "ユーザーがツールの実行を拒否しました" },
      { isError: true, result: "ユーザーがツールの実行を拒否しました:\n先に差分を見せてください" },
    ]);
  });
});
