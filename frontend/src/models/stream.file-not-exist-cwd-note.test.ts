import { describe, expect, it } from "vitest";
import { mergeStreamEntries, stripFileNotExistCwdNote, type StreamEntry } from "./stream";

const asEntries = (lines: unknown[]) => lines as unknown as StreamEntry[];

const REAL = "File does not exist. Note: your current working directory is /Users/me/repo/.claude/worktrees/agent-a1b2c3.";

describe("stripFileNotExistCwdNote", () => {
  it("keeps only the fact that the file does not exist", () => {
    expect(stripFileNotExistCwdNote(REAL)).toBe("File does not exist.");
  });

  it("handles the Error: prefix", () => {
    expect(stripFileNotExistCwdNote(`Error: ${REAL}`)).toBe("Error: File does not exist.");
  });

  it("keeps the Did you mean suggestion", () => {
    expect(
      stripFileNotExistCwdNote(
        "File does not exist. Note: your current working directory is /Users/me/scratch-tetris. Did you mean /tmp/e.png?",
      ),
    ).toBe("File does not exist. Did you mean /tmp/e.png?");
    expect(stripFileNotExistCwdNote(`Error: ${REAL} Did you mean /Users/me/repo/a.ts?`)).toBe(
      "Error: File does not exist. Did you mean /Users/me/repo/a.ts?",
    );
  });

  it("leaves other text unchanged", () => {
    expect(stripFileNotExistCwdNote("File does not exist.")).toBe("File does not exist.");
    const extra = `${REAL} Something else.`;
    expect(stripFileNotExistCwdNote(extra)).toBe(extra);
    const inBody = `line1\n${REAL}`;
    expect(stripFileNotExistCwdNote(inBody)).toBe(inBody);
  });
});

describe("Read tool_result with file-not-found error", () => {
  it("shows the error without the cwd note", () => {
    const groups = mergeStreamEntries(
      asEntries([
        {
          type: "assistant",
          message: { role: "assistant", content: [{ type: "tool_use", id: "t1", name: "Read", input: { file_path: "/tmp/missing.ts" } }] },
        },
        {
          type: "user",
          message: { role: "user", content: [{ type: "tool_result", tool_use_id: "t1", is_error: true, content: REAL }] },
        },
      ]),
    );
    const item = groups.flatMap((g) => g.items).find((i) => i.kind === "tool_call");
    expect(item).toMatchObject({ kind: "tool_call", isError: true, result: "File does not exist." });
  });
});
