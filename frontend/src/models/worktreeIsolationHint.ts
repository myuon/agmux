// When Claude Code refuses a Bash command of a worktree-isolated agent (or session), the tool_result is
// "This agent|session is isolated in the worktree <path>, but this command <reason>. Refusing to run it —
// a worktree-isolated agent's|session's git operations must target its own worktree. <what to run instead>".
// Keep the refusal reason and drop the trailing instruction for the model (known wordings only).
const WORKTREE_ISOLATION_HINT =
  /^(This (?:agent|session) is isolated in the worktree [\s\S]*? Refusing to run it — a worktree-isolated (?:agent|session)'s git operations must target its own worktree\.) (?:Split it into plain, separate commands and run them from|Run the plain command from|Run the equivalent from|Run git directly with literal arguments from|Spell out a path under) [^\n]+\s*$/;

export function stripWorktreeIsolationHint(result: string): string {
  const m = result.match(WORKTREE_ISOLATION_HINT);
  return m ? m[1] : result;
}
