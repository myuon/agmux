const STARTED_RE = /^Monitor started \(task ([^,)\s]+)(?:, expires in (.+?) unless the source ends first)?/;

/**
 * Summarize the model-facing text Claude Code returns when a Monitor starts
 * ("You will be notified on each event. Keep working — do not poll or sleep...").
 * Returns null for any other text so it is shown as-is.
 */
export function summarizeMonitorResult(result: string): string | null {
  const m = result.trim().match(STARTED_RE);
  if (!m) return null;
  const [, task, expires] = m;
  return expires ? `監視を開始しました（タスク ${task}、${expires} で期限切れ）` : `監視を開始しました（タスク ${task}）`;
}
