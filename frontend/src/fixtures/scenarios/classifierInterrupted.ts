// A tool call interrupted because a safety classifier stopped the response (based on real stream data)
export const classifierInterruptedLines = [
  { type: "user", message: { role: "user", content: "テストを実行して" } },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [{ type: "tool_use", id: "toolu_cls_1", name: "Bash", input: { command: "make test" } }],
    },
  },
  {
    type: "user",
    message: {
      role: "user",
      content: [
        {
          type: "tool_result",
          tool_use_id: "toolu_cls_1",
          is_error: true,
          content:
            "Interrupted: the response that made this tool call was stopped by a safety classifier while the call was running; it may have partially or fully completed.",
        },
      ],
    },
    tool_result_meta: [{ id: "toolu_cls_1", non_execution_kind: "interrupted" }],
  },
];
