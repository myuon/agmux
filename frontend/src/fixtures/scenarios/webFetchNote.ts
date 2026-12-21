// WebFetch result truncated at 100000 chars, starting with the source note and ending with Claude Code's model-facing note (based on real stream data)
export const webFetchNoteLines = [
  { type: "user", message: { role: "user", content: "この論文の数値をまとめて" } },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [{ type: "tool_use", id: "toolu_wfnote_1", name: "WebFetch", input: { url: "https://example.com/paper", prompt: "数値をまとめて" } }],
    },
  },
  {
    type: "user",
    message: {
      role: "user",
      content: [
        {
          type: "tool_result",
          tool_use_id: "toolu_wfnote_1",
          content:
            "[WebFetch note: this answer is from https://example.com/paper]\n\n**Numeric summary**\n\n| Asset | Sharpe |\n|---|---|\n| BTC | 1.80 |\n| ETH | 2.55 |\n\n[WebFetch note: this page's text is 126998 characters long and the answer above covers only characters 0 to 100000; the final 26998 were not read — to read on, call WebFetch again with the same url and offset: 100000.]",
        },
      ],
    },
  },
  { type: "assistant", message: { role: "assistant", content: [{ type: "text", text: "BTC の Sharpe は 1.80 でした。" }] } },
];
