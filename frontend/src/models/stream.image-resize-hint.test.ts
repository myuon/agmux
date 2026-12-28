import { describe, expect, it } from "vitest";
import { mergeStreamEntries, stripImageResizeHint, type StreamEntry } from "./stream";

const asEntries = (lines: unknown[]) => lines as unknown as StreamEntry[];

const REAL =
  "Unable to resize image — the file is incomplete, damaged or 0 pixels wide or high. If it is still being written, read it again later. If not, get a new copy.";
const EXPECTED = "Unable to resize image — the file is incomplete, damaged or 0 pixels wide or high.";

describe("stripImageResizeHint", () => {
  it("keeps the reason and drops the instructions", () => {
    expect(stripImageResizeHint(REAL)).toBe(EXPECTED);
  });

  it("handles the Error: prefix", () => {
    expect(stripImageResizeHint(`Error: ${REAL}`)).toBe(`Error: ${EXPECTED}`);
  });

  it("leaves other text unchanged", () => {
    expect(stripImageResizeHint("ok")).toBe("ok");
    expect(stripImageResizeHint(EXPECTED)).toBe(EXPECTED);
  });
});

describe("Read tool_result with image-resize error", () => {
  it("shows only the reason", () => {
    const groups = mergeStreamEntries(
      asEntries([
        {
          type: "assistant",
          message: { role: "assistant", content: [{ type: "tool_use", id: "t1", name: "Read", input: { file_path: "/tmp/a.png" } }] },
        },
        {
          type: "user",
          message: { role: "user", content: [{ type: "tool_result", tool_use_id: "t1", is_error: true, content: REAL }] },
        },
      ]),
    );
    const item = groups.flatMap((g) => g.items).find((i) => i.kind === "tool_call");
    expect(item).toMatchObject({ kind: "tool_call", isError: true, result: EXPECTED });
  });
});
