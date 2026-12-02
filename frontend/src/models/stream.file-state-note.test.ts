import { describe, expect, it } from "vitest";
import { mergeStreamEntries, stripFileStateNote, type StreamEntry } from "./stream";

const asEntries = (lines: unknown[]) => lines as unknown as StreamEntry[];
const NOTE = "(file state is current in your context — no need to Read it back)";

describe("stripFileStateNote", () => {
  it("removes the trailing note", () => {
    expect(stripFileStateNote(`The file /tmp/x.json has been updated successfully. ${NOTE}`)).toBe(
      "The file /tmp/x.json has been updated successfully.",
    );
  });

  it("leaves other text unchanged", () => {
    expect(stripFileStateNote("ok")).toBe("ok");
    expect(stripFileStateNote(`${NOTE} then more`)).toBe(`${NOTE} then more`);
  });
});

describe("Write tool_result with the file state note", () => {
  it("strips the note from string content", () => {
    const groups = mergeStreamEntries(
      asEntries([
        {
          type: "assistant",
          message: { role: "assistant", content: [{ type: "tool_use", id: "t1", name: "Write", input: { file_path: "/tmp/x.json", content: "{}" } }] },
        },
        {
          type: "user",
          message: {
            role: "user",
            content: [{ type: "tool_result", tool_use_id: "t1", content: `The file /tmp/x.json has been updated successfully. ${NOTE}` }],
          },
        },
      ]),
    );
    const item = groups.flatMap((g) => g.items).find((i) => i.kind === "tool_call");
    expect(item).toMatchObject({ kind: "tool_call", result: "The file /tmp/x.json has been updated successfully." });
  });
});
