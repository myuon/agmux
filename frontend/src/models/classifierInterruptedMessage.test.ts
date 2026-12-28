import { describe, expect, it } from "vitest";
import { classifierInterruptedLines } from "../fixtures/scenarios/classifierInterrupted";
import { rewriteClassifierInterruptedMessage } from "./classifierInterruptedMessage";
import { mergeStreamEntries, type StreamEntry } from "./stream";

const RAW =
  "Interrupted: the response that made this tool call was stopped by a safety classifier while the call was running; it may have partially or fully completed.";
const SHORT = "安全性分類器が応答を打ち切ったため中断されました（途中まで、または最後まで実行された可能性があります）";

describe("rewriteClassifierInterruptedMessage", () => {
  it("replaces the fixed text with a short message", () => {
    expect(rewriteClassifierInterruptedMessage(RAW)).toBe(SHORT);
    expect(rewriteClassifierInterruptedMessage(`${RAW}\n`)).toBe(SHORT);
  });

  it("leaves other text unchanged", () => {
    for (const raw of ["ok", `grep result: ${RAW}`, `${RAW}\nother output`, "Interrupted: something else"]) {
      expect(rewriteClassifierInterruptedMessage(raw)).toBe(raw);
    }
  });

  it("is applied to tool_result", () => {
    const items = mergeStreamEntries(classifierInterruptedLines as unknown as StreamEntry[]).flatMap((g) => g.items);
    expect(items.filter((i) => i.kind === "tool_call")).toMatchObject([{ isError: true, result: SHORT }]);
  });
});
