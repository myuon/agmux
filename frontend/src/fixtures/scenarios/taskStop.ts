// TaskStop results are a JSON object repeating the whole command (based on real stream data)
const command = "f=/tmp/run.out\nwhile true; do\n  if grep -q 'stopped\\|Traceback' $f; then break; fi\n  sleep 120\ndone";

export const taskStopLines = [
  {
    type: "user",
    message: { role: "user", content: "監視を止めて" },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [{ type: "tool_use", id: "toolu_stop_1", name: "TaskStop", input: { task_id: "b10v45hvn" } }],
    },
  },
  {
    type: "user",
    message: {
      role: "user",
      content: [
        {
          type: "tool_result",
          tool_use_id: "toolu_stop_1",
          content: JSON.stringify({
            message: `Successfully stopped task: b10v45hvn (${command})`,
            task_id: "b10v45hvn",
            task_type: "local_bash",
            command,
          }),
        },
      ],
    },
  },
];
