// Edit / Read errors with model-facing instructions (based on real stream data)
export const fileToolErrorLines = [
  {
    type: "user",
    message: {
      role: "user",
      content: "ファイルを修正して",
    },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [
        {
          type: "tool_use",
          id: "toolu_file_err_1",
          name: "Edit",
          input: {
            file_path: "/tmp/app/main.go",
            old_string: "a",
            new_string: "b",
          },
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
          tool_use_id: "toolu_file_err_1",
          is_error: true,
          content: "<tool_use_error>File has been modified since read, either by the user or by a linter. Read it again before attempting to write it.</tool_use_error>",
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
          id: "toolu_file_err_2",
          name: "Edit",
          input: {
            file_path: "/tmp/app/server.go",
            old_string: "\t\t\"timeoutSeconds\": timeoutSeconds,",
            new_string: "b",
          },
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
          tool_use_id: "toolu_file_err_2",
          is_error: true,
          content: "<tool_use_error>Found 2 matches of the string to replace, but replace_all is false. To replace all occurrences, set replace_all to true. To replace only one occurrence, please provide more context to uniquely identify the instance.\nString: \t\t\"timeoutSeconds\": timeoutSeconds,</tool_use_error>",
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
          id: "toolu_file_err_3",
          name: "Edit",
          input: {
            file_path: "/tmp/app/Row.tsx",
            old_string: "<Row label=\"完了\" />",
            new_string: "b",
          },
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
          tool_use_id: "toolu_file_err_3",
          is_error: true,
          content: "<tool_use_error>String to replace not found in file.\nString: <Row label=\"完了\" />\n(note: Edit also tried swapping \\uXXXX escapes and their characters; neither form matched, so the mismatch is likely elsewhere in old_string. Re-read the file and copy the exact surrounding text.)</tool_use_error>",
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
          id: "toolu_file_err_4",
          name: "Read",
          input: {
            file_path: "/tmp/video/scene.mp4",
          },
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
          tool_use_id: "toolu_file_err_4",
          is_error: true,
          content: "<tool_use_error>This tool cannot read binary files. The file appears to be a binary .mp4 file. Use a skill for this file type if one is available, or a shell command or script that can read the format.</tool_use_error>",
        },
      ],
    },
  },
];
