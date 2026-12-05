// Read result of a non-UTF-8 file with the model-facing note (based on real stream data)
export const nonUtf8ReadLines = [
  {
    type: "user",
    message: { role: "user", content: "notes.txt を読んで" },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [{ type: "tool_use", id: "toolu_nonutf8_1", name: "Read", input: { file_path: "/Users/example/repo/notes.txt" } }],
    },
  },
  {
    type: "user",
    message: {
      role: "user",
      content: [
        {
          type: "tool_result",
          tool_use_id: "toolu_nonutf8_1",
          content: [
            {
              type: "text",
              text: "1\t# notes\n2\tcaf\uFFFD\n3\t\n\n[This file is not valid UTF-8: it uses a legacy encoding such as Windows-1252, Shift-JIS or GBK, or it is binary. Its undecodable bytes show above as U+FFFD. Edit and Write will refuse it: change it with a shell command that keeps its encoding, or ask the user whether to convert it to UTF-8.]",
            },
          ],
        },
      ],
    },
  },
  {
    type: "assistant",
    message: { role: "assistant", content: [{ type: "text", text: "notes.txt は UTF-8 ではありませんでした。" }] },
  },
];
