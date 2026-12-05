import { describe, it, expect } from "vitest";
import { mergeStreamEntries, stripModifiedOnDiskInstruction, type StreamEntry } from "./stream";
import { modifiedOnDiskNoteLines } from "../fixtures/scenarios/modifiedOnDiskNote";

const full =
  "The file /path/src/main.rs has been updated successfully. (note: the file had been modified on disk since you last read it — the edit applied cleanly, but the file contains other changes not in your context. Read it before edits that depend on surrounding content.)";
const short = "The file /path/src/main.rs has been updated successfully. (note: the file had been modified on disk since you last read it)";

describe("stripModifiedOnDiskInstruction", () => {
  it("drops the model-facing instruction", () => {
    expect(stripModifiedOnDiskInstruction(full)).toBe(short);
    expect(stripModifiedOnDiskInstruction(full + "\n")).toBe(short);
  });

  it("leaves other text unchanged", () => {
    expect(stripModifiedOnDiskInstruction("ok")).toBe("ok");
    expect(stripModifiedOnDiskInstruction(short)).toBe(short);
  });

  it("does not change the note in the middle of the text", () => {
    const mid = full + " trailing";
    expect(stripModifiedOnDiskInstruction(mid)).toBe(mid);
  });
});

describe("mergeStreamEntries", () => {
  const toolUse = { type: "assistant", message: { role: "assistant", content: [{ type: "tool_use", id: "t1", name: "Edit", input: {} }] } };

  it("applies to string and text-block results", () => {
    for (const content of [full, [{ type: "text", text: full }]]) {
      const entries = [toolUse, { type: "user", message: { role: "user", content: [{ type: "tool_result", tool_use_id: "t1", content }] } }].map(
        (e) => e as unknown as StreamEntry,
      );
      const item = mergeStreamEntries(entries).flatMap((g) => g.items).find((i) => i.kind === "tool_call");
      expect(item).toMatchObject({ kind: "tool_call", result: short });
    }
  });

  it("fixture contains the full note", () => {
    expect(JSON.stringify(modifiedOnDiskNoteLines)).toContain("Read it before edits");
  });
});
