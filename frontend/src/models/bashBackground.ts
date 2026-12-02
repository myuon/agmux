const LAUNCH_RE = /^Command running in background with ID: ([\w-]+)\. Output is being written to: (\S+?)\.?(?:\s|$)/;
const MOVED_RE =
  /^Command did not complete within its (\d+)s timeout and was moved to the background \(ID: ([\w-]+)\)\. Output is being written to: (\S+?)\.?(?:\s|$)/;
const CWD_RE = /\nSession cwd remains (.+?); directory changes made by the backgrounded command do not apply to subsequent commands\.\s*$/;
const TERMINATED_ON_FINAL = "it is terminated when you give your final response";
const AUTO_STOP_RE = /If it is still running after (\d+)m in the background, it will be stopped/;

/**
 * Summarize the model-facing boilerplate Claude Code returns when a Bash
 * command runs in the background (run_in_background) or is moved there on
 * timeout. The task ID and output file are left out because the background
 * task section of the tool call already shows them. Returns null for any other
 * text so it is shown as-is.
 */
export function summarizeBashBackgroundResult(result: string): string | null {
  const text = result.trim();
  const launch = text.match(LAUNCH_RE);
  const moved = launch ? null : text.match(MOVED_RE);
  if (!launch && !moved) return null;

  const lines: string[] = [];
  lines.push(
    launch
      ? "バックグラウンドで実行中"
      : `${moved![1]}秒でタイムアウトしたため、バックグラウンドに移しました`,
  );
  if (text.includes(TERMINATED_ON_FINAL)) {
    lines.push("最終応答までに終わらなければ打ち切られます");
  } else {
    const autoStop = text.match(AUTO_STOP_RE);
    lines.push(
      autoStop
        ? `完了すると通知されます（${autoStop[1]}分を超えると停止されます）`
        : "完了すると通知されます",
    );
  }
  const cwd = text.match(CWD_RE);
  if (cwd) lines.push(`cwd: ${cwd[1]}（コマンド内のディレクトリ移動は以降に引き継がれません）`);
  return lines.join("\n");
}
