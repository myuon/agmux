import { describe, expect, it } from "vitest";
import { mergeStreamEntries, rewriteClaudeDocsStagedWithErrors, type StreamEntry } from "./stream";

const asEntries = (lines: unknown[]) => lines as unknown as StreamEntry[];

const JSON_PART = '{"verdict":"allow","acks":[{"verdict":"allow","outcome":"staged-with-errors"}]}';
const HINT =
  'staged-with-errors: the code did not compile — it landed in the draft only, and the published widget (if any) is unchanged. Fix the report.diagnostics in this ack (each carries the offending snippet verbatim), then re-send the fixed source as ONE update {engine:"widget", kind:"draft", code:"<fixed tsx>", basePub:<the node\'s current pub, 0 if it has never published>} — that call validates and publishes inline; there is no separate publish step. Entries with class:"hint" are non-blocking authoring nudges (the code compiled past them) — address them when convenient; the other classes are what blocked the compile.';
const NOTE = "コンパイルできず、下書きにだけ保存されました（公開済みのウィジェットは変更なし）";

describe("rewriteClaudeDocsStagedWithErrors", () => {
  it("keeps the fact and drops the instructions for a single update", () => {
    expect(rewriteClaudeDocsStagedWithErrors(`${JSON_PART}\n\n⚠ ${HINT}`)).toBe(`${JSON_PART}\n\n⚠ ${NOTE}`);
  });

  it("keeps the batch member number and the lines around it", () => {
    expect(
      rewriteClaudeDocsStagedWithErrors(
        `${JSON_PART}\n\n⚠ batch member 0: ${HINT}\n⚠ batch member 2: ${HINT}\nother line`,
      ),
    ).toBe(`${JSON_PART}\n\n⚠ batch member 0: ${NOTE}\n⚠ batch member 2: ${NOTE}\nother line`);
  });

  it("leaves other text unchanged", () => {
    expect(rewriteClaudeDocsStagedWithErrors(JSON_PART)).toBe(JSON_PART);
    const other = "⚠ staged-with-errors: something else happened.";
    expect(rewriteClaudeDocsStagedWithErrors(other)).toBe(other);
  });
});

describe("Claude Docs batch tool_result", () => {
  it("does not show the model-facing instruction", () => {
    const groups = mergeStreamEntries(
      asEntries([
        {
          type: "assistant",
          message: {
            role: "assistant",
            content: [{ type: "tool_use", id: "t1", name: "mcp__claude_ai_Claude_Docs__batch", input: {} }],
          },
        },
        {
          type: "user",
          message: {
            role: "user",
            content: [
              {
                type: "tool_result",
                tool_use_id: "t1",
                content: [{ type: "text", text: `${JSON_PART}\n\n⚠ batch member 0: ${HINT}` }],
              },
            ],
          },
        },
      ]),
    );
    const item = groups.flatMap((g) => g.items).find((i) => i.kind === "tool_call");
    expect(item).toMatchObject({ kind: "tool_call", result: `${JSON_PART}\n\n⚠ batch member 0: ${NOTE}` });
  });
});
