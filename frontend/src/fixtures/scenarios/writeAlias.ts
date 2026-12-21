// Write called with the aliases `path` / `file_text` instead of `file_path` / `content`
export const writeAliasLines = [
  {
    type: "user",
    message: { role: "user", content: "棚卸しをファイルに書いて" },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [
        {
          type: "tool_use",
          id: "toolu_write_alias_1",
          name: "Write",
          input: { path: "/tmp/speed_inventory.md", file_text: "# 棚卸し\n\n| a | b |\n|---|---|\n| 1 | 2 |\n" },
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
          tool_use_id: "toolu_write_alias_1",
          content:
            "File created successfully at: /tmp/speed_inventory.md (file state is current in your context — no need to Read it back)\n\nNote: Write's parameters are named `file_path` and `content`. `path` was read as `file_path`. `file_text` was read as `content`.",
        },
      ],
    },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [
        {
          type: "tool_use",
          id: "toolu_write_alias_2",
          name: "Write",
          input: { file_path: "/tmp/azero.py", path: "/tmp/azero.py", content: "print(1)\n" },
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
          tool_use_id: "toolu_write_alias_2",
          content:
            "File created successfully at: /tmp/azero.py (file state is current in your context — no need to Read it back)\n\nNote: Write's parameters are named `file_path` and `content`. `path` repeated `file_path` and was ignored.",
        },
      ],
    },
  },
];
