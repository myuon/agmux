// Edit result with the "modified on disk" note (based on real stream data)
export const modifiedOnDiskNoteLines = [
  {
    type: "user",
    message: { role: "user", content: "main.rs の起動メッセージを直して" },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [
        {
          type: "tool_use",
          id: "toolu_disk_1",
          name: "Edit",
          input: { file_path: "/path/src/main.rs", old_string: "Hello", new_string: "Hello, agmux" },
        },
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
          tool_use_id: "toolu_disk_1",
          content:
            "The file /path/src/main.rs has been updated successfully. (note: the file had been modified on disk since you last read it — the edit applied cleanly, but the file contains other changes not in your context. Read it before edits that depend on surrounding content.)",
        },
      ],
    },
  },
];
