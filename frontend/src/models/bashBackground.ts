// A run_in_background launch has no output yet, so its boilerplate must start the
// result. A command moved to the background on timeout has its output so far
// printed before the boilerplate, so MOVED_RE may start on any line (`m` flag);
// BOILERPLATE_TAIL_RE then checks the boilerplate runs to the end of the result.
const LAUNCH_RE = /^Command running in background with ID: ([\w-]+)\. Output is being written to: (\S+?)\.?(?:\s|$)/;
const MOVED_RE =
  /^Command did not complete within its (\d+)s timeout and was moved to the background \(ID: ([\w-]+)\)\. Output is being written to: (\S+?)\.?(?:\s|$)/m;
// Newer wording when the command hits the foreground maximum (600s).
const MOVED_MAX_RE =
  /^Command was moved to the background \(ID: ([\w-]+)\) after running for (\d+)s, the maximum for a foreground command\. Output is being written to: (\S+?)\.?(?:\s|$)/m;
const BOILERPLATE_TAIL_RE = /^[^\n]*(?:\nSession cwd remains [^\n]*)?$/;
const CWD_RE = /\nSession cwd remains (.+?); directory changes made by the backgrounded command do not apply to subsequent commands\.\s*$/;
// When the output read before the move is long, the CLI keeps only its tail and
// prefixes this note with the local path of the full output file.
const OMITTED_NOTE_RE = /^\[… earlier output omitted; full output: [^\]\n]+\]\n?/;
const OMITTED_NOTE_LABEL = "…（それより前の出力は省略されています）";
const TERMINATED_ON_FINAL = "it is terminated when you give your final response";
const AUTO_STOP_RE = /If it is still running after (\d+)m in the background, it will be stopped/;

/**
 * Summarize the model-facing boilerplate Claude Code returns when a Bash
 * command runs in the background (run_in_background) or is moved there on
 * timeout. The task ID and output file are left out because the background
 * task section of the tool call already shows them. Output printed before the
 * boilerplate is kept as `output`; the CLI's leading "earlier output omitted"
 * note (with the local output path) is replaced by a short label. Returns null for any other text so it is
 * shown as-is.
 */
export function summarizeBashBackgroundResult(
  result: string,
): { output: string; summary: string } | null {
  const trimmed = result.trim();
  const launch = trimmed.match(LAUNCH_RE);
  const moved = launch ? null : trimmed.match(MOVED_RE);
  const movedMax = launch || moved ? null : trimmed.match(MOVED_MAX_RE);
  const m = launch ?? moved ?? movedMax;
  if (!m) return null;
  let output = trimmed.slice(0, m.index).trimEnd();
  const omitted = output.match(OMITTED_NOTE_RE);
  if (omitted) {
    const rest = output.slice(omitted[0].length).trimEnd();
    output = rest ? `${OMITTED_NOTE_LABEL}\n${rest}` : OMITTED_NOTE_LABEL;
  }
  const text = trimmed.slice(m.index);
  // Only the boilerplate line (and the optional cwd note) may follow the match;
  // otherwise the sentence is part of the command's own output.
  if (!BOILERPLATE_TAIL_RE.test(text)) return null;

  const lines: string[] = [];
  lines.push(
    launch
      ? "バックグラウンドで実行中"
      : moved
        ? `${moved[1]}秒でタイムアウトしたため、バックグラウンドに移しました`
        : `フォアグラウンドの上限（${movedMax![2]}秒）に達したため、バックグラウンドに移しました`,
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
  return { output, summary: lines.join("\n") };
}
