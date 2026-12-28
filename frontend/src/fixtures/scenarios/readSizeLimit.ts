// Read tool size-limit error with model-facing hints (based on real stream data)
export const readSizeLimitLines = [
  {
    type: "user",
    message: { role: "user", content: "stream.ts を読んで" },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [{ type: "tool_use", id: "toolu_read_big", name: "Read", input: { file_path: "/repo/frontend/src/models/stream.ts" } }],
    },
  },
  {
    type: "user",
    message: {
      role: "user",
      content: [
        {
          type: "tool_result",
          tool_use_id: "toolu_read_big",
          is_error: true,
          content:
            "File content (26201 tokens) exceeds maximum allowed tokens (25000). Use offset and limit parameters to read specific portions of the file, or search for specific content instead of reading the whole file. To read it anyway, up to what still fits in your context, call Read again with allow_large: true — only if you genuinely need all of it or the user asked for the whole file.",
        },
      ],
    },
  },
  {
    type: "assistant",
    message: { role: "assistant", content: [{ type: "text", text: "大きいので範囲を絞って読みます。" }] },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [{ type: "tool_use", id: "toolu_read_offset", name: "Read", input: { file_path: "/repo/frontend/src/models/stream.ts", offset: 800 } }],
    },
  },
  {
    type: "user",
    message: {
      role: "user",
      content: [
        {
          type: "tool_result",
          tool_use_id: "toolu_read_offset",
          is_error: true,
          content:
            "File content (66141 tokens) exceeds maximum allowed tokens (50000). That count is for the range asked for. With this offset, set limit to 136 or less, or search for specific content. To read it anyway, up to what still fits in your context, call Read again with allow_large: true — only if you genuinely need all of it or the user asked for the whole file.",
        },
      ],
    },
  },
];
