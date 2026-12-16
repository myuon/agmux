import { describe, expect, it } from "vitest";
import { mergeStreamEntries, stripReadSizeLimitHint, type StreamEntry } from "./stream";

const asEntries = (lines: unknown[]) => lines as unknown as StreamEntry[];

const REAL =
  "File content (26201 tokens) exceeds maximum allowed tokens (25000). Use offset and limit parameters to read specific portions of the file, or search for specific content instead of reading the whole file. To read it anyway, up to what still fits in your context, call Read again with allow_large: true — only if you genuinely need all of it or the user asked for the whole file.";

describe("stripReadSizeLimitHint", () => {
  it("keeps only the sentence stating the limit was exceeded", () => {
    expect(stripReadSizeLimitHint(REAL)).toBe("File content (26201 tokens) exceeds maximum allowed tokens (25000).");
  });

  it("handles the older hint without allow_large", () => {
    expect(
      stripReadSizeLimitHint(
        "File content (30000 tokens) exceeds maximum allowed tokens (25000). Use offset and limit parameters to read specific portions of the file, or use the GrepTool to search for specific content.",
      ),
    ).toBe("File content (30000 tokens) exceeds maximum allowed tokens (25000).");
  });

  it("strips the offset variant that suggests a limit", () => {
    expect(
      stripReadSizeLimitHint(
        "File content (66141 tokens) exceeds maximum allowed tokens (50000). That count is for the range asked for. With this offset, set limit to 136 or less, or search for specific content. To read it anyway, up to what still fits in your context, call Read again with allow_large: true — only if you genuinely need all of it or the user asked for the whole file.",
      ),
    ).toBe("File content (66141 tokens) exceeds maximum allowed tokens (50000).（指定した範囲での数）");
  });

  it("leaves other text unchanged", () => {
    expect(stripReadSizeLimitHint("ok")).toBe("ok");
    expect(stripReadSizeLimitHint("File content (1 tokens) exceeds maximum allowed tokens (0).")).toBe(
      "File content (1 tokens) exceeds maximum allowed tokens (0).",
    );
  });
});

describe("Read tool_result with size-limit error", () => {
  it("shows only the first sentence", () => {
    const groups = mergeStreamEntries(
      asEntries([
        {
          type: "assistant",
          message: { role: "assistant", content: [{ type: "tool_use", id: "t1", name: "Read", input: { file_path: "/tmp/a.ts" } }] },
        },
        {
          type: "user",
          message: { role: "user", content: [{ type: "tool_result", tool_use_id: "t1", is_error: true, content: REAL }] },
        },
      ]),
    );
    const item = groups.flatMap((g) => g.items).find((i) => i.kind === "tool_call");
    expect(item).toMatchObject({
      kind: "tool_call",
      isError: true,
      result: "File content (26201 tokens) exceeds maximum allowed tokens (25000).",
    });
  });
});
