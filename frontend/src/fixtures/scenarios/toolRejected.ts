// Tool uses rejected by the user. The first follows real stream data; the second
// is the variant with a user-supplied reason (wording taken from Claude Code).
const HEAD =
  "The user doesn't want to proceed with this tool use. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file).";
const NOTE =
  "\n\nNote: The user's next message may contain a correction or preference. Pay close attention — if they explain what went wrong or how they'd prefer you to work, consider saving that to memory for future sessions.";

const rejected = (id: string, command: string, content: string) => [
  {
    type: "assistant",
    message: { role: "assistant", content: [{ type: "tool_use", id, name: "Bash", input: { command } }] },
  },
  {
    type: "user",
    message: { role: "user", content: [{ type: "tool_result", tool_use_id: id, is_error: true, content }] },
  },
];

export const toolRejectedLines = [
  { type: "user", message: { role: "user", content: "ビルドして push して" } },
  ...rejected(
    "toolu_rej_1",
    "make build",
    `${HEAD} STOP what you are doing and wait for the user to tell you how to proceed.${NOTE}`,
  ),
  ...rejected(
    "toolu_rej_2",
    "git push",
    `${HEAD} To tell you how to proceed, the user said:\n先に差分を見せてください${NOTE}`,
  ),
];
