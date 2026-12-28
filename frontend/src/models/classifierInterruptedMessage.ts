// When a safety classifier stops a response while one of its tool calls is running,
// Claude Code returns this fixed English text as the tool_result. Show a short message
// that keeps the fact that the tool may have run partially or to completion.
// Only the exact known wording is replaced.
const CLASSIFIER_INTERRUPTED =
  "Interrupted: the response that made this tool call was stopped by a safety classifier while the call was running; it may have partially or fully completed.";

export function rewriteClassifierInterruptedMessage(result: string): string {
  return result.trim() === CLASSIFIER_INTERRUPTED
    ? "安全性分類器が応答を打ち切ったため中断されました（途中まで、または最後まで実行された可能性があります）"
    : result;
}
