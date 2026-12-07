// Bash refused for a worktree-isolated agent, with a model-facing instruction at the end (based on real stream data)
export const worktreeIsolationLines = [
  {
    type: "user",
    message: { role: "user", content: "変更を確認して" },
  },
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [
        {
          type: "tool_use",
          id: "toolu_wtiso_1",
          name: "Bash",
          input: { command: "for f in $(git diff --name-only); do git log -1 $f; done", description: "Show last commit per changed file" },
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
          tool_use_id: "toolu_wtiso_1",
          is_error: true,
          content:
            "This agent is isolated in the worktree /Users/example/repo/.claude/worktrees/agent-a1b2c3, but this command names git in a form too complex to verify that it stays inside the worktree. Refusing to run it — a worktree-isolated agent's git operations must target its own worktree. Split it into plain, separate commands and run them from /Users/example/repo/.claude/worktrees/agent-a1b2c3.",
        },
      ],
    },
  },
  {
    type: "assistant",
    message: { role: "assistant", content: [{ type: "text", text: "コマンドを分けて実行し直します。" }] },
  },
  // Same refusal when the session itself (not a sub-agent) is worktree-isolated
  {
    type: "assistant",
    message: {
      role: "assistant",
      content: [
        {
          type: "tool_use",
          id: "toolu_wtiso_2",
          name: "Bash",
          input: { command: "git status && git log --oneline -3", description: "Check status and recent commits" },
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
          tool_use_id: "toolu_wtiso_2",
          is_error: true,
          content:
            "This session is isolated in the worktree /Users/example/repo/.claude/worktrees/agile-shimmying-island, but this command names git in a form too complex to verify that it stays inside the worktree. Refusing to run it — a worktree-isolated session's git operations must target its own worktree. Split it into plain, separate commands and run them from /Users/example/repo/.claude/worktrees/agile-shimmying-island.",
        },
      ],
    },
  },
];
