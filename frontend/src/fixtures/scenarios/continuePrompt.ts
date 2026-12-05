// Continuation prompts the CLI inserts as isSynthetic user text (based on real
// stream data): one after a response with no visible output, one after the
// output token limit was hit, and one after a malformed tool call. Shown as short Japanese system rows.
export const continuePromptLines = [
  {
    type: "user",
    message: { role: "user", content: "設計案をまとめて" },
  },
  {
    type: "assistant",
    message: { role: "assistant", content: [{ type: "thinking", thinking: "..." }] },
  },
  {
    type: "user",
    isSynthetic: true,
    message: {
      role: "user",
      content: [
        { type: "text", text: "[Your previous response had no visible output. Please continue and produce a user-visible response.]" },
      ],
    },
  },
  {
    type: "assistant",
    message: { role: "assistant", content: [{ type: "text", text: "設計案は次のとおりです。…" }] },
  },
  {
    type: "user",
    isSynthetic: true,
    message: {
      role: "user",
      content: [
        {
          type: "text",
          text: "Output token limit hit. Resume directly — no apology, no recap of what you were doing. Pick up mid-thought if that is where the cut happened. Break remaining work into smaller pieces.",
        },
      ],
    },
  },
  {
    type: "assistant",
    message: { role: "assistant", content: [{ type: "text", text: "…続きです。" }] },
  },
  {
    type: "user",
    isSynthetic: true,
    message: {
      role: "user",
      content: [{ type: "text", text: "The previous response failed to produce a valid tool call. Please retry the tool call now." }],
    },
  },
  {
    type: "assistant",
    message: { role: "assistant", content: [{ type: "text", text: "ツール呼び出しをやり直します。" }] },
  },
];
