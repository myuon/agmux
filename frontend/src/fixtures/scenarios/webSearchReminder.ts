// WebSearch result ending with the model-facing REMINDER sentence (based on real stream data)
export const webSearchReminderLines = [
  { type: "user", message: { role: "user", content: "ノーコードツールの料金を調べて" } },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [{ type: "tool_use", id: "toolu_wsrem_1", name: "WebSearch", input: { query: "ノーコードツール 料金 2026" } }],
    },
  },
  {
    type: "user",
    message: {
      role: "user",
      content: [
        {
          type: "tool_result",
          tool_use_id: "toolu_wsrem_1",
          content:
            'Web search results for query: "ノーコードツール 料金 2026"\n\nLinks: [{"title":"saas price change survey 2026","url":"https://example.com/saas-price-change-survey-2026"},{"title":"ノーコード料金比較","url":"https://example.org/nocode-pricing"},{"title":"","url":"https://example.net/blog/2026"}]\n\n2026年は複数のノーコードツールで料金改定がありました。\n\n\nREMINDER: You MUST include the sources above in your response to the user using markdown hyperlinks.',
        },
      ],
    },
  },
  { type: "assistant", message: { role: "assistant", content: [{ type: "text", text: "2026年は料金改定が相次ぎました。" }] } },
];
