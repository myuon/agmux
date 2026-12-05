/**
 * TaskStop results are a JSON object such as
 * `{"message":"Successfully stopped task: <id> (<command>)","task_id":"<id>","task_type":"local_bash","command":"<command>"}`.
 * Returns the stopped task id followed by its command (the description for
 * agents), or null when the result is not that JSON shape.
 */
export function summarizeTaskStopResult(result: string): string | null {
  let parsed: unknown;
  try {
    parsed = JSON.parse(result);
  } catch {
    return null;
  }
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return null;
  const { message, task_id: taskId, command } = parsed as Record<string, unknown>;
  if (typeof message !== "string" || !message.startsWith("Successfully stopped task:")) return null;
  if (typeof taskId !== "string" || taskId === "") return null;
  const line = `タスクを停止しました（${taskId}）`;
  return typeof command === "string" && command.trim() !== "" ? `${line}\n${command.trim()}` : line;
}
