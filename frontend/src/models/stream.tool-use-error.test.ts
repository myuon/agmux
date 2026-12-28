import { describe, expect, it } from "vitest";
import { mergeStreamEntries, stripToolUseErrorTag, type StreamEntry } from "./stream";

const asEntries = (lines: unknown[]) => lines as unknown as StreamEntry[];

describe("stripToolUseErrorTag", () => {
  it("removes the wrapping tag and keeps the inner text", () => {
    expect(stripToolUseErrorTag("<tool_use_error>Error: No such tool available: bash</tool_use_error>")).toBe(
      "Error: No such tool available: bash",
    );
  });

  it("drops the model-facing hint after the No such tool available sentence", () => {
    expect(
      stripToolUseErrorTag(
        "<tool_use_error>Error: No such tool available: bash. Tool names are case-sensitive: call Bash instead.</tool_use_error>",
      ),
    ).toBe("Error: No such tool available: bash.");
    expect(
      stripToolUseErrorTag(
        '<tool_use_error>Error: No such tool available: WebFetch. WebFetch is not available directly in this context — use the Agent tool with subagent_type: "web-fetch" to read web pages instead.</tool_use_error>',
      ),
    ).toBe("Error: No such tool available: WebFetch.");
    expect(
      stripToolUseErrorTag(
        "<tool_use_error>Error: No such tool available: Grep. Grep is not available in this session — search file contents with `grep` via the Bash tool instead.</tool_use_error>",
      ),
    ).toBe("Error: No such tool available: Grep.");
  });

  it("keeps text after the No such tool available sentence unless it is a known hint", () => {
    const text = "Error: No such tool available: foo. Some other detail the reader should see.";
    expect(stripToolUseErrorTag(`<tool_use_error>${text}</tool_use_error>`)).toBe(text);
  });

  it("keeps multi-line inner text", () => {
    expect(stripToolUseErrorTag("<tool_use_error>line1\nline2</tool_use_error>\n")).toBe("line1\nline2");
  });

  it("drops the model-facing explanation and schema JSON for unloaded deferred tools", () => {
    const raw =
      "<tool_use_error>InputValidationError: Monitor failed due to the following issue:\nThe required parameter `description` is missing\n\n" +
      "This tool's schema was not sent to the API — it was not in the discovered-tool set derived from message history. " +
      'Load the tool first: call ToolSearch with query "select:Monitor", then retry this call. ' +
      'For reference, this tool\'s input schema is: {"type":"object","properties":{"description":{"type":"string"}}}</tool_use_error>';
    const out = stripToolUseErrorTag(raw);
    expect(out).toBe(
      "InputValidationError: Monitor failed due to the following issue:\nThe required parameter `description` is missing\n\n（ツールのスキーマが未ロードのまま呼び出されました）",
    );
  });

  it("shortens the error for tool input that could not be parsed as JSON", () => {
    const raw =
      "<tool_use_error>InputValidationError: Read was called with input that could not be parsed as JSON.\n" +
      'You sent (first 40 of 40 bytes): {"file_path": "/tmp/a.rs", "offset": 1, 2}\n' +
      "Common causes: unescaped backslashes in file paths (use / or \\\\), unescaped control characters, or truncated output. Retry with valid JSON.</tool_use_error>";
    expect(stripToolUseErrorTag(raw)).toBe("InputValidationError: Read の入力を JSON として解析できませんでした");
  });

  it("keeps the JSON parse error unchanged when the message is not the known one", () => {
    const head = "InputValidationError: Read was called with input that could not be parsed as JSON.\n";
    const other = `<tool_use_error>${head}Something else the reader should see.</tool_use_error>`;
    expect(stripToolUseErrorTag(other)).toBe(`${head}Something else the reader should see.`);
  });

  const issuesError = (issues: unknown, rest = "") =>
    `<tool_use_error>InputValidationError: ${JSON.stringify(issues, null, 2)}${rest}</tool_use_error>`;

  it("shows Zod issues as one line each and keeps the unloaded schema note", () => {
    const raw = issuesError(
      [{ origin: "number", code: "too_big", maximum: 3600000, inclusive: true, path: ["timeout_ms"], message: "timeout_ms must be ≤ 3600000" }],
      "\n\nThis tool's schema was not sent to the API — it was not in the discovered-tool set derived from message history. " +
        'Load the tool first: call ToolSearch with query "select:Monitor", then retry this call. ' +
        'For reference, this tool\'s input schema is: {"type":"object","properties":{}}',
    );
    expect(stripToolUseErrorTag(raw)).toBe(
      "InputValidationError:\ntimeout_ms must be ≤ 3600000\n\n（ツールのスキーマが未ロードのまま呼び出されました）",
    );
  });

  it("prefixes the path and keeps unrecognized keys", () => {
    const raw = issuesError([
      { expected: "string", code: "invalid_type", path: ["items", 0, "name"], message: "Invalid input: expected string, received undefined" },
      { code: "unrecognized_keys", keys: ["command2"], path: [], message: "Invalid input" },
      { code: "unrecognized_keys", keys: ["command"], path: [], message: 'Unrecognized key: "command"' },
      { code: "custom", path: [], message: "exactly one of command or ws" },
    ]);
    expect(stripToolUseErrorTag(raw)).toBe(
      "InputValidationError:\nitems.0.name: Invalid input: expected string, received undefined\n" +
        'Invalid input (command2)\nUnrecognized key: "command"\nexactly one of command or ws',
    );
  });

  it.each([
    ["broken JSON", "[\n  {\n    \"path\": [\n]"],
    ["an issue without a message", JSON.stringify([{ code: "custom", path: [] }], null, 2)],
    ["a union issue", JSON.stringify([{ code: "invalid_union", errors: [], path: ["a"], message: "Invalid input" }], null, 2)],
    ["an empty array", "[]"],
  ])("keeps the original text for %s", (_name, body) => {
    const text = `InputValidationError: ${body}`;
    expect(stripToolUseErrorTag(`<tool_use_error>${text}</tool_use_error>`)).toBe(text);
  });
  const REPLACE_ALL_HINT =
    " To replace all occurrences, set replace_all to true. To replace only one occurrence, please provide more context to uniquely identify the instance.";
  const NOTE_FACT =
    "(note: Edit also tried swapping \\uXXXX escapes and their characters; neither form matched, so the mismatch is likely elsewhere in old_string.";

  it.each([
    [
      "modified since read",
      "File has been modified since read, either by the user or by a linter. Read it again before attempting to write it.",
      "File has been modified since read, either by the user or by a linter.",
    ],
    [
      "content changed",
      "File content has changed since it was last read. This commonly happens when a linter or formatter run via Bash rewrites the file. Call Read on this file to refresh, then retry the edit.",
      "File content has changed since it was last read. This commonly happens when a linter or formatter run via Bash rewrites the file.",
    ],
    ["not read yet", "File has not been read yet. Read it first before writing to it.", "File has not been read yet."],
    [
      "multiple matches",
      `Found 2 matches of the string to replace, but replace_all is false.${REPLACE_ALL_HINT}\nString: \t\tfoo,\n\t})`,
      "Found 2 matches of the string to replace, but replace_all is false.\nString: \t\tfoo,\n\t})",
    ],
    [
      "string not found",
      `String to replace not found in file.\nString: <div>\n</div>\n${NOTE_FACT} Re-read the file and copy the exact surrounding text.)`,
      `String to replace not found in file.\nString: <div>\n</div>\n${NOTE_FACT})`,
    ],
    [
      "binary file",
      "This tool cannot read binary files. The file appears to be a binary .mp4 file. Use a skill for this file type if one is available, or a shell command or script that can read the format.",
      "This tool cannot read binary files. The file appears to be a binary .mp4 file.",
    ],
  ])("drops the model-facing instruction from Edit/Write/Read errors: %s", (_name, raw, expected) => {
    expect(stripToolUseErrorTag(`<tool_use_error>${raw}</tool_use_error>`)).toBe(expected);
  });

  it("keeps the same wording when it is part of the echoed string", () => {
    const text = `String to replace not found in file.\nString: but replace_all is false.${REPLACE_ALL_HINT}\nFile has not been read yet. Read it first before writing to it.`;
    expect(stripToolUseErrorTag(`<tool_use_error>${text}</tool_use_error>`)).toBe(text);
  });

  it("leaves text without the wrapping tag unchanged", () => {
  expect(stripToolUseErrorTag("ok")).toBe("ok");
  expect(stripToolUseErrorTag("prefix <tool_use_error>x</tool_use_error>")).toBe("prefix <tool_use_error>x</tool_use_error>");
});
});

describe("tool_result with <tool_use_error>", () => {
  const toolUse = {
    type: "assistant",
    message: { role: "assistant", content: [{ type: "tool_use", id: "t1", name: "bash", input: {} }] },
  };

  it("strips the tag from string content", () => {
    const groups = mergeStreamEntries(
      asEntries([
        toolUse,
        {
          type: "user",
          message: {
            role: "user",
            content: [{ type: "tool_result", tool_use_id: "t1", is_error: true, content: "<tool_use_error>Error: No such tool available: bash</tool_use_error>" }],
          },
        },
      ]),
    );
    const item = groups.flatMap((g) => g.items).find((i) => i.kind === "tool_call");
    expect(item).toMatchObject({ kind: "tool_call", isError: true, result: "Error: No such tool available: bash" });
  });

  it("strips the tag from text-block array content", () => {
    const groups = mergeStreamEntries(
      asEntries([
        toolUse,
        {
          type: "user",
          message: {
            role: "user",
            content: [{ type: "tool_result", tool_use_id: "t1", is_error: true, content: [{ type: "text", text: "<tool_use_error>Blocked</tool_use_error>" }] }],
          },
        },
      ]),
    );
    const item = groups.flatMap((g) => g.items).find((i) => i.kind === "tool_call");
    expect(item).toMatchObject({ kind: "tool_call", result: "Blocked" });
  });
});
