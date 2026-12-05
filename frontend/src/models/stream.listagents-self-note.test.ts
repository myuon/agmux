import { describe, expect, it } from "vitest";
import { mergeStreamEntries, rewriteListAgentsSelfNote, type StreamEntry } from "./stream";

const asEntries = (lines: unknown[]) => lines as unknown as StreamEntry[];

const LISTING = "Subagents (1):\n  a2f1289b4e91dc3db  ·  general-purpose  ·  running  ·  started 20m ago\n\nPeer sessions (1):\n  cove-3c [66ea22]  ·  interactive  ·  idle  ·  started 10d ago";
const REAL =
  "This session is income-lab-92 [adc04c] — the name other sessions use to message it (it is not listed below; a message to it would be a message to yourself).\n\n" +
  LISTING;

describe("rewriteListAgentsSelfNote", () => {
  it("replaces the leading sentence with the session name", () => {
    expect(rewriteListAgentsSelfNote(REAL)).toBe(`このセッション: income-lab-92 [adc04c]\n\n${LISTING}`);
  });

  it("handles the sentence alone", () => {
    expect(
      rewriteListAgentsSelfNote(
        "This session is agmux-0c [b92f86] — the name other sessions use to message it (it is not listed below; a message to it would be a message to yourself).",
      ),
    ).toBe("このセッション: agmux-0c [b92f86]");
  });

  it("leaves other text unchanged", () => {
    expect(rewriteListAgentsSelfNote(LISTING)).toBe(LISTING);
    const continued = "This session is being continued from a previous conversation that ran out of context.";
    expect(rewriteListAgentsSelfNote(continued)).toBe(continued);
  });
});

describe("ListAgents tool_result", () => {
  it("shows the session name instead of the model-facing sentence", () => {
    const groups = mergeStreamEntries(
      asEntries([
        {
          type: "assistant",
          message: { role: "assistant", content: [{ type: "tool_use", id: "t1", name: "ListAgents", input: {} }] },
        },
        {
          type: "user",
          message: { role: "user", content: [{ type: "tool_result", tool_use_id: "t1", content: REAL }] },
        },
      ]),
    );
    const item = groups.flatMap((g) => g.items).find((i) => i.kind === "tool_call");
    expect(item).toMatchObject({ kind: "tool_call", result: `このセッション: income-lab-92 [adc04c]\n\n${LISTING}` });
  });
});
