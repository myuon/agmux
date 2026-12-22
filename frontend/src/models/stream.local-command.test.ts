import { describe, expect, it } from "vitest";
import { mergeStreamEntries, type StreamEntry } from "./stream";

const asEntries = (lines: unknown[]) => lines as unknown as StreamEntry[];

describe("local command output replayed as a user message", () => {
  it("shows /compact output as a system row without the tags", () => {
    const groups = mergeStreamEntries(asEntries([
      { type: "user", message: { role: "user", content: "<local-command-stdout>Compacted </local-command-stdout>" }, isReplay: true, local_command_run: { command: "compact", args: "" } },
    ]));
    expect(groups).toEqual([
      { role: "system", items: [{ kind: "system_event", eventType: "local_command_stdout", label: "/compact の出力", detail: "Compacted" }] },
    ]);
  });

  it("labels it generically when the command is unknown", () => {
    const groups = mergeStreamEntries(asEntries([
      { type: "user", message: { role: "user", content: "<local-command-stdout>Compacted </local-command-stdout>" }, isReplay: true },
    ]));
    expect(groups).toEqual([
      { role: "system", items: [{ kind: "system_event", eventType: "local_command_stdout", label: "ローカルコマンドの出力", detail: "Compacted" }] },
    ]);
  });

  it("handles stderr in a text block", () => {
    const groups = mergeStreamEntries(asEntries([
      { type: "user", message: { role: "user", content: [{ type: "text", text: "<local-command-stderr>Error: boom</local-command-stderr>" }] } },
    ]));
    expect(groups[0]).toEqual({ role: "system", items: [{ kind: "system_event", eventType: "local_command_stderr", label: "ローカルコマンドのエラー出力", detail: "Error: boom" }] });
  });

  it("keeps ordinary user text that merely mentions the tag", () => {
    const text = "what does <local-command-stdout>x</local-command-stdout> mean?";
    const groups = mergeStreamEntries(asEntries([{ type: "user", message: { role: "user", content: text } }]));
    expect(groups[0].role).toBe("user");
  });
});
