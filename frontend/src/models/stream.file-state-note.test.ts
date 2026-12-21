import { describe, expect, it } from "vitest";
import { mergeStreamEntries, stripFileStateNote, stripParamAliasNote, type StreamEntry } from "./stream";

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

describe("stripParamAliasNote", () => {
  it("removes the trailing parameter alias note", () => {
    expect(
      stripParamAliasNote(
        "File created successfully at: /tmp/a.md\n\nNote: Write's parameters are named `file_path` and `content`. `path` was read as `file_path`. `file_text` was read as `content`.",
      ),
    ).toBe("File created successfully at: /tmp/a.md");
  });

  it("removes the note for an ignored duplicate parameter", () => {
    const note = "Note: Write's parameters are named `file_path` and `content`. `path` repeated `file_path` and was ignored.";
    expect(stripParamAliasNote(`File created successfully at: /tmp/a.py\n\n${note}`)).toBe("File created successfully at: /tmp/a.py");
    expect(stripParamAliasNote(`ok\n\n${note} \`file_text\` was read as \`content\`.`)).toBe("ok");
    expect(
      stripParamAliasNote("ok\n\nNote: Write's parameters are named `file_path` and `content`. `description` was ignored."),
    ).toBe("ok");
  });

  it("leaves other text unchanged", () => {
    expect(stripParamAliasNote("Note: something else.")).toBe("Note: something else.");
  });
});

describe("Write tool_result with aliased parameters", () => {
  it("strips both the alias note and the file state note", () => {
    const groups = mergeStreamEntries(
      asEntries([
        {
          type: "assistant",
          message: { role: "assistant", content: [{ type: "tool_use", id: "t2", name: "Write", input: { path: "/tmp/d08.py", file_text: "x" } }] },
        },
        {
          type: "user",
          message: {
            role: "user",
            content: [
              {
                type: "tool_result",
                tool_use_id: "t2",
                content: `File created successfully at: /tmp/d08.py ${NOTE}\n\nNote: Write's parameters are named \`file_path\` and \`content\`. \`path\` was read as \`file_path\`.`,
              },
            ],
          },
        },
      ]),
    );
    const item = groups.flatMap((g) => g.items).find((i) => i.kind === "tool_call");
    expect(item).toMatchObject({ kind: "tool_call", result: "File created successfully at: /tmp/d08.py" });
  });
});
