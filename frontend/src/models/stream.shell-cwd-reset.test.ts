import { describe, expect, it } from "vitest";
import { mergeStreamEntries, rewriteShellCwdResetNote, type StreamEntry } from "./stream";

const NOTE = "（作業ディレクトリを /repo に戻しました）";

describe("rewriteShellCwdResetNote", () => {
  it("replaces the trailing line with a short note and keeps the output", () => {
    expect(rewriteShellCwdResetNote("a\nb\nShell cwd was reset to /repo")).toBe(`a\nb\n${NOTE}`);
    expect(rewriteShellCwdResetNote("Shell cwd was reset to /repo\n")).toBe(NOTE);
  });

  it("leaves other text and mid-text lines unchanged", () => {
    expect(rewriteShellCwdResetNote("ok")).toBe("ok");
    const mid = "Shell cwd was reset to /repo\nmore output";
    expect(rewriteShellCwdResetNote(mid)).toBe(mid);
    const inline = "echo Shell cwd was reset to /repo";
    expect(rewriteShellCwdResetNote(inline)).toBe(inline);
  });

  it("is applied to Bash tool results by mergeStreamEntries, after the stale read hint is dropped", () => {
    const lines = [
      { type: "assistant", message: { id: "m1", role: "assistant", content: [{ type: "tool_use", id: "t1", name: "Bash", input: { command: "cd /tmp && ls" } }] } },
      {
        type: "user",
        message: {
          role: "user",
          content: [{
            type: "tool_result",
            tool_use_id: "t1",
            content: "x.txt\nShell cwd was reset to /repo\n[This command modified 1 file you've previously read: a.ts. Call Read before editing.]",
          }],
        },
      },
    ];
    const items = mergeStreamEntries(lines as unknown as StreamEntry[]).flatMap((g) => g.items);
    expect(items.find((i) => i.kind === "tool_call")).toMatchObject({ result: `x.txt\n${NOTE}` });
  });
});
