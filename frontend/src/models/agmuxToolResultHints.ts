// agmux's own MCP tools (internal/mcp) return results that mix facts for the
// user with instructions for the agent ("artifact_id を指定して … 再度呼んでください",
// "snapshot を取り直してください" …). The agent still receives the full text; the
// UI keeps only the facts. Every rule is anchored to the start of the result so
// that other tools' output quoting these sentences is left alone.

const ARTIFACT_HEAD_RE = /^HTML を(公開しました。|更新しました（)/;
const ARTIFACT_FACT_LINE_RE = /^(artifact_id: |agmux 上の表示パス: |データファイル: |データファイルの登録を解除しました)/;
const ARTIFACT_NOTIFIED = "ユーザーにはブラウザ通知が送られました";

// publish_artifact: keep the headline, id, path and data file list.
export function stripArtifactResultHints(result: string): string {
  if (!ARTIFACT_HEAD_RE.test(result)) return result;
  const [head, ...rest] = result.split("\n");
  const kept = [head];
  let notified = false;
  for (const line of rest) {
    if (ARTIFACT_FACT_LINE_RE.test(line)) kept.push(line);
    else if (line.includes(ARTIFACT_NOTIFIED)) notified = true;
  }
  if (notified) kept.push(`${ARTIFACT_NOTIFIED}。`);
  return kept.join("\n");
}

// get_logged_in_browser: keep the header and the connection info, drop the
// command format, examples and the list of rules.
const BROWSER_HEAD = "ユーザーのログイン状態を共有した Chrome に接続できます";
const BROWSER_INSTRUCTIONS = "\n\nagent-browser のコマンドは、";
export function stripBrowserTabHints(result: string): string {
  if (!result.startsWith(BROWSER_HEAD)) return result;
  const cut = result.indexOf(BROWSER_INSTRUCTIONS);
  return cut < 0 ? result : result.slice(0, cut);
}

// request_browser_login / request_browser_handoff / request_secret outcomes:
// "[COMPLETED] ユーザーが「完了」を押しました。<instructions>" → keep the first sentence.
const OUTCOME_RE = /^(\[(?:COMPLETED|CANCELLED|TIMED OUT)\] ユーザー[^。\n]*。)[^\n]+$/;
// request_secret success: keep "<NAME> を保存しました（… で利用できます）。".
const SECRET_SAVED_RE = /^(\S+ を保存しました（agmux secret exec [^）\n]*）。)値はあなたには渡されません。[^\n]*$/;
export function stripUserRequestOutcomeHints(result: string): string {
  return result.replace(OUTCOME_RE, "$1").replace(SECRET_SAVED_RE, "$1");
}

// loop_task_next: drop the trailing reminder to call loop_task_done.
const LOOP_TASK_DONE_REMINDER = "\n\n作業が終わったら loop_task_done(task_id, status, result) で報告してください。";
export function stripLoopTaskNextHint(result: string): string {
  if (!result.startsWith("task_id: ") || !result.endsWith(LOOP_TASK_DONE_REMINDER)) return result;
  return result.slice(0, -LOOP_TASK_DONE_REMINDER.length);
}

export function stripAgmuxToolResultHints(result: string): string {
  return stripLoopTaskNextHint(stripUserRequestOutcomeHints(stripBrowserTabHints(stripArtifactResultHints(result))));
}
