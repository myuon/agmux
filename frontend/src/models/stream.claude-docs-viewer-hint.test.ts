import { describe, expect, it } from "vitest";
import { mergeStreamEntries, rewriteClaudeDocsViewerHint, type StreamEntry } from "./stream";

const asEntries = (lines: unknown[]) => lines as unknown as StreamEntry[];

const JSON_PART = '{"verdict":"allow","frame":{"url":"https://claude.ai/artifact/L7uTLFmMXuEDKvzyqmBcxQ"}}';
const HINT =
  "The doc's viewer is at https://claude.ai/artifact/L7uTLFmMXuEDKvzyqmBcxQ — NOT open for the user yet. Open it NOW, before you fill any section: your very next message says one short chat line — outline up; now <topic> — and, in that same message, calls your Artifact tool's `open` action with this URL.\n\nWhen the doc is ready, hand off with one short line.";
const REAL = `${JSON_PART}\n\n${HINT}`;
const EXPECTED = `${JSON_PART}\n\nドキュメント: https://claude.ai/artifact/L7uTLFmMXuEDKvzyqmBcxQ`;

describe("rewriteClaudeDocsViewerHint", () => {
  it("replaces the trailing instruction with the doc URL", () => {
    expect(rewriteClaudeDocsViewerHint(REAL)).toBe(EXPECTED);
  });

  it("leaves other text unchanged", () => {
    expect(rewriteClaudeDocsViewerHint(JSON_PART)).toBe(JSON_PART);
    const other = "The doc's viewer is at https://claude.ai/artifact/x and is open.";
    expect(rewriteClaudeDocsViewerHint(other)).toBe(other);
  });

  it("replaces the hint after staged-with-errors lines", () => {
    const warn = "⚠ batch member 2: コンパイルできず、下書きにだけ保存されました";
    expect(rewriteClaudeDocsViewerHint(`${JSON_PART}\n${warn}\n\n${HINT}`)).toBe(
      `${JSON_PART}\n${warn}\n\nドキュメント: https://claude.ai/artifact/L7uTLFmMXuEDKvzyqmBcxQ`,
    );
  });

  it("keeps the text after the wording when a file or log only quotes it", () => {
    const quotes = [
      `1\timport x from "y";\n2\t// ${HINT}\n3\tconst after = 1;`,
      `import x from "y";\n${HINT}\nconst after = 1;`,
      `{\n  "a": 1\n}\nlog\n\n${HINT}\nafter`,
      `${HINT}\nafter`,
    ];
    for (const text of quotes) expect(rewriteClaudeDocsViewerHint(text)).toBe(text);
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
            content: [{ type: "tool_result", tool_use_id: "t1", content: [{ type: "text", text: REAL }] }],
          },
        },
      ]),
    );
    const item = groups.flatMap((g) => g.items).find((i) => i.kind === "tool_call");
    expect(item).toMatchObject({ kind: "tool_call", result: EXPECTED });
  });
});
