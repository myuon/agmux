// Bash results with no output: Claude Code puts a model-facing placeholder in the tool_result (based on real stream data)
export const bashNoOutputLines = [
  {
    type: "user",
    message: { role: "user", content: "作業用ディレクトリを作って" },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [{ type: "tool_use", id: "toolu_no_1", name: "Bash", input: { command: "mkdir -p /tmp/work", description: "Create work directory" } }],
    },
  },
  {
    type: "user",
    message: {
      role: "user",
      content: [{ type: "tool_result", tool_use_id: "toolu_no_1", content: "(Bash completed with no output)", is_error: false }],
    },
    tool_use_result: { stdout: "", stderr: "", interrupted: false },
  },
  {
    type: "assistant",
    message: { role: "assistant", content: [{ type: "text", text: "作成しました。" }] },
  },
];
