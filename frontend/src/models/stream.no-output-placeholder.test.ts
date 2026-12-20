import { describe, expect, it } from "vitest";
import { mergeStreamEntries, rewriteNoOutputPlaceholder, type StreamEntry } from "./stream";

const asEntries = (lines: unknown[]) => lines as unknown as StreamEntry[];

describe("rewriteNoOutputPlaceholder", () => {
  it("replaces the whole placeholder", () => {
    expect(rewriteNoOutputPlaceholder("(Bash completed with no output)")).toBe("（出力なし）");
    expect(rewriteNoOutputPlaceholder("(Bash completed with no output)\n")).toBe("（出力なし）");
  });

  it("leaves other text unchanged", () => {
    expect(rewriteNoOutputPlaceholder("ok")).toBe("ok");
    expect(rewriteNoOutputPlaceholder("echo (Bash completed with no output)")).toBe("echo (Bash completed with no output)");
    expect(rewriteNoOutputPlaceholder("(Bash completed with no output)\nmore")).toBe("(Bash completed with no output)\nmore");
  });
});

describe("Bash tool_result with no output", () => {
  it("shows a short note", () => {
    const groups = mergeStreamEntries(
      asEntries([
        {
          type: "assistant",
          message: { role: "assistant", content: [{ type: "tool_use", id: "t1", name: "Bash", input: { command: "true" } }] },
        },
        {
          type: "user",
          message: {
            role: "user",
            content: [{ type: "tool_result", tool_use_id: "t1", content: "(Bash completed with no output)", is_error: false }],
          },
          tool_use_result: { stdout: "", stderr: "", interrupted: false },
        },
      ]),
    );
    const item = groups.flatMap((g) => g.items).find((i) => i.kind === "tool_call");
    expect(item).toMatchObject({ kind: "tool_call", result: "（出力なし）" });
  });
});
