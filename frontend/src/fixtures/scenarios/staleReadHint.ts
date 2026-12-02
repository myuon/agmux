// Bash results with Claude Code's "[This command modified N file(s) you've previously read ...]"
// hint appended (based on real stream data). The hint is hidden in the UI.
export const staleReadHintLines = [
  {
    type: "user",
    message: { role: "user", content: "Card.tsx の変更をコミットして" },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [{ type: "tool_use", id: "toolu_stale_1", name: "Bash", input: { command: "git diff --stat" } }],
    },
  },
  {
    type: "user",
    message: {
      role: "user",
      content: [
        {
          type: "tool_result",
          tool_use_id: "toolu_stale_1",
          is_error: false,
          content:
            " app/components/Card.tsx | 2 +-\n 1 file changed, 1 insertion(+), 1 deletion(-)\n[This command modified 1 file you've previously read: app/components/Card.tsx. Call Read before editing.]",
        },
      ],
    },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [{ type: "tool_use", id: "toolu_stale_2", name: "Bash", input: { command: "git checkout -- ." } }],
    },
  },
  {
    type: "user",
    message: {
      role: "user",
      content: [
        {
          type: "tool_result",
          tool_use_id: "toolu_stale_2",
          is_error: false,
          content:
            "[This command modified 2 files you've previously read: a.ts, b.ts. Call Read before editing.]",
        },
      ],
    },
  },
];
