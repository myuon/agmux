import { describe, expect, it } from "vitest";
import { mergeStreamEntries, stripStaleReadHint, type StreamEntry } from "./stream";

const asEntries = (lines: unknown[]) => lines as unknown as StreamEntry[];

describe("stripStaleReadHint", () => {
  it("removes the trailing hint for one file", () => {
    expect(
      stripStaleReadHint(
        " 1 file changed\n[This command modified 1 file you've previously read: app/Card.tsx. Call Read before editing.]",
      ),
    ).toBe(" 1 file changed");
  });

  it("removes the trailing hint for multiple files", () => {
    expect(
      stripStaleReadHint(
        "ok\n[This command modified 3 files you've previously read: a.ts, b.ts, c.ts. Call Read before editing.]\n",
      ),
    ).toBe("ok");
  });

  it("removes the hint when it is the only content", () => {
    expect(
      stripStaleReadHint("[This command modified 1 file you've previously read: a.ts. Call Read before editing.]"),
    ).toBe("");
  });

  it("leaves other text unchanged", () => {
    expect(stripStaleReadHint("hello\nworld")).toBe("hello\nworld");
    const mid = "[This command modified 1 file you've previously read: a.ts. Call Read before editing.]\nmore";
    expect(stripStaleReadHint(mid)).toBe(mid);
  });
});

describe("Bash tool_result with stale read hint", () => {
  it("does not show the hint in the tool result", () => {
    const groups = mergeStreamEntries(
      asEntries([
        {
          type: "assistant",
          message: { role: "assistant", content: [{ type: "tool_use", id: "t1", name: "Bash", input: { command: "git diff --stat" } }] },
        },
        {
          type: "user",
          message: {
            role: "user",
            content: [
              {
                type: "tool_result",
                tool_use_id: "t1",
                is_error: false,
                content: " 1 file changed\n[This command modified 1 file you've previously read: app/Card.tsx. Call Read before editing.]",
              },
            ],
          },
        },
      ]),
    );
    const item = groups.flatMap((g) => g.items).find((i) => i.kind === "tool_call");
    expect(item).toMatchObject({ kind: "tool_call", result: " 1 file changed" });
  });
});
