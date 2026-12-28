// Tool errors wrapped in <tool_use_error> by Claude Code (based on real stream data)
export const toolUseErrorLines = [
  {
    type: "user",
    message: { role: "user", content: "ログの末尾を確認して" },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [{ type: "tool_use", id: "toolu_err_1", name: "bash", input: { command: "tail -n 2 sa8r.log" } }],
    },
  },
  {
    type: "user",
    message: {
      role: "user",
      content: [
        {
          type: "tool_result",
          tool_use_id: "toolu_err_1",
          is_error: true,
          content: "<tool_use_error>Error: No such tool available: bash. Tool names are case-sensitive: call Bash instead.</tool_use_error>",
        },
      ],
    },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [{ type: "tool_use", id: "toolu_err_2", name: "Bash", input: { command: "sleep 118 && tail -n 2 sa8r.log" } }],
    },
  },
  {
    type: "user",
    message: {
      role: "user",
      content: [
        {
          type: "tool_result",
          tool_use_id: "toolu_err_2",
          is_error: true,
          content:
            "<tool_use_error>Blocked: sleep 118 followed by: tail -n 2 sa8r.log. To wait for a condition, use Monitor with an until-loop (e.g. `until <check>; do sleep 2; done`). To wait for a command you started, use run_in_background: true.</tool_use_error>",
        },
      ],
    },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [{ type: "tool_use", id: "toolu_err_3", name: "Monitor", input: { command: "tail -f sa8r.log" } }],
    },
  },
  {
    type: "user",
    message: {
      role: "user",
      content: [
        {
          type: "tool_result",
          tool_use_id: "toolu_err_3",
          is_error: true,
          content:
            "<tool_use_error>InputValidationError: Monitor failed due to the following issue:\nThe required parameter `description` is missing\n\nThis tool's schema was not sent to the API — it was not in the discovered-tool set derived from message history. Load the tool first: call ToolSearch with query \"select:Monitor\", then retry this call. For reference, this tool's input schema is: {\"type\":\"object\",\"properties\":{\"description\":{\"type\":\"string\"},\"command\":{\"type\":\"string\"}},\"required\":[\"description\"]}</tool_use_error>",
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
          id: "toolu_err_4",
          name: "Read",
          input: { __unparsedToolInput: { raw: '{"file_path": "/tmp/parser.rs", "offset": 1280, 1310}', len: 54 } },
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
          tool_use_id: "toolu_err_4",
          is_error: true,
          content:
            '<tool_use_error>InputValidationError: Read was called with input that could not be parsed as JSON.\nYou sent (first 54 of 54 bytes): {"file_path": "/tmp/parser.rs", "offset": 1280, 1310}\nCommon causes: unescaped backslashes in file paths (use / or \\\\), unescaped control characters, or truncated output. Retry with valid JSON.</tool_use_error>',
        },
      ],
    },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [
        { type: "tool_use", id: "toolu_err_5", name: "Write", input: { file_path: "/tmp/results/summary.md", content: "# summary\n" } },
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
          tool_use_id: "toolu_err_5",
          is_error: true,
          content:
            "<tool_use_error>Subagents should return findings as text, not write report files. Include this content in your final response instead.</tool_use_error>",
        },
      ],
    },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [
        { type: "tool_use", id: "toolu_err_6", name: "Monitor", input: { description: "ビルド待ち", command: "tail -f build.log", timeout_ms: 7200000 } },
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
          tool_use_id: "toolu_err_6",
          is_error: true,
          content:
            '<tool_use_error>InputValidationError: [\n  {\n    "origin": "number",\n    "code": "too_big",\n    "maximum": 3600000,\n    "inclusive": true,\n    "path": [\n      "timeout_ms"\n    ],\n    "message": "timeout_ms must be ≤ 3600000"\n  }\n]</tool_use_error>',
        },
      ],
    },
  },
];
