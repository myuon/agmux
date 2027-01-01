import { describe, expect, it } from "vitest";
import { mergeStreamEntries, type StreamEntry } from "./stream";

const asEntries = (lines: unknown[]) => lines as unknown as StreamEntry[];
const synthetic = (text: string) => ({
  type: "user",
  isSynthetic: true,
  message: { role: "user", content: [{ type: "text", text }] },
});

describe("isSynthetic user text", () => {
  it("shows the compaction summary as a system row, not a user bubble", () => {
    const text = "This session is being continued from a previous conversation that ran out of context.\nSummary...";
    const groups = mergeStreamEntries(asEntries([synthetic(text)]));
    expect(groups).toEqual([
      { role: "system", items: [{ kind: "system_event", eventType: "compact_summary", label: "コンパクション後の要約", detail: text }] },
    ]);
  });

  it("drops the tools-used tag, the transcript pointer and the resume instructions from the compaction summary", () => {
    const head = "This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.";
    const transcript = "If you need specific details from before compaction (like exact code snippets, error messages, or content you generated), read the full transcript at: /tmp/x.jsonl";
    const resume = "Continue the conversation from where it left off without asking the user any further questions. Resume directly — do not acknowledge the summary.";
    const after = "The messages after this summary are the most recent messages from before compaction, kept verbatim.";
    const wrapped = `${head}\n\n<system-reminder>\n<tools-used-before-summary>Agent, Bash</tools-used-before-summary>\n</system-reminder>\nSummary:\n1. Intent\n\n${transcript}\n${resume}\n\n${after}`;
    const bare = `${head}\n\n<tools-used-before-summary>Agent, Bash</tools-used-before-summary>\nSummary:\n1. Intent\n\n${transcript}\n${resume}`;
    const withoutResume = `${head}\n\nSummary:\n1. Intent\n\n${transcript}\n\n${after}`;
    const expected = `${head}\n\nSummary:\n1. Intent`;
    for (const text of [wrapped, bare, withoutResume]) {
      const groups = mergeStreamEntries(asEntries([synthetic(text)]));
      expect(groups[0].items[0]).toMatchObject({ eventType: "compact_summary", detail: expected });
    }
  });

  it("removes every transcript pointer repeated at the end of the compaction summary", () => {
    const body = "This session is being continued from a previous conversation that ran out of context.\n\nSummary:\n1. Intent";
    const transcript = "If you need specific details from before compaction (like exact code snippets, error messages, or content you generated), read the full transcript at: /tmp/x.jsonl";
    const reworded = "If details from before compaction are needed, the full transcript is at: /tmp/x.jsonl";
    const resume = "Continue the conversation from where it left off without asking the user any further questions. Resume directly.";
    const after = "The messages after this summary are the most recent messages from before compaction, kept verbatim.";
    for (const first of [transcript, reworded]) {
      for (const tail of [`\n\n${after}`, `\n${resume}\n\n${after}`]) {
        const groups = mergeStreamEntries(asEntries([synthetic(`${body}\n\n${first}\n\n${transcript}${tail}`)]));
        expect(groups[0].items[0]).toMatchObject({ eventType: "compact_summary", detail: body });
      }
    }
  });

  it("keeps a transcript pointer quoted in the middle of the compaction summary", () => {
    const transcript = "If you need specific details from before compaction, read the full transcript at: /tmp/x.jsonl";
    const body = `This session is being continued from a previous conversation that ran out of context.\n\nSummary:\n${transcript}\n2. Next`;
    const groups = mergeStreamEntries(asEntries([synthetic(`${body}\n\n${transcript}`)]));
    expect(groups[0].items[0]).toMatchObject({ eventType: "compact_summary", detail: body });
  });

  it("keeps the Stop hook feedback body visible", () => {
    const groups = mergeStreamEntries(asEntries([synthetic("Stop hook feedback:\nSTATE.md を更新してください")]));
    expect(groups[0].role).toBe("system");
    expect(groups[0].items[0]).toMatchObject({
      kind: "system_event",
      eventType: "stop_hook_feedback",
      label: "Stop フックのフィードバック",
      detail: "STATE.md を更新してください",
    });
  });

  it("labels the image scale note", () => {
    const text = "[Image: original 2880x1280, displayed at 2576x1145. Multiply coordinates by 1.12 to map to original image.]";
    const groups = mergeStreamEntries(asEntries([synthetic(text)]));
    expect(groups[0]).toMatchObject({ role: "system", items: [{ eventType: "image_scale_note", detail: text }] });
  });

  it("labels the safety classifier stop notice", () => {
    const text =
      "Your response above was stopped by a safety classifier — this is not a tool or API error. The rest of it was withheld, and tool calls in it that had not finished did not run. Do not produce that content again, even reworded.";
    const groups = mergeStreamEntries(asEntries([synthetic(text)]));
    expect(groups[0]).toMatchObject({
      role: "system",
      items: [{ eventType: "safety_classifier_stop", label: expect.stringContaining("応答を打ち切りました"), detail: text }],
    });
  });

  it("labels the CLI continuation prompts in Japanese", () => {
    const cases = [
      {
        text: "[Your previous response had no visible output. Please continue and produce a user-visible response.]",
        eventType: "no_visible_output_continue",
        label: "応答に表示できる出力がなかったため、続きを促しました",
      },
      {
        text: "Output token limit hit. Resume directly — no apology, no recap of what you were doing. Pick up mid-thought if that is where the cut happened. Break remaining work into smaller pieces.",
        eventType: "output_token_limit_continue",
        label: "出力トークンの上限に達したため、続きを促しました",
      },
      {
        text: "The previous response failed to produce a valid tool call. Please retry the tool call now.",
        eventType: "invalid_tool_call_retry",
        label: "ツール呼び出しが不正だったため、再試行を促しました",
      },
    ];
    for (const { text, eventType, label } of cases) {
      const groups = mergeStreamEntries(asEntries([synthetic(text)]));
      expect(groups).toEqual([{ role: "system", items: [{ kind: "system_event", eventType, label }] }]);
    }
  });

  it("does not label a continuation prompt followed by other text", () => {
    for (const text of [
      "[Your previous response had no visible output. Please continue and produce a user-visible response.]\nextra",
      "Output token limit hit. Something else.",
      "The previous response failed to produce a valid tool call. Something else.",
    ]) {
      const groups = mergeStreamEntries(asEntries([synthetic(text)]));
      expect(groups[0].items[0]).toMatchObject({ eventType: "synthetic_user_text", detail: text });
    }
  });
  it("shows only the server list for an MCP connection failure note", () => {
    const text =
      "<system-reminder>\nThese configured MCP servers failed to connect: plugin:data:definite (ENDPOINT_NOT_FOUND), my.server (TIMEOUT). A ToolSearch query that contains a server's name connects to it again, with waits between tries, so if the server is still starting, wait and search again. Treat this as a connection failure, not a missing capability.\n</system-reminder>";
    const groups = mergeStreamEntries(asEntries([synthetic(text)]));
    expect(groups[0]).toEqual({
      role: "system",
      items: [
        {
          kind: "system_event",
          eventType: "mcp_connect_failed",
          label: "MCP サーバーに接続できませんでした",
          detail: "plugin:data:definite (ENDPOINT_NOT_FOUND), my.server (TIMEOUT)",
        },
      ],
    });
  });

  it("labels the WebFetch unavailable notice without the instruction for the model", () => {
    const text =
      '<system-reminder>\nWebFetch is not available directly in this context — use the Agent tool with subagent_type: "web-fetch" to read web pages instead.\n</system-reminder>';
    const groups = mergeStreamEntries(asEntries([synthetic(text)]));
    expect(groups[0]).toEqual({
      role: "system",
      items: [
        {
          kind: "system_event",
          eventType: "tool_not_available",
          label: "WebFetch を直接使えないため、サブエージェント（web-fetch）を使うよう案内しました",
        },
      ],
    });
  });

  it("does not label a WebFetch unavailable notice with other wording", () => {
    const text = "WebFetch is not available directly in this context. Something else.";
    const groups = mergeStreamEntries(asEntries([synthetic(`<system-reminder>\n${text}\n</system-reminder>`)]));
    expect(groups[0].items[0]).toMatchObject({ eventType: "synthetic_user_text", detail: text });
  });

  it("removes the <system-reminder> wrapper from other notes and keeps their text", () => {
    const groups = mergeStreamEntries(asEntries([synthetic("<system-reminder>\nSome note\n</system-reminder>")]));
    expect(groups[0].items[0]).toMatchObject({ eventType: "synthetic_user_text", detail: "Some note" });
  });

  it("labels the retry instruction after a response cut off mid-stream", () => {
    const text =
      "Your response above was cut off mid-stream and only your next message is delivered. Write the complete response again from the start — no apology, no mention of the cut-off.";
    const groups = mergeStreamEntries(asEntries([synthetic(text)]));
    expect(groups[0]).toMatchObject({
      role: "system",
      items: [{ eventType: "cut_off_retry", label: "応答が途中で切れたため、最初から書き直すよう促しました" }],
    });
  });

  it("does not label a cut-off notice with other wording", () => {
    const text = "Your response above was cut off mid-stream. Something else.";
    const groups = mergeStreamEntries(asEntries([synthetic(text)]));
    expect(groups[0].items[0]).toMatchObject({ eventType: "synthetic_user_text", detail: text });
  });

  it("still shows ordinary user text as a user bubble", () => {
  const groups = mergeStreamEntries(
    asEntries([{ type: "user", message: { role: "user", content: [{ type: "text", text: "hello" }] } }]),
  );
  expect(groups).toEqual([{ role: "user", items: [{ kind: "text", text: "hello" }] }]);
});
});
