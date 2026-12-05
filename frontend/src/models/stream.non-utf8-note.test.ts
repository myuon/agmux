import { describe, expect, it } from "vitest";
import { mergeStreamEntries, rewriteNonUtf8Note, type StreamEntry } from "./stream";
import { nonUtf8ReadLines } from "../fixtures/scenarios/nonUtf8Read";

const RAW =
  "[This file is not valid UTF-8: it uses a legacy encoding such as Windows-1252, Shift-JIS or GBK, or it is binary. Its undecodable bytes show above as U+FFFD. Edit and Write will refuse it: change it with a shell command that keeps its encoding, or ask the user whether to convert it to UTF-8.]";
const SHORT = "（このファイルは UTF-8 ではありません。読めないバイトは U+FFFD で表示されています）";

describe("rewriteNonUtf8Note", () => {
  it("replaces the trailing note with a short one and keeps the body", () => {
    expect(rewriteNonUtf8Note(`1\ta\n2\t\n\n${RAW}`)).toBe(`1\ta\n2\t\n\n${SHORT}`);
    expect(rewriteNonUtf8Note(`${RAW}\n`)).toBe(SHORT);
  });

  it("leaves other text and mid-text notes unchanged", () => {
    expect(rewriteNonUtf8Note("1\ta")).toBe("1\ta");
    const mid = `1\t${RAW}\n2\tb`;
    expect(rewriteNonUtf8Note(mid)).toBe(mid);
  });

  it("is applied to tool results by mergeStreamEntries", () => {
    const items = mergeStreamEntries(nonUtf8ReadLines as unknown as StreamEntry[]).flatMap((g) => g.items);
    expect(items.find((i) => i.kind === "tool_call")).toMatchObject({ result: `1\t# notes\n2\tcaf\uFFFD\n3\t\n\n${SHORT}` });
  });
});
