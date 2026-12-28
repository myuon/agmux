import { describe, expect, it } from "vitest";
import { mergeStreamEntries, stripSystemReminderTag, type StreamEntry } from "./stream";

const asEntries = (lines: unknown[]) => lines as unknown as StreamEntry[];

const emptyWarning = "<system-reminder>Warning: the file exists but the contents are empty.</system-reminder>";
const memoryNote =
  "<system-reminder>This memory is 74 days old. Verify against current code.</system-reminder>\n1\t---\n2\tname: example\n";

describe("stripSystemReminderTag", () => {
  it("removes tags that wrap the whole result", () => {
    expect(stripSystemReminderTag(emptyWarning)).toBe("Warning: the file exists but the contents are empty.");
  });

  it("keeps text that follows the closing tag", () => {
    expect(stripSystemReminderTag(memoryNote)).toBe("This memory is 74 days old. Verify against current code.\n1\t---\n2\tname: example");
  });

  it("replaces the memory age caveat with a short label and keeps the body", () => {
    const full =
      "<system-reminder>This memory is 12 days old. Memories are point-in-time observations, not live state — claims about code behavior or file:line citations may be outdated. Verify against current code before asserting as fact.</system-reminder>\n1\t---\n2\tname: example\n";
    expect(stripSystemReminderTag(full)).toBe("（12日前のメモ）\n1\t---\n2\tname: example");
    const oneDay = full.replace("12 days", "1 day");
    expect(stripSystemReminderTag(oneDay)).toBe("（1日前のメモ）\n1\t---\n2\tname: example");
  });

  it("leaves text without a leading tag unchanged", () => {
    expect(stripSystemReminderTag("ok")).toBe("ok");
    expect(stripSystemReminderTag("prefix <system-reminder>x</system-reminder>")).toBe("prefix <system-reminder>x</system-reminder>");
  });
});

describe("tool_result with <system-reminder>", () => {
  const toolUse = {
    type: "assistant",
    message: { role: "assistant", content: [{ type: "tool_use", id: "t1", name: "Read", input: { file_path: "/tmp/empty.txt" } }] },
  };
  const findResult = (content: unknown) => {
    const groups = mergeStreamEntries(
      asEntries([toolUse, { type: "user", message: { role: "user", content: [{ type: "tool_result", tool_use_id: "t1", content }] } }]),
    );
    return groups.flatMap((g) => g.items).find((i) => i.kind === "tool_call") as { result?: string } | undefined;
  };

  it("strips the tags from string content", () => {
    expect(findResult(emptyWarning)?.result).toBe("Warning: the file exists but the contents are empty.");
  });

  it("strips the tags from text-block array content", () => {
    const r = findResult([{ type: "text", text: memoryNote }])?.result;
    expect(r).not.toContain("system-reminder");
    expect(r).toContain("2\tname: example");
  });
});
