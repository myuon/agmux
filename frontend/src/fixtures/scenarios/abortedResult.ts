// Turns interrupted mid-tool (based on real stream data). The first carries only
// the CLI-internal [ede_diagnostic] line; the second also has a real error; the
// last failed for another reason, so its errors are shown as is.
const diagnostic = "[ede_diagnostic] result_type=user last_content_type=n/a stop_reason=tool_use";

export const abortedResultLines = [
  { type: "user", message: { role: "user", content: [{ type: "text", text: "テストを実行して" }] } },
  { type: "result", subtype: "error_during_execution", is_error: true, num_turns: 25, stop_reason: "tool_use", terminal_reason: "aborted_tools", errors: [diagnostic] },
  { type: "user", message: { role: "user", content: [{ type: "text", text: "もう一度実行して" }] } },
  { type: "result", subtype: "error_during_execution", is_error: true, num_turns: 3, stop_reason: "tool_use", terminal_reason: "aborted_streaming", errors: [diagnostic, "Connection closed"] },
  { type: "user", message: { role: "user", content: [{ type: "text", text: "続けて" }] } },
  { type: "result", subtype: "error_during_execution", is_error: true, num_turns: 0, errors: ["No conversation found with session ID: 00000000-0000-0000-0000-000000000001"] },
];
