// Tool results with <system-reminder> notes added by Claude Code (based on real stream data)
export const systemReminderLines = [
  {
    type: "user",
    message: { role: "user", content: "設定ファイルとメモを読んで" },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [
        { type: "tool_use", id: "toolu_sysrem_1", name: "Read", input: { file_path: "/Users/example/repo/empty.txt" } },
        { type: "tool_use", id: "toolu_sysrem_2", name: "Read", input: { file_path: "/Users/example/.claude/memory/note.md" } },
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
          tool_use_id: "toolu_sysrem_1",
          content: "<system-reminder>Warning: the file exists but the contents are empty.</system-reminder>",
        },
        {
          type: "tool_result",
          tool_use_id: "toolu_sysrem_2",
          content:
            "<system-reminder>This memory is 74 days old. Memories are point-in-time observations, not live state — claims about code behavior or file:line citations may be outdated. Verify against current code before asserting as fact.</system-reminder>\n1\t---\n2\tname: example-note\n3\tdescription: 例のメモ\n4\t---\n5\t\n6\t本文\n",
        },
      ],
    },
  },
  {
    type: "assistant",
    message: { role: "assistant", content: [{ type: "text", text: "empty.txt は空でした。メモは古い可能性があります。" }] },
  },
  {
    type: "user",
    isSynthetic: true,
    message: {
      role: "user",
      content: [
        {
          type: "text",
          text: "<system-reminder>\nThese configured MCP servers failed to connect: plugin:data:definite (ENDPOINT_NOT_FOUND). A ToolSearch query that contains a server's name connects to it again, with waits between tries, so if the server is still starting, wait and search again. Treat this as a connection failure, not a missing capability.\n</system-reminder>",
        },
      ],
    },
  },
  {
    type: "user",
    isSynthetic: true,
    message: {
      role: "user",
      content: [
        {
          type: "text",
          text: '<system-reminder>\nWebFetch is not available directly in this context — use the Agent tool with subagent_type: "web-fetch" to read web pages instead.\n</system-reminder>',
        },
      ],
    },
  },
  {
    type: "user",
    isSynthetic: true,
    message: { role: "user", content: [{ type: "text", text: "<system-reminder>\nSome other note from the harness.\n</system-reminder>" }] },
  },
  // Notice right after a ToolSearch result, where "Tool loaded." may also appear
  {
    type: "assistant",
    message: { role: "assistant", content: [{ type: "tool_use", id: "toolu_sysrem_3", name: "ToolSearch", input: { query: "select:WebFetch" } }] },
  },
  {
    type: "user",
    message: { role: "user", content: [{ type: "tool_result", tool_use_id: "toolu_sysrem_3", content: "No matching deferred tools found" }] },
  },
  {
    type: "user",
    isSynthetic: true,
    message: {
      role: "user",
      content: [
        {
          type: "text",
          text: "<system-reminder>\nThese configured MCP servers failed to connect: claude.ai Example (404). A ToolSearch query that contains a server's name connects to it again, with waits between tries, so if the server is still starting, wait and search again. Treat this as a connection failure, not a missing capability.\n</system-reminder>",
        },
      ],
    },
  },
];
