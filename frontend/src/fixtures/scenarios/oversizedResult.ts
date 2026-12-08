// MCP tool result too large: Claude Code saves it to a file and returns model-facing instructions
// (based on real stream data; path and schema shortened)
const PATH = "/Users/me/.claude/projects/-repo/session/tool-results/mcp-claude_ai_Gmail-get_message-1796706619075-u0gmy0.txt";

export const OVERSIZED_RESULT_TEXT =
  `Error: result (71,429 characters) exceeds maximum allowed tokens. Output has been saved to ${PATH}.\n` +
  "Format: JSON with schema: {addressDisplayNames: [{...}], attachmentIds: [string], date: string, id: string, plaintextBody: string, sender: string, ...}\n" +
  "Use jq to make structured queries (find a value, filter by field).\n" +
  "REQUIREMENTS FOR SUMMARIZATION/ANALYSIS/REVIEW:\n" +
  `- You MUST read the content from the file at ${PATH} in sequential chunks until 100% of the content has been read.\n` +
  `- Note: this file is JSON, so a long value (or the whole file) is a single line. Read's offset/limit cannot split a line, so reading in chunks works only if every line is short. If a shell tool is available, first probe the structure (e.g., jq 'type, length, keys?' ${PATH}), then extract slices with jq or python.\n` +
  "- If you receive truncation warnings when reading the file, reduce the chunk size until you have read 100% of the content without truncation.\n" +
  "- Before producing ANY summary or analysis, you MUST explicitly describe what portion of the content you have read. ***If you did not read the entire content, you MUST explicitly state this.***\n" +
  "- If after a few attempts you cannot read the file (file not found, lines too long for Read's offset/limit, no shell access), STOP retrying. Summarize what you were able to read, explicitly state which portion you could not read and why, and proceed.\n";

export const OVERSIZED_RESULT_PATH = PATH;

export const oversizedResultLines = [
  { type: "user", message: { role: "user", content: "最新のメールを読んで" } },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [{ type: "tool_use", id: "toolu_mcp_big", name: "mcp__claude_ai_Gmail__get_message", input: { messageId: "19a0000000000000" } }],
    },
  },
  {
    type: "user",
    message: { role: "user", content: [{ type: "tool_result", tool_use_id: "toolu_mcp_big", content: OVERSIZED_RESULT_TEXT }] },
  },
  { type: "assistant", message: { role: "assistant", content: [{ type: "text", text: "保存されたファイルを jq で読みます。" }] } },
];
