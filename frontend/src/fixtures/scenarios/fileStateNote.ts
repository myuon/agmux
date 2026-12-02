// Write/Edit results with Claude Code's model-facing note appended (based on real stream data)
const NOTE = "(file state is current in your context — no need to Read it back)";

export const fileStateNoteLines = [
  {
    type: "user",
    message: { role: "user", content: "状態ファイルを更新して" },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [
        { type: "tool_use", id: "toolu_fs_1", name: "Write", input: { file_path: "/tmp/state.json", content: '{"checked_at": "2026-11-29T04:10+0900"}\n' } },
      ],
    },
  },
  {
    type: "user",
    message: {
      role: "user",
      content: [{ type: "tool_result", tool_use_id: "toolu_fs_1", content: `The file /tmp/state.json has been updated successfully. ${NOTE}` }],
    },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [
        { type: "tool_use", id: "toolu_fs_2", name: "Edit", input: { file_path: "/tmp/notes.md", old_string: "foo", new_string: "bar" } },
      ],
    },
  },
  {
    type: "user",
    message: {
      role: "user",
      content: [{ type: "tool_result", tool_use_id: "toolu_fs_2", content: `The file /tmp/notes.md has been updated successfully. ${NOTE}` }],
    },
  },
];
