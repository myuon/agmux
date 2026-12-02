// WebFetch result with a harness note in the middle (based on real stream data)
const note =
  "[The verbatim page text stops here, 39956 of 125779 characters in; re-fetching this URL returns the same split. What follows is a model-extracted summary, for your request, of the remaining 85823 characters.]";

export const webFetchSplitNoteLines = [
  { type: "user", message: { role: "user", content: "このページの内容を要約して" } },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [
        { type: "tool_use", id: "toolu_wf_1", name: "WebFetch", input: { url: "https://example.com/long-page", prompt: "要約して" } },
      ],
    },
  },
  {
    type: "user",
    message: {
      role: "user",
      content: [
        {
          type: "tool_result",
          tool_use_id: "toolu_wf_1",
          content:
            "# Long Page\n\nここはページ本文の冒頭部分です。\n\n" + note + "\n\n## Summary\n\n- 残りの部分の要約その1\n- 残りの部分の要約その2",
        },
      ],
    },
  },
  {
    type: "assistant",
    message: { role: "assistant", content: [{ type: "text", text: "ページの要約を取得しました。" }] },
  },
];
