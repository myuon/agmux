const ASYNC_AGENT_PREFIX = "Async agent launched successfully.";

/**
 * Summarize the model-facing boilerplate that Claude Code returns when the
 * Agent tool is launched with run_in_background. Returns null for other text.
 */
export function summarizeAsyncAgentLaunch(result: string): string | null {
  if (!result.trimStart().startsWith(ASYNC_AGENT_PREFIX)) return null;
  let summary = "バックグラウンドで起動しました（完了すると通知されます）";
  let agentId: string | undefined;
  let outputFile: string | undefined;
  for (const raw of result.split("\n")) {
    const line = raw.trim();
    if (agentId === undefined && line.startsWith("agentId:")) {
      agentId = line.slice("agentId:".length).trim().split(/\s+/)[0] || undefined;
    } else if (outputFile === undefined && line.startsWith("output_file:")) {
      outputFile = line.slice("output_file:".length).trim() || undefined;
    }
  }
  if (agentId) summary += `\nagentId: ${agentId}`;
  if (outputFile) summary += `\noutput_file: ${outputFile}`;
  return summary;
}
