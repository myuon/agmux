// When Claude Code refuses a foreground `sleep`, the tool_result is
// "Blocked: sleep N followed by: <cmd>. To wait for a condition, use Monitor ...".
// The part after "Blocked: ..." is guidance for the model, so drop it for display
// and keep only what was blocked.
const BLOCKED_SLEEP_HINT = /^(Blocked: [\s\S]*?\.)\s+To wait for a condition, use Monitor\b[\s\S]*$/;

export function stripBlockedSleepHint(result: string): string {
  const m = result.match(BLOCKED_SLEEP_HINT);
  return m ? m[1] : result;
}
