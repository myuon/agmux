// Agent tool_result split into several text blocks (based on real stream data).
// The report body does not end with a newline, so the blocks must be separated.
export const toolResultTextBlocksLines = [
  {
    type: "user",
    message: { role: "user", content: "サブエージェントで修正して" },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [{ type: "tool_use", id: "toolu_blocks_1", name: "Agent", input: { description: "Fix bug", prompt: "Fix the bug. Do not commit." } }],
    },
  },
  {
    type: "user",
    message: {
      role: "user",
      content: [
        {
          type: "tool_result",
          tool_use_id: "toolu_blocks_1",
          content: [
            { type: "text", text: "Fixed the off-by-one in parser.ts and added a test.\n\nDid not commit, per instructions." },
            { type: "text", text: "agentId: a73c0000000000000 (use SendMessage with to: 'a73c0000000000000' to continue this agent)\n<usage>subagent_tokens: 41122\ntool_uses: 28\nduration_ms: 173461</usage>" },
          ],
        },
      ],
    },
  },
];
