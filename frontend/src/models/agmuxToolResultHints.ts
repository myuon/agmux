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
// A cancel with a message: "[CANCELLED] …次のメッセージを残しました: <msg>\n\n<instructions>".
// The message may span several lines (and contain blank lines), so only the
// known trailing instruction paragraph is removed and the message is kept.
const CANCEL_WITH_MESSAGE_RE = /^\[CANCELLED\] ユーザーが[^\n]*次のメッセージを残しました: /;
const CANCEL_WITH_MESSAGE_TAILS = [
  "\n\nログインは完了していません。ユーザーのメッセージに従って対応を決めてください（判断に迷う場合は escalate でユーザーに確認してください）。",
  "\n\nユーザーに任せた操作は完了していません。ユーザーのメッセージに従って対応を決めてください。作業を続ける場合は、同じタブで snapshot を取り直して状態を確認してから操作してください。",
  "\n\nシークレットは登録されていません。登録済みとは想定せず、ユーザーのメッセージに従って対応を決めてください。",
];
function stripCancelWithMessageHint(result: string): string {
  if (!CANCEL_WITH_MESSAGE_RE.test(result)) return result;
  const tail = CANCEL_WITH_MESSAGE_TAILS.find((t) => result.endsWith(t));
  return tail ? result.slice(0, -tail.length) : result;
}

export function stripUserRequestOutcomeHints(result: string): string {
  // The user's message must never go through OUTCOME_RE, which would cut it at its first "。".
  if (CANCEL_WITH_MESSAGE_RE.test(result)) return stripCancelWithMessageHint(result);
  return result.replace(OUTCOME_RE, "$1").replace(SECRET_SAVED_RE, "$1");
}

// loop_task_next: drop the trailing reminder to call loop_task_done.
const LOOP_TASK_DONE_REMINDER = "\n\n作業が終わったら loop_task_done(task_id, status, result) で報告してください。";
export function stripLoopTaskNextHint(result: string): string {
  if (!result.startsWith("task_id: ") || !result.endsWith(LOOP_TASK_DONE_REMINDER)) return result;
  return result.slice(0, -LOOP_TASK_DONE_REMINDER.length);
}

// search_sessions: drop the sentence telling the agent how to read a session.
// It follows the result list and may be followed by the "索引を作成中" note.
const SEARCH_RESULT_HEAD_RE = /^「[\s\S]*」の検索結果 \d+ 件（新しい順）:\n/;
const SEARCH_HISTORY_HINT = "\nセッションの詳細は `agmux session history <session_id>` で読めます。";
const SEARCH_INDEXING_NOTE = "\n（注: 索引を作成中のため、結果が不完全な可能性があります）";
export function stripSearchSessionsHint(result: string): string {
  if (!SEARCH_RESULT_HEAD_RE.test(result)) return result;
  for (const tail of [SEARCH_HISTORY_HINT, SEARCH_HISTORY_HINT + SEARCH_INDEXING_NOTE]) {
    if (result.endsWith(tail)) {
      return result.slice(0, -tail.length).replace(/\n+$/, "") + tail.slice(SEARCH_HISTORY_HINT.length);
    }
  }
  return result;
}

export function stripAgmuxToolResultHints(result: string): string {
  return stripSearchSessionsHint(stripLoopTaskNextHint(stripUserRequestOutcomeHints(stripBrowserTabHints(stripArtifactResultHints(result)))));
}
