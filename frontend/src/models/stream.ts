// --- Stream mode types and helpers ---

import { stripBlockedSleepHint } from "./blockedSleepHint";
import { stripMediaRemovedHint } from "./mediaRemovedHint";
import { stripAgmuxToolResultHints } from "./agmuxToolResultHints";
import { rewriteToolRejectedMessage } from "./toolRejectedMessage";
import { rewriteClassifierInterruptedMessage } from "./classifierInterruptedMessage";
import { stripWorktreeIsolationHint } from "./worktreeIsolationHint";

export interface StreamEntry {
  type: string;
  parent_tool_use_id?: string | null;
  message?: {
    role?: string;
    content?: unknown;
  };
}

export interface StreamContentBlock {
  type: string;
  id?: string;
  tool_use_id?: string;
  text?: string;
  name?: string;
  input?: unknown;
  content?: unknown;
  thinking?: string;
  is_error?: boolean;
  source?: StreamImageSource;
}

// source of an image block. The server's stream APIs replace the inline base64
// payload ({type:"base64", data}) with a URL ({type:"agmux_ref", url}) that
// serves the decoded bytes; fixtures and older servers still send base64.
export interface StreamImageSource {
  type: string;
  media_type?: string;
  data?: string;
  url?: string;
}

// An image to render: either inline base64 (data) or a URL to fetch (url).
export interface StreamImage {
  mediaType: string;
  data: string;
  url?: string;
}

export function streamImageFromSource(source: StreamImageSource): StreamImage {
  const mediaType = source.media_type ?? "";
  if (source.type === "agmux_ref" && source.url) {
    return { mediaType, data: "", url: source.url };
  }
  return { mediaType, data: source.data ?? "" };
}

// The <img src> for a stream image.
export function streamImageSrc(img: StreamImage): string {
  return img.url ?? `data:${img.mediaType};base64,${img.data}`;
}

// stream_event from --include-partial-messages (real-time deltas via WebSocket only)
export interface StreamEvent {
  type: "stream_event";
  event: {
    type: string;
    index?: number;
    delta?: {
      type: string;
      text?: string;
    };
  };
}

// AskUserQuestion input types
export interface AskUserQuestionOption {
  label: string;
  description?: string;
}

export interface AskUserQuestionItem {
  question: string;
  header?: string;
  options: AskUserQuestionOption[];
  multiSelect?: boolean;
}

// A display item for the merged stream view
export type StreamDisplayItem =
  | { kind: "text"; text: string }
  | ({ kind: "image" } & StreamImage)
  | { kind: "tool_call"; name: string; input: unknown; result?: string; resultImages?: StreamImage[]; toolUseId?: string; running?: boolean; isError?: boolean; backgroundTask?: BackgroundTaskInfo }
  // narration: the CLI listed this block in narration_block_indexes — a server
  // summary of the prose between tool calls, not the model's own reasoning.
  | { kind: "thinking"; text: string; narration?: boolean }
  | { kind: "system_event"; eventType: string; label: string; detail?: string }
  | { kind: "rate_limit"; rateLimitType: string; status: string; resetsAt: number; utilization?: number; isUsingOverage?: boolean; overageStatus?: string }
  | { kind: "choice_card"; cardId: string }
  | { kind: "api_retry"; attempt: number; maxRetries: number; retryDelayMs: number; errorStatus?: number; error?: string }
  | { kind: "result"; isError: boolean; result: string; subtype: string; numTurns?: number; durationMs?: number; costUsd?: number; terminalReason?: string; errors?: string[] };

// State of a background task (run_in_background Bash, a Bash moved to the
// background on timeout, or a backgrounded Agent) attached to the tool call
// that launched it. status is "running" until a task_updated/task_notification
// reports a terminal status (completed / failed / killed / stopped / ...).
export interface BackgroundTaskInfo {
  taskId?: string;
  status: string;
  taskType?: string;
  description?: string;
  summary?: string;
  outputFile?: string;
}

// Active task tracking for sub-agents and background tasks
export interface ActiveTask {
  taskId: string;
  taskType: string; // "local_agent" | "local_bash"
  agentId?: string;
  // tool_use id of the Agent/Task call that spawned this task (from task_started).
  // Used to open the subagent thread (lines with parent_tool_use_id = toolUseId).
  toolUseId?: string;
  description?: string;
  startedAt?: string;
  lastToolName?: string;
  lastToolInput?: unknown;
  output?: string;
  usage?: { inputTokens?: number; outputTokens?: number };
}

/**
 * Whether a system task_* event belongs to a subagent rather than the main
 * agent. CLI flags task_started with owned_by_subagent for tasks a subagent
 * started (e.g. its Bash), and with spawn_depth >= 2 / parent_task_id for a
 * subagent launched by another subagent. The server copies the flag onto the
 * later task_* lines of such tasks.
 */
export function isSubagentOwnedTaskEvent(raw: Record<string, unknown>): boolean {
  if (raw.owned_by_subagent === true) return true;
  if (typeof raw.spawn_depth === "number" && raw.spawn_depth >= 2) return true;
  return typeof raw.parent_task_id === "string" && raw.parent_task_id !== "";
}

export function extractActiveTasks(entries: StreamEntry[]): ActiveTask[] {
  // Pass 1: collect tool_use inputs by id from assistant messages
  // Also collect task_ids stopped via TaskStop
  const toolUseInputs = new Map<string, { name: string; input: unknown }>();
  const stoppedTaskIds = new Set<string>();
  // Tasks started by a subagent (e.g. a Bash it ran) are not the main agent's
  // tasks and must not be listed. CLI flags only task_started; the server
  // annotates later task_* lines of such tasks too.
  const subagentOwnedTaskIds = new Set<string>();
  for (const entry of entries) {
    if (entry.type === "system") {
      const raw = entry as unknown as Record<string, unknown>;
      if (isSubagentOwnedTaskEvent(raw) && typeof raw.task_id === "string") {
        subagentOwnedTaskIds.add(raw.task_id);
      }
      continue;
    }
    if (entry.type !== "assistant") continue;
    const content = entry.message?.content;
    if (!Array.isArray(content)) continue;
    for (const block of content) {
      const b = block as Record<string, unknown>;
      if (b.type === "tool_use" && typeof b.id === "string" && b.input != null) {
        toolUseInputs.set(b.id, { name: b.name as string, input: b.input });
      }
      if (b.type === "tool_use" && b.name === "TaskStop" && b.input) {
        const input = b.input as Record<string, unknown>;
        if (typeof input.task_id === "string") {
          stoppedTaskIds.add(input.task_id);
        }
      }
    }
  }

  // Pass 2: process task events
  const tasks = new Map<string, ActiveTask>();
  for (const entry of entries) {
    const raw = entry as unknown as Record<string, unknown>;
    if (entry.type !== "system") continue;
    if (typeof raw.task_id === "string" && subagentOwnedTaskIds.has(raw.task_id)) continue;
    const subtype = raw.subtype as string | undefined;
    if (subtype === "task_started") {
      const taskId = raw.task_id as string;
      const taskType = raw.task_type as string;
      const toolUseId = raw.tool_use_id as string | undefined;
      if (taskId) {
        const task: ActiveTask = { taskId, taskType: taskType || "unknown" };
        if (raw.agent_id) task.agentId = raw.agent_id as string;
        if (toolUseId) task.toolUseId = toolUseId;
        if (raw.description) task.description = raw.description as string;
        if (raw.timestamp) task.startedAt = raw.timestamp as string;
        // Resolve tool input from the corresponding tool_use block
        if (toolUseId && toolUseInputs.has(toolUseId)) {
          const tu = toolUseInputs.get(toolUseId)!;
          task.lastToolName = tu.name;
          task.lastToolInput = tu.input;
        }
        tasks.set(taskId, task);
      }
    } else if (subtype === "task_progress") {
      const taskId = raw.task_id as string;
      if (taskId) {
        if (!tasks.has(taskId)) {
          const taskType = (raw.task_type as string) || "unknown";
          const task: ActiveTask = { taskId, taskType };
          if (raw.agent_id) task.agentId = raw.agent_id as string;
          tasks.set(taskId, task);
        }
        const task = tasks.get(taskId)!;
        if (raw.description) task.description = raw.description as string;
        if (raw.last_tool_name) task.lastToolName = raw.last_tool_name as string;
        if (raw.last_tool_input !== undefined) task.lastToolInput = raw.last_tool_input;
        if (raw.output) task.output = raw.output as string;
        if (raw.usage) {
          const usage = raw.usage as Record<string, unknown>;
          task.usage = {
            inputTokens: usage.input_tokens as number | undefined,
            outputTokens: usage.output_tokens as number | undefined,
          };
        }
      }
    } else if (subtype === "task_notification") {
      const taskId = raw.task_id as string;
      if (taskId) {
        tasks.delete(taskId);
      }
    } else if (subtype === "task_updated") {
      const taskId = raw.task_id as string;
      const patch = raw.patch as Record<string, unknown> | undefined;
      const patchStatus = patch?.status as string | undefined;
      if (taskId && (patchStatus === "completed" || patchStatus === "failed")) {
        tasks.delete(taskId);
      }
    }
  }
  // Remove tasks that were explicitly stopped via TaskStop
  for (const id of stoppedTaskIds) {
    tasks.delete(id);
  }
  return Array.from(tasks.values());
}

export function parseStreamContentBlocks(entry: StreamEntry): StreamContentBlock[] {
  // Check both entry.message.content and top-level entry.content (some entries
  // have content at the top level without a message wrapper)
  const raw = entry as unknown as Record<string, unknown>;
  const content = entry.message?.content ?? raw.content;
  if (!content) return [];
  if (typeof content === "string") {
    return content ? [{ type: "text", text: content }] : [];
  }
  if (!Array.isArray(content)) return [];
  return content;
}

// Parse a system event entry into a display item, or return null if not displayable
/**
 * System subtypes that are intentionally not shown in the stream. They are
 * internal state notifications from the CLI with nothing for the user to act
 * on. Listing them here (instead of silently falling through) records the
 * decision: the session-monitoring scanner treats subtypes in this set as
 * handled, not as unsupported.
 */
export const HIDDEN_SYSTEM_SUBTYPES = new Set([
  "background_tasks_changed",
  "vcs_state_changed",
  "commands_changed",
  "code_change_published",
  "thinking_tokens",
  // フック実行中の途中出力。成否は hook_response で出す（失敗時のみ表示）ので、途中経過は見せない
  "hook_progress",
  "hook_started",
  // CLI のテレメトリ的な通知（例: iOS 開発コマンドの検出 kind=ios_app）。ユーザーが見る情報はない
  "dev_intent",
]);

// Removes the parts of a compaction summary that are meant for the model, not
// the reader: the <tools-used-before-summary> list (optionally wrapped in
// <system-reminder>) and the trailing "If you need specific details ... read
// the full transcript at: <local path>" / "Continue the conversation ..." /
// "The messages after this summary ..." instructions. The transcript line
// can appear several times in a row, because the model sometimes writes its own
// copy (also reworded) at the end of the summary before the CLI appends one.
// Only that trailing run is removed, so a summary that quotes it keeps the quote.
export function cleanCompactSummary(text: string): string {
  return text
    .replace(/(?:<system-reminder>\s*)?<tools-used-before-summary>[\s\S]*?<\/tools-used-before-summary>(?:\s*<\/system-reminder>)?\n?/g, "")
    .replace(/^Continue the conversation from where it left off without asking the user any further questions\.[^\n]*\n?/m, "")
    .replace(/^The messages after this summary are the most recent messages from before compaction[^\n]*\n?/m, "")
    .trimEnd()
    .replace(/(?:(?:^|\n+)If [^\n]*before compaction[^\n]*full transcript[^\n]* at: [^\n]*\.jsonl[^\s\w]*)+$/, "")
    .trim();
}

// Output of a local slash command (e.g. /compact) the CLI replays as a user
// message: "<local-command-stdout>Compacted </local-command-stdout>". It is not
// something the user typed, so show it as a system row without the tags.
export function parseLocalCommandOutput(text: string, command?: string): StreamDisplayItem | null {
  const m = text.trim().match(/^<local-command-(stdout|stderr)>([\s\S]*)<\/local-command-\1>$/);
  if (!m) return null;
  const name = command ? `/${command} ` : "ローカルコマンド";
  const isErr = m[1] === "stderr";
  const label = isErr ? `${name}のエラー出力` : `${name}の出力`;
  const detail = m[2].trim();
  return { kind: "system_event", eventType: isErr ? "local_command_stderr" : "local_command_stdout", label, detail: detail || undefined };
}

// Labels a user text block the CLI marked isSynthetic.
export function parseSyntheticUserText(text: string): StreamDisplayItem {
  const trimmed = text.trim();
  if (trimmed.startsWith("This session is being continued from a previous conversation")) {
    return { kind: "system_event", eventType: "compact_summary", label: "コンパクション後の要約", detail: cleanCompactSummary(trimmed) };
  }
  const stopHook = trimmed.match(/^Stop hook feedback:\s*([\s\S]*)$/);
  if (stopHook) {
    return { kind: "system_event", eventType: "stop_hook_feedback", label: "Stop フックのフィードバック", detail: stopHook[1].trim() || undefined };
  }
  if (trimmed.startsWith("Your response above was stopped by a safety classifier")) {
    return { kind: "system_event", eventType: "safety_classifier_stop", label: "安全性分類器が応答を打ち切りました（残りは破棄、未完了のツール呼び出しは未実行）", detail: trimmed };
  }
  // Continuation prompts the CLI inserts when a turn ends without visible text
  // or hits the output token limit. The text is an instruction for the model;
  // only the fact is for the reader, so no detail is kept. Only the exact
  // known wording is labeled; anything else falls through and keeps its text.
  if (trimmed === "[Your previous response had no visible output. Please continue and produce a user-visible response.]") {
    return { kind: "system_event", eventType: "no_visible_output_continue", label: "応答に表示できる出力がなかったため、続きを促しました" };
  }
  if (trimmed === "Output token limit hit. Resume directly — no apology, no recap of what you were doing. Pick up mid-thought if that is where the cut happened. Break remaining work into smaller pieces.") {
    return { kind: "system_event", eventType: "output_token_limit_continue", label: "出力トークンの上限に達したため、続きを促しました" };
  }
  // Retry instruction the CLI inserts after a response with a malformed tool call.
  if (trimmed === "The previous response failed to produce a valid tool call. Please retry the tool call now.") {
    return { kind: "system_event", eventType: "invalid_tool_call_retry", label: "ツール呼び出しが不正だったため、再試行を促しました" };
  }
  // Retry instruction the CLI inserts after a response was cut off mid-stream.
  if (trimmed === "Your response above was cut off mid-stream and only your next message is delivered. Write the complete response again from the start — no apology, no mention of the cut-off.") {
    return { kind: "system_event", eventType: "cut_off_retry", label: "応答が途中で切れたため、最初から書き直すよう促しました" };
  }
  if (/^\[Image: original \d+x\d+/.test(trimmed)) {
    return { kind: "system_event", eventType: "image_scale_note", label: "画像の縮尺注記", detail: trimmed };
  }
  const body = stripSystemReminderTag(trimmed).trim();
  // Only the server list is for the reader; the rest tells the model how to retry.
  const mcpFailed = body.match(/^These configured MCP servers failed to connect: ([\s\S]+?)\. (?:A ToolSearch query|Treat this as a connection failure)/);
  if (mcpFailed) {
    return { kind: "system_event", eventType: "mcp_connect_failed", label: "MCP サーバーに接続できませんでした", detail: mcpFailed[1] };
  }
  // The rest of the notice tells the model which subagent to use. Exact wording only; anything else keeps its text.
  if (body === 'WebFetch is not available directly in this context — use the Agent tool with subagent_type: "web-fetch" to read web pages instead.') {
    return { kind: "system_event", eventType: "tool_not_available", label: "WebFetch を直接使えないため、サブエージェント（web-fetch）を使うよう案内しました" };
  }
  return { kind: "system_event", eventType: "synthetic_user_text", label: "システムが追加したメッセージ", detail: body || undefined };
}

function parseSystemEvent(entry: StreamEntry): StreamDisplayItem | null {
  const raw = entry as unknown as Record<string, unknown>;
  const subtype = raw.subtype as string | undefined;

  if (subtype && HIDDEN_SYSTEM_SUBTYPES.has(subtype)) {
    return null;
  }

  if (subtype === "compact_boundary") {
    const meta = raw.compact_metadata as { trigger?: string; pre_tokens?: number } | undefined;
    const tokens = meta?.pre_tokens ? `${Math.round(meta.pre_tokens / 1000)}k tokens` : "";
    return {
      kind: "system_event",
      eventType: "compact",
      label: "コンテキストをコンパクション",
      detail: tokens ? `(${tokens})` : undefined,
    };
  }

  // agmux が idle_compact（experimental）で /compact を送る直前に記録する行
  if (subtype === "agmux_idle_compact") {
    const tokens = typeof raw.context_tokens === "number" && raw.context_tokens > 0
      ? `${Math.round(raw.context_tokens / 1000)}k tokens`
      : "";
    const idle = typeof raw.idle_minutes === "number" ? `${raw.idle_minutes}分間アイドル` : "";
    const detail = [tokens, idle].filter(Boolean).join("・");
    return {
      kind: "system_event",
      eventType: "idle_compact",
      label: "ユーザー不在のため、アイドル中に自動コンパクトを開始しました",
      detail: detail ? `(${detail})` : undefined,
    };
  }

  if (subtype === "status") {
    const status = raw.status as string | null;
    if (status === "compacting") {
      return {
        kind: "system_event",
        eventType: "compacting",
        label: "コンパクション中...",
      };
    }
    // No compact_boundary follows a failed compaction, so this is its only record.
    if (raw.compact_result === "failed") {
      const error = typeof raw.compact_error === "string" ? raw.compact_error.replace(/^Error during compaction:\s*/, "").trim() : "";
      return {
        kind: "system_event",
        eventType: "compact_failed",
        label: "コンパクションに失敗しました",
        detail: error || undefined,
      };
    }
    // status: null means compaction finished — skip (compact_boundary covers it)
    return null;
  }

  if (subtype === "task_started") {
    return null;
  }

  if (subtype === "init") {
    return null;
  }

  if (subtype === "api_retry") {
    // api_retry is not rendered inline; shown as a trailing indicator in StreamOutputView
    return null;
  }

  // The holder replaces a stdout line that is too large to keep (or an input
  // line too large to deliver) by this event; `message` holds the notice.
  if (subtype === "oversized_output" || subtype === "oversized_input") {
    const message = typeof raw.message === "string" && raw.message ? raw.message : "出力が大きすぎるため省略しました";
    return {
      kind: "system_event",
      eventType: subtype,
      label: message,
    };
  }

  // CLI notifications (e.g. key=stop-hook-error). The text may end with a
  // TUI-only key hint such as " · ctrl+o to see", which is meaningless here.
  if (subtype === "notification") {
    const text = typeof raw.text === "string" ? raw.text.replace(/\s*·\s*ctrl\+\S+ to \S+$/, "").trim() : "";
    if (!text) return null;
    return {
      kind: "system_event",
      eventType: "notification",
      label: text,
    };
  }

  // Hook lifecycle events. Successful runs are noise; only a failed hook is
  // surfaced so the user can notice it (e.g. a SessionStart hook crashing).
  if (subtype === "hook_started") {
    return null;
  }
  if (subtype === "hook_response") {
    if (raw.outcome !== "error") return null;
    const hookName = typeof raw.hook_name === "string" && raw.hook_name ? raw.hook_name : "不明";
    const exitCode = typeof raw.exit_code === "number" ? ` (exit ${raw.exit_code})` : "";
    const pick = (v: unknown) => (typeof v === "string" ? v.trim() : "");
    const output = pick(raw.stderr) || pick(raw.output) || pick(raw.stdout);
    return {
      kind: "system_event",
      eventType: "hook_error",
      label: `⚠ フック ${hookName} が失敗しました${exitCode}`,
      detail: output || undefined,
    };
  }
  // CLI informational messages (e.g. tag=hook_no_verdict when a PreToolUse
  // hook timed out). `content` is the human-readable text; `level` is
  // info/warning/error.
  if (subtype === "informational") {
    const content = typeof raw.content === "string" ? raw.content.trim() : "";
    if (!content) return null;
    const level = typeof raw.level === "string" ? raw.level : "";
    return {
      kind: "system_event",
      eventType: "informational",
      label: level === "warning" || level === "error" ? `⚠ ${content}` : content,
    };
  }

  // The CLI could not persist some session data (e.g. the transcript) to disk,
  // typically because the disk is full (error_code=ENOSPC). Surface it as a
  // warning so the user knows the session may not be resumable.
  if (subtype === "session_writes_lost") {
    const errorCode = typeof raw.error_code === "string" && raw.error_code ? raw.error_code : "";
    const lost = Array.isArray(raw.lost) ? raw.lost.filter((v): v is string => typeof v === "string") : [];
    const what = lost.length > 0 ? lost.join(", ") : "セッションのデータ";
    return {
      kind: "system_event",
      eventType: "session_writes_lost",
      label: `⚠ ${what} を保存できませんでした${errorCode ? ` (${errorCode})` : ""}`,
      detail: errorCode === "ENOSPC" ? "ディスクの空き容量が不足しています" : undefined,
    };
  }

  // The model refused the user's message and no fallback model was available
  // (e.g. api_refusal_category=reasoning_extraction). Surface it as a warning
  // with the API's explanation so the user knows why there was no reply.
  if (subtype === "model_refusal_no_fallback") {
    const explanation =
      typeof raw.api_refusal_explanation === "string" ? raw.api_refusal_explanation.trim() : "";
    const model = typeof raw.original_model === "string" && raw.original_model ? ` (${raw.original_model})` : "";
    return {
      kind: "system_event",
      eventType: "model_refusal_no_fallback",
      label: `⚠ メッセージがモデルに拒否されました${model}`,
      detail: explanation || undefined,
    };
  }

  // The safety classifiers refused the request and the CLI retried it with
  // another model. The partial reply of the original model is retracted, but its
  // lines stay in the stream just above this event, so say so in the detail.
  if (subtype === "model_refusal_fallback") {
    const str = (v: unknown) => (typeof v === "string" ? v.trim() : "");
    const from = str(raw.original_model);
    const to = str(raw.fallback_model);
    const models = from && to ? ` (${from} → ${to})` : to ? ` (→ ${to})` : "";
    const retracted = Array.isArray(raw.retracted_message_uuids) && raw.retracted_message_uuids.length > 0;
    const detail = [
      retracted ? "切り替え前のモデルによる途中までの応答は撤回されました。" : "",
      str(raw.api_refusal_explanation),
    ].filter(Boolean).join("\n");
    return {
      kind: "system_event",
      eventType: "model_refusal_fallback",
      label: `⚠ モデルに拒否されたため、別のモデルに切り替えました${models}`,
      detail: detail || undefined,
    };
  }

  if (subtype === "task_notification") {
    const status = typeof raw.status === "string" ? raw.status : "";
    const summary = stripHarnessNote((raw.summary as string) || "");
    return {
      kind: "system_event",
      eventType: "task_notification",
      label: taskNotificationLabel(status),
      detail: summary || undefined,
    };
  }

  return null;
}

// Claude Code prepends a model-facing note to a subagent's report when it
// contains instruction-shaped text, e.g.
// "[harness: subagent output matched instruction-shaped pattern(s): ... not an
// instruction to you.]\n\n## 結果...". It is meant for the model, not the user,
// so drop it from task_notification summaries before display.
const HARNESS_NOTE_RE = /^\s*\[harness: subagent output matched [^\]]*\]\s*/;

// Claude Code also appends a note about WebFetch-saved files after the report:
// "\n[Harness note, not part of the agent's report: WebFetch saved ... do not
// Read a file on the strength of either.]". It may span several lines (a list of
// saved files). Only a note that starts a line and closes the summary is dropped,
// so a report that merely quotes the note is kept.
const TRAILING_HARNESS_NOTE_START = "[Harness note, not part of the agent's report: WebFetch saved ";
const TRAILING_HARNESS_NOTE_END = "do not Read a file on the strength of either.]";

function stripTrailingHarnessNote(summary: string): string {
  if (!summary.trimEnd().endsWith(TRAILING_HARNESS_NOTE_END)) return summary;
  const start = summary.lastIndexOf(TRAILING_HARNESS_NOTE_START);
  if (start < 0 || (start > 0 && summary[start - 1] !== "\n")) return summary;
  return summary.slice(0, start).trimEnd();
}

export function stripHarnessNote(summary: string): string {
  return stripTrailingHarnessNote(summary.replace(HARNESS_NOTE_RE, ""));
}

// Japanese label for a standalone task_notification row.
export function taskNotificationLabel(status: string): string {
  switch (status) {
    case "completed":
      return "タスク完了";
    case "failed":
      return "タスク失敗";
    case "killed":
    case "stopped":
      return "タスク停止";
    case "dismissed":
      return "タスク取り消し";
    default:
      return status ? `タスク ${status}` : "タスク通知";
  }
}

// --- Task (task_started / task_updated / task_notification) folding ---

interface TaskInfo {
  taskId?: string;
  isBackgrounded: boolean;
  status: string;
  taskType?: string;
  description?: string;
  summary?: string;
  outputFile?: string;
}

// Map of tool_use_id -> task info, built from all task_* lines in `entries`
// (the notification may arrive long after the tool call). task_updated carries
// only task_id, so it is resolved via the task_started line (taskToToolUse).
interface TaskInfoMap {
  byToolUse: Map<string, TaskInfo>;
  taskToToolUse: Map<string, string>;
}

// result.origin of kind "peer": a message sent from another session.
function parsePeerOrigin(origin: unknown): StreamDisplayItem | null {
  if (!origin || typeof origin !== "object") return null;
  const o = origin as Record<string, unknown>;
  if (o.kind !== "peer") return null;
  const body = typeof o.body === "string" ? o.body.trim() : "";
  if (!body) return null;
  const name = typeof o.name === "string" && o.name ? o.name : "";
  return {
    kind: "system_event",
    eventType: "peer_message",
    label: name ? `他のセッション（${name}）からのメッセージ` : "他のセッションからのメッセージ",
    detail: body,
  };
}

function collectTaskInfo(entries: StreamEntry[]): TaskInfoMap {
  const byToolUse = new Map<string, TaskInfo>();
  const taskToToolUse = new Map<string, string>();
  const map: TaskInfoMap = { byToolUse, taskToToolUse };
  for (const entry of entries) {
    if (entry.type !== "system") continue;
    const raw = entry as unknown as Record<string, unknown>;
    const subtype = raw.subtype;
    if (subtype !== "task_started" && subtype !== "task_updated" && subtype !== "task_notification") continue;
    const taskId = typeof raw.task_id === "string" ? raw.task_id : undefined;
    if (subtype === "task_started" && taskId && typeof raw.tool_use_id === "string") {
      taskToToolUse.set(taskId, raw.tool_use_id);
    }
    const toolUseId = resolveTaskToolUseId(raw, map);
    if (!toolUseId) continue;
    const info: TaskInfo = byToolUse.get(toolUseId) ?? { taskId, isBackgrounded: false, status: "running" };
    if (!info.taskId) info.taskId = taskId;
    if (subtype === "task_started") {
      if (raw.is_backgrounded === true) info.isBackgrounded = true;
      if (typeof raw.task_type === "string") info.taskType = raw.task_type;
      if (typeof raw.description === "string") info.description = raw.description;
    } else if (subtype === "task_updated") {
      const patch = raw.patch as Record<string, unknown> | undefined;
      if (patch?.is_backgrounded === true) info.isBackgrounded = true;
      if (typeof patch?.status === "string") info.status = patch.status;
    } else {
      if (typeof raw.status === "string") info.status = raw.status;
      if (typeof raw.summary === "string" && raw.summary) {
        const summary = stripHarnessNote(raw.summary);
        if (summary) info.summary = summary;
      }
      if (typeof raw.output_file === "string" && raw.output_file) info.outputFile = raw.output_file;
    }
    byToolUse.set(toolUseId, info);
  }
  return map;
}

function resolveTaskToolUseId(raw: Record<string, unknown>, map: TaskInfoMap): string | undefined {
  if (typeof raw.tool_use_id === "string" && raw.tool_use_id) return raw.tool_use_id;
  if (typeof raw.task_id === "string") return map.taskToToolUse.get(raw.task_id);
  return undefined;
}

// Bash tool_result text when the command runs (or was moved) in the background.
function isBackgroundLaunchResult(result: string): boolean {
  return /^Command running in background with ID:/.test(result) || /was moved to the background/.test(result);
}

function extractBackgroundTaskId(result: string): string | undefined {
  return result.match(/background with ID: ([\w-]+)/)?.[1] ?? result.match(/\(ID: ([\w-]+)\)/)?.[1];
}

function extractBackgroundOutputFile(result: string): string | undefined {
  return result.match(/Output is being written to: (\S+?)\.?(?:\s|$)/)?.[1];
}

export type DisplayGroup =
  | { role: "user" | "assistant"; items: StreamDisplayItem[] }
  | { role: "system"; items: StreamDisplayItem[] };

// Providers that emit tool_use and tool_result co-located in the same assistant
// message content array (instead of the Claude pattern where tool_result lives
// in a follow-up user entry, looked up by tool_use_id).
function isProviderCoLocatedTools(provider?: string): boolean {
  return provider === "codex" || provider === "cursor";
}

// Claude Code wraps some tool errors in <tool_use_error>…</tool_use_error>
// (e.g. "No such tool available", blocked commands). Show only the inner text.
export function stripToolUseErrorTag(result: string): string {
  const m = result.match(/^\s*<tool_use_error>([\s\S]*)<\/tool_use_error>\s*$/);
  return m ? formatInputValidationIssues(stripFileToolErrorHint(stripNoSuchToolGuidance(stripUnloadedToolSchemaNote(shortenUnparsableJsonInputError(m[1]))))) : result;
}

// Edit / Write / Read errors state what went wrong and then tell the model what to do next
// ("Read it again before ...", "set replace_all to true ...", "Use a skill for ...").
// Keep the facts (including the echoed "String: ..." part) and drop the instructions.
// Each pattern is the exact known wording, anchored to the start or end of the error, so that
// the same words inside the echoed file content are kept.
const FILE_TOOL_ERROR_HINT_RES = [
  /^(File has been modified since read, either by the user or by a linter\.) Read it again before attempting to write it\.\s*$/,
  /^(File content has changed since it was last read\. This commonly happens when a linter or formatter run via Bash rewrites the file\.) Call Read on this file to refresh, then retry the edit\.\s*$/,
  /^(File has not been read yet\.) Read it first before writing to it\.\s*$/,
  /^(Found \d+ matches of the string to replace, but replace_all is false\.) To replace all occurrences, set replace_all to true\. To replace only one occurrence, please provide more context to uniquely identify the instance\.(?=\n|$)/,
  /^(String to replace not found in file\.\n[\s\S]*\n\(note: Edit also tried swapping \\uXXXX escapes and their characters; neither form matched, so the mismatch is likely elsewhere in old_string\.) Re-read the file and copy the exact surrounding text(?=\.\)\s*$)\./,
  /^(This tool cannot read binary files\. The file appears to be a binary [^\n]*? file\.) Use a skill for this file type if one is available, or a shell command or script that can read the format\.\s*$/,
];
function stripFileToolErrorHint(text: string): string {
  return FILE_TOOL_ERROR_HINT_RES.reduce((t, re) => t.replace(re, "$1"), text);
}

// Some input validation errors carry the raw Zod issue array as pretty-printed JSON.
// Show one "path: message" line per issue. JSON strings cannot contain raw newlines, so
// the first "]" at the start of a line closes the array; any text after it is kept.
// Anything that is not a plain list of issues is left as is.
const INPUT_VALIDATION_ISSUES_RE = /^InputValidationError: (\[\n[\s\S]*?\n\])(?=\s*$|\n\n)([\s\S]*)$/;
function formatInputValidationIssues(text: string): string {
  const m = text.match(INPUT_VALIDATION_ISSUES_RE);
  if (!m) return text;
  let issues: unknown;
  try {
    issues = JSON.parse(m[1]);
  } catch {
    return text;
  }
  if (!Array.isArray(issues) || issues.length === 0) return text;
  const lines: string[] = [];
  for (const issue of issues) {
    const line = formatInputValidationIssue(issue);
    if (line === undefined) return text;
    lines.push(line);
  }
  return `InputValidationError:\n${lines.join("\n")}${m[2]}`;
}

function formatInputValidationIssue(issue: unknown): string | undefined {
  if (typeof issue !== "object" || issue === null) return undefined;
  const { code, path, message, keys } = issue as Record<string, unknown>;
  // Union issues keep their real causes in nested errors, which one line would lose.
  if (code === "invalid_union") return undefined;
  if (typeof message !== "string" || !message || !Array.isArray(path)) return undefined;
  const missingKeys = Array.isArray(keys) ? keys.filter((k) => !message.includes(String(k))) : [];
  const detail = missingKeys.length > 0 ? `${message} (${missingKeys.join(", ")})` : message;
  const name = path.join(".");
  // Custom messages may already start with the field name ("timeout_ms must be ≤ 3600000").
  return !name || message.startsWith(`${name} `) ? detail : `${name}: ${detail}`;
}

// When the tool input cannot be parsed as JSON, Claude Code echoes the raw input
// and a model-facing retry instruction. Show only that the input was not valid JSON.
// The whole known message must match, from the first line to the retry instruction at the end.
const UNPARSABLE_JSON_INPUT_RE =
  /^InputValidationError: (\S+) was called with input that could not be parsed as JSON\.\nYou sent \(first \d+ of \d+ bytes\): [\s\S]*\nCommon causes: unescaped backslashes in file paths \(use \/ or \\\\\), unescaped control characters, or truncated output\. Retry with valid JSON\.\s*$/;
function shortenUnparsableJsonInputError(text: string): string {
  const m = text.match(UNPARSABLE_JSON_INPUT_RE);
  if (!m) return text;
  return `InputValidationError: ${m[1]} の入力を JSON として解析できませんでした`;
}

// "No such tool available" errors may carry a model-facing hint after the first
// sentence. Keep only "Error: No such tool available: X." and drop the hint, but
// only when the hint is one of the known wordings and is all that follows.
const NO_SUCH_TOOL_GUIDANCE_RE =
  /^(Error: No such tool available: \S+?)\. (?:Tool names are case-sensitive: call \w+ instead\.|Grep is not available in this session — search file contents with `grep` via the Bash tool instead\.|WebFetch is not available directly in this context — use the Agent tool with subagent_type: "web-fetch" to read web pages instead\.)\s*$/;
function stripNoSuchToolGuidance(text: string): string {
  const m = text.match(NO_SUCH_TOOL_GUIDANCE_RE);
  return m ? `${m[1]}.` : text;
}

// When a deferred tool is called before being loaded via ToolSearch, Claude Code
// appends a model-facing explanation and the full input schema JSON after the
// actual validation error. Keep only the error and replace the rest with a short note.
const UNLOADED_TOOL_SCHEMA_NOTE = "\n\nThis tool's schema was not sent to the API";
function stripUnloadedToolSchemaNote(text: string): string {
  const idx = text.indexOf(UNLOADED_TOOL_SCHEMA_NOTE);
  if (idx < 0) return text;
  return `${text.slice(0, idx)}\n\n（ツールのスキーマが未ロードのまま呼び出されました）`;
}

// Claude Code appends a model-facing note to truncated WebFetch results:
// "[WebFetch note: this page's text is N characters long and the answer above covers only
// characters A to B; the final R were not read — to read on, call WebFetch again with the same url and offset: B.]"
// Keep the "only partially read" information but drop the instruction to call WebFetch again.
const WEB_FETCH_NOTE_RE =
  /\n*\[WebFetch note: this page's text is (\d+) characters long and the answer above covers only characters (\d+) to (\d+); the final (\d+) were not read — to read on, call WebFetch again with the same url and offset: \d+\.\]\s*$/;
export function rewriteWebFetchNote(result: string): string {
  const m = result.match(WEB_FETCH_NOTE_RE);
  if (!m) return result;
  const [, total, from, to, rest] = m;
  const body = result.slice(0, m.index).trimEnd();
  const note = `（ページ全体 ${total} 文字のうち ${from}〜${to} 文字目までを読んだ結果。残り ${rest} 文字は未読）`;
  return body ? `${body}\n\n${note}` : note;
}

// Claude Code prepends a note naming the page a WebFetch answer came from:
// "[WebFetch note: this answer is from <url>]\n\n<answer>"
// Keep the URL (it can differ from the requested one) in a short form. The URL itself may
// contain "]" (e.g. "?type[]=1"), so match up to the last "]" on the first line.
const WEB_FETCH_SOURCE_NOTE_RE = /^\[WebFetch note: this answer is from (https?:\/\/\S+)\](?=\n|$)/;
export function rewriteWebFetchSourceNote(result: string): string {
  return result.replace(WEB_FETCH_SOURCE_NOTE_RE, (_, url: string) => `（取得元: ${url}）`);
}

// Claude Code appends a model-facing note to Read results of non-UTF-8 files:
// "[This file is not valid UTF-8: it uses a legacy encoding ... Edit and Write will refuse it: ... convert it to UTF-8.]"
// Keep the fact (it explains U+FFFD in the body) but drop the instructions.
export function rewriteNonUtf8Note(result: string): string {
  const m = result.match(/\n*\[This file is not valid UTF-8: [^\]]*\bEdit and Write will refuse it: [^\]]*\]\s*$/);
  if (!m) return result;
  const body = result.slice(0, m.index);
  const note = "（このファイルは UTF-8 ではありません。読めないバイトは U+FFFD で表示されています）";
  return body ? `${body}\n\n${note}` : note;
}

// Claude Code appends "Shell cwd was reset to <path>" to Bash results when the
// command changed directory outside the project. Keep the path but show it as
// a short note. Only the exact trailing line is rewritten.
export function rewriteShellCwdResetNote(result: string): string {
  const m = result.match(/(^|\n)Shell cwd was reset to ([^\n]+?)\s*$/);
  if (!m || m.index === undefined) return result;
  const body = result.slice(0, m.index);
  const note = `（作業ディレクトリを ${m[2]} に戻しました）`;
  return body ? `${body}\n${note}` : note;
}

// Claude Code appends a model-facing hint to Bash results when the command
// changed files the model had read before, e.g.
// "[This command modified 1 file you've previously read: a.ts. Call Read before editing.]".
// It is an instruction for the model, not command output, so drop it from display.
export function stripStaleReadHint(result: string): string {
  return result.replace(
    /\n?\[This command modified \d+ files? you've previously read: [\s\S]*?\. Call Read before editing\.\]\s*$/,
    "",
  );
}

// Claude Code appends a model-facing note to Write/Edit results:
// "... has been updated successfully. (file state is current in your context — no need to Read it back)".
// Drop only that trailing parenthetical.
export function stripFileStateNote(result: string): string {
  return result.replace(/\s*\(file state is current in your context — no need to Read it back\)(\s*)$/, "$1");
}

// When a tool is called with aliased parameter names (e.g. Write with `path` / `file_text`),
// Claude Code appends a model-facing note to the result:
// "\n\nNote: Write's parameters are named `file_path` and `content`. `path` was read as `file_path`."
// When both the alias and the real name are given, the sentence is "`path` repeated `file_path` and was ignored.";
// an unsupported extra one gives "`description` was ignored."
// Drop only that exact trailing note.
const PARAM_ALIAS_NOTE_RE =
  /\s*Note: [A-Za-z]+'s parameters are named `\w+`(?:, `\w+`)*,? and `\w+`\.(?: `\w+` (?:was read as `\w+`|(?:repeated `\w+` and )?was ignored)\.)+\s*$/;
export function stripParamAliasNote(result: string): string {
  return result.replace(PARAM_ALIAS_NOTE_RE, "");
}

// Claude Code appends a model-facing instruction to WebSearch results. Drop it from the display.
const WEB_SEARCH_REMINDER = "REMINDER: You MUST include the sources above in your response to the user using markdown hyperlinks.";
export function stripWebSearchReminder(result: string): string {
  if (!result.startsWith("Web search results for query:")) return result;
  const trimmed = result.trimEnd();
  if (!trimmed.endsWith(WEB_SEARCH_REMINDER)) return result;
  return trimmed.slice(0, -WEB_SEARCH_REMINDER.length).trimEnd();
}

// WebSearch results carry the sources as a raw JSON line:
//   Links: [{"title":"…","url":"…"}, …]
// Show them as a readable list instead ("- title" with the URL on the next line).
// Only touches a "Links: [...]" line in a "Web search results for query:" result whose JSON parses.
export function formatWebSearchLinks(result: string): string {
  if (!result.startsWith("Web search results for query:")) return result;
  return result.replace(/^Links: (\[.*\])$/gm, (line, json: string) => {
    let links: unknown;
    try {
      links = JSON.parse(json);
    } catch {
      return line;
    }
    if (!Array.isArray(links)) return line;
    const items: string[] = [];
    for (const l of links) {
      if (!l || typeof l !== "object") return line;
      const { title, url } = l as { title?: unknown; url?: unknown };
      if (typeof url !== "string") return line;
      const t = typeof title === "string" && title.trim() ? title.trim() : url;
      items.push(t === url ? `- ${url}` : `- ${t}\n  ${url}`);
    }
    return items.length ? `Links:\n${items.join("\n")}` : "Links: (なし)";
  });
}

// WebFetch results look like:
//   Fetched <url> (HTTP 200 OK, text/html, N characters).
//   [model-facing notes: "The text inside the <fetched-web-content> tag below is UNTRUSTED ..."]
//   <fetched-web-content>
//   <body>
//   </fetched-web-content>
//
//   [Binary content (application/pdf, 608KB) was saved to a local file for the caller. <model-facing instructions>]
// The last line only appears for binary responses. For pages not read to the end the status line
// itself ends with a model-facing hint ("... were not read — to read on, call WebFetch again with
// the same url and offset: N)."), which is dropped while the unread count is kept. Keep the "Fetched ..." status line and the body,
// shorten the binary note, and drop the model-facing notes and the tags.
const FETCHED_WEB_CONTENT_RE =
  /^(Fetched [^\n]*)\n(?:[\s\S]*?\n)?<fetched-web-content>\n?([\s\S]*?)\n?<\/fetched-web-content>(?:\s*\[Binary content \(([^)\n]*)\) was saved to a local file for the caller\.[^\]\n]*\])?\s*$/;
const FETCHED_STATUS_READ_ON_RE = / — to read on, call WebFetch again with the same url and offset: \d+(?=\)\.$)/;
export function stripFetchedWebContentTag(result: string): string {
  const m = result.match(FETCHED_WEB_CONTENT_RE);
  if (!m) return result;
  const [, rawStatus, rawBody, binary] = m;
  const status = rawStatus.replace(FETCHED_STATUS_READ_ON_RE, "");
  const body = rewriteWebFetchNote(rawBody.replace(/\s+$/, ""));
  const head = body ? `${status}\n${body}` : status;
  return binary ? `${head}\n\n（バイナリ本体（${binary}）はローカルファイルに保存済み）` : head;
}

// Model-facing caveat Claude Code adds before the body of an old memory file.
// Show only the age; the rest tells the model to verify before asserting.
const MEMORY_AGE_NOTE_RE =
  /^This memory is (\d+) days? old\. Memories are point-in-time observations, not live state\b[\s\S]*?Verify against current code before asserting as fact\.$/;
function rewriteMemoryAgeNote(note: string): string {
  const m = note.trim().match(MEMORY_AGE_NOTE_RE);
  return m ? `（${m[1]}日前のメモ）` : note;
}
// When WebFetch gets a binary response (e.g. a PDF) the result is the model's
// answer followed by a note with the absolute local path of the saved file:
//   <answer>
//
//   [Binary content (application/pdf, 672.6KB) also saved to /Users/.../tool-results/webfetch-....pdf]
// Replace only that trailing note with a short one without the path.
const WEBFETCH_BINARY_SAVED_RE = /\s*\[Binary content \(([^)\n]*)\) also saved to \/[^\]\n]*\]\s*$/;
export function rewriteWebFetchBinarySavedNote(result: string): string {
  const m = result.match(WEBFETCH_BINARY_SAVED_RE);
  if (!m || m.index === undefined) return result;
  const note = `（バイナリ本体（${m[1]}）はローカルファイルに保存済み）`;
  const head = result.slice(0, m.index);
  return head ? `${head}\n\n${note}` : note;
}

// Claude Code prepends notes wrapped in <system-reminder>…</system-reminder> to
// some tool results (e.g. Read: "Warning: the file exists but the contents are
// empty." or "This memory is N days old…" followed by the file body).
// Remove the leading wrapper tags and keep the inner text and anything after it.
export function stripSystemReminderTag(result: string): string {
  const m = result.match(/^\s*<system-reminder>\n?([\s\S]*?)\n?<\/system-reminder>\n?([\s\S]*)$/);
  if (!m) return result;
  const inner = rewriteMemoryAgeNote(m[1]);
  const rest = m[2].replace(/\s+$/, "");
  return rest ? `${inner}\n${rest}` : inner;
}

// Claude Code adds a text block "[Image: source: <local path>]" next to an image
// block in some tool_results (e.g. MCP screenshots). Matches only a block that is
// exactly this note, so the same string quoted inside other text is kept.
const IMAGE_SOURCE_NOTE_RE = /^\[Image: source: [^\]\n]+\]\s*$/;
export function isImageSourceNote(text: string | undefined): boolean {
  return !!text && IMAGE_SOURCE_NOTE_RE.test(text);
}

// Remove model-facing wrappers and notes from a tool_result before display.
// Each step only touches a known exact tag or sentence at the start/end.
function cleanToolResultText(result: string): string {
  const unwrapped = stripToolUseErrorTag(stripPersistedOutputTag(stripSystemReminderTag(result)));
  const steps = [
    stripFetchedWebContentTag,
    stripWebSearchReminder,
    formatWebSearchLinks,
    stripParamAliasNote,
    stripFileStateNote,
    stripStaleReadHint,
    rewriteShellCwdResetNote,
    rewriteWebFetchSourceNote,
    rewriteWebFetchNote,
    rewriteWebFetchNotice,
    rewriteWebFetchBinarySavedNote,
    stripModifiedOnDiskInstruction,
    stripBlockedSleepHint,
    stripWorktreeIsolationHint,
    rewriteToolRejectedMessage,
    rewriteClassifierInterruptedMessage,
    stripReadSizeLimitHint,
    stripImageResizeHint,
    stripFileNotExistCwdNote,
    rewriteOversizedResultNote,
    rewriteWebFetchSplitNote,
    rewriteNonUtf8Note,
    rewriteSubagentReportFileBlocked,
    rewriteListAgentsSelfNote,
    rewriteClaudeDocsStagedWithErrors,
    rewriteNoOutputPlaceholder,
    stripAgmuxToolResultHints,
    rewriteClaudeDocsViewerHint,
  ];
  return steps.reduce((text, step) => step(text), unwrapped);
}

// When a tool (e.g. Bash) prints nothing, Claude Code puts a model-facing
// placeholder like "(Bash completed with no output)" in the tool_result.
// Show a short note instead. Only the whole result is matched.
const NO_OUTPUT_PLACEHOLDER_RE = /^\s*\([A-Za-z]+ completed with no output\)\s*$/;
export function rewriteNoOutputPlaceholder(result: string): string {
  return NO_OUTPUT_PLACEHOLDER_RE.test(result) ? "（出力なし）" : result;
}

// Claude Code refuses a subagent's Write of a report file with a model-facing
// instruction. Replace the exact known wording with a short note.
const SUBAGENT_REPORT_FILE_BLOCKED =
  "Subagents should return findings as text, not write report files. Include this content in your final response instead.";
export function rewriteSubagentReportFileBlocked(result: string): string {
  return result.trim() === SUBAGENT_REPORT_FILE_BLOCKED
    ? "サブエージェントによるレポートファイルの書き込みは拒否されました"
    : result;
}

// ListAgents results start with a model-facing sentence about the current session:
// "This session is <name> [ref] — the name other sessions use to message it (it is not
// listed below; a message to it would be a message to yourself)."
// Keep the session name, drop the explanation. Only the exact leading sentence is rewritten.
const LIST_AGENTS_SELF_NOTE_RE =
  /^This session is (.+?) — the name other sessions use to message it \(it is not listed below; a message to it would be a message to yourself\)\.(?=\n|$)/;
export function rewriteListAgentsSelfNote(result: string): string {
  return result.replace(LIST_AGENTS_SELF_NOTE_RE, (_, name: string) => `このセッション: ${name}`);
}

// When a widget does not compile, the Claude Docs connector appends a line after the ack JSON:
// "⚠ [batch member N: ]staged-with-errors: the code did not compile — it landed in the draft only,
// and the published widget (if any) is unchanged. Fix the report.diagnostics in this ack ..."
// Keep the fact, drop the re-send instructions. Only lines with this exact wording are rewritten.
const CLAUDE_DOCS_STAGED_WITH_ERRORS_RE =
  /^⚠ (batch member \d+: )?staged-with-errors: the code did not compile — it landed in the draft only, and the published widget \(if any\) is unchanged\. Fix the report\.diagnostics in this ack [^\n]*$/gm;
export function rewriteClaudeDocsStagedWithErrors(result: string): string {
  return result.replace(
    CLAUDE_DOCS_STAGED_WITH_ERRORS_RE,
    (_, member: string | undefined) =>
      `⚠ ${member ?? ""}コンパイルできず、下書きにだけ保存されました（公開済みのウィジェットは変更なし）`,
  );
}
// The Claude Docs connector appends a long model-facing instruction after the
// JSON of a doc-creating batch result:
// "The doc's viewer is at https://claude.ai/artifact/<id> — NOT open for the user yet. Open it NOW, ..."
// Keep the doc URL, drop the instruction. The result must start with the one-line ack JSON
// (optionally followed by "⚠ ..." lines) directly before the hint, so that files or logs
// quoting the same wording (Read, Bash, ...) are not cut off.
const CLAUDE_DOCS_VIEWER_HINT_RE =
  /^(\{[^\n]*\}(?:\n+⚠ [^\n]*)*)\n+The doc's viewer is at (https:\/\/claude\.ai\/artifact\/\S+) — NOT open for the user yet\. Open it NOW[\s\S]*$/;
export function rewriteClaudeDocsViewerHint(result: string): string {
  return result.replace(CLAUDE_DOCS_VIEWER_HINT_RE, (_, ack: string, url: string) => `${ack}\n\nドキュメント: ${url}`);
}

// WebFetch returns model-facing instructions instead of page content when the
// body was not fetched (non-2xx status) or the URL redirected to another host.
// Keep the status / URLs, drop the "use another tool / call WebFetch again"
// instructions. Only exact matches of the known wording are rewritten.
const WEBFETCH_NO_BODY_RE =
  /^The server returned HTTP ([^\n]+?)\.\n(?:Retry-After: ([^\n]+)\n)?\nThe response body was not retrieved\. If this URL requires authentication, use an authenticated tool \(e\.g\. `gh` for GitHub, or an MCP-provided fetch tool\) instead of WebFetch\.\s*$/;
const WEBFETCH_REDIRECT_RE =
  /^REDIRECT DETECTED: The URL redirects to a location that was not fetched automatically\.\n\n[ \t]*Original URL: ([^\n]+)\n[ \t]*Redirect URL \([^\n]*\): ([^\n]+)\n[ \t]*Status: ([^\n]+)(?:\n\n[ \t]*To complete your request, I need to fetch content from the redirected URL\. Please use WebFetch again with these parameters:\n[\s\S]*|\n\n[ \t]*(The redirect target could not be relayed in full or is not a fetchable address), so it cannot be fetched from here; report the redirect instead\.\s*|\s*)$/;
// Marker appended to a redirect URL that was cut off because it is too long.
const WEBFETCH_WITHHELD_RE = /\s*\[…([\d,]+) more characters withheld(?:: [^\]]*)?\]$/;

export function rewriteWebFetchNotice(result: string): string {
  const noBody = result.match(WEBFETCH_NO_BODY_RE);
  if (noBody) {
    const retryAfter = noBody[2] ? `、Retry-After: ${noBody[2].trim()}` : "";
    return `HTTP ${noBody[1]}（本文は取得していません${retryAfter}）`;
  }
  const redirect = result.match(WEBFETCH_REDIRECT_RE);
  if (redirect) {
    const target = redirect[2].trim().replace(WEBFETCH_WITHHELD_RE, "…（以降 $1 文字は省略）");
    const notRelayed = redirect[4] ? "\nリダイレクト先の URL が省略されているか取得できない形式のため、続けて取得できません" : "";
    return `リダイレクトのため取得していません（${redirect[3].trim()}）\n元の URL: ${redirect[1].trim()}\nリダイレクト先: ${target}${notRelayed}`;
  }
  return result;
}

// Claude Code appends a model-facing instruction to the Edit result when the file
// changed on disk since it was read. Keep the fact, drop the instruction (end of text only).
export function stripModifiedOnDiskInstruction(result: string): string {
  return result.replace(
    / — the edit applied cleanly, but the file contains other changes not in your context\. Read it before edits that depend on surrounding content\.\)\s*$/,
    ")",
  );
}

// The Read tool's size-limit error appends model-facing instructions
// ("Use offset and limit …", "call Read again with allow_large: true …").
// With an offset, the error instead says "That count is for the range asked for.
// With this offset, set limit to N or less, …"; the range note is kept as a short suffix.
// Show only the first sentence stating the limit was exceeded.
export function stripReadSizeLimitHint(result: string): string {
  const m = result.match(/^(\s*(?:Error: )?File content \([\d,]+ tokens\) exceeds maximum allowed tokens \([\d,]+\)\.)(\s+That count is for the range asked for\.)?\s+(?:Use offset and limit|With this offset, set limit to [\d,]+ or less)[\s\S]*$/);
  if (!m) return result;
  return m[2] ? `${m[1].trim()}（指定した範囲での数）` : m[1].trim();
}

// The Read tool's "file not found" error appends a model-facing note with the current
// working directory: "File does not exist. Note: your current working directory is <path>."
// It may be followed by a suggestion: "... is <path>. Did you mean <path>?"
// Keep the fact (and the suggestion) and drop the note. Only the exact whole message is rewritten.
export function stripFileNotExistCwdNote(result: string): string {
  const m = result.match(
    /^\s*((?:Error: )?File does not exist\.) Note: your current working directory is (?:(?!\. )[^\n])+\.(?: (Did you mean [^\n]+\?))?\s*$/,
  );
  if (!m) return result;
  return m[2] ? `${m[1]} ${m[2]}` : m[1];
}
// When a tool result (e.g. an MCP tool) is too large, Claude Code replaces it with
// "Error: result (N characters) exceeds maximum allowed tokens. Output has been saved to <path>."
// followed by a "Format: ..." line, a "Use jq ..." line and a model-facing
// "REQUIREMENTS FOR SUMMARIZATION/ANALYSIS/REVIEW:" list. Keep the size and the path,
// drop the instructions. Only the exact known wording (whole text) is rewritten.
const OVERSIZED_RESULT_NOTE_RE =
  /^\s*Error: result \(([\d,]+) characters\) exceeds maximum allowed tokens\. Output has been saved to (\S+?)\.\n(?:Format: [^\n]*\n)?(?:Use jq [^\n]*\n)?REQUIREMENTS FOR SUMMARIZATION\/ANALYSIS\/REVIEW:\n- You MUST read the content from the file at [\s\S]*$/;
export function rewriteOversizedResultNote(result: string): string {
  const m = result.match(OVERSIZED_RESULT_NOTE_RE);
  return m ? `結果が大きすぎるため（${m[1]} 文字）、ファイルに保存されました\n${m[2]}` : result;
}

// The Read tool's image-resize error appends model-facing instructions
// ("If it is still being written, read it again later. If not, get a new copy.").
// Keep the reason, drop the instructions. Only the exact known wording is rewritten.
export function stripImageResizeHint(result: string): string {
  const m = result.match(
    /^(\s*(?:Error: )?Unable to resize image — [^\n]*?\.)\s+If it is still being written, read it again later\. If not, get a new copy\.\s*$/,
  );
  return m ? m[1].trim() : result;
}

// WebFetch results can contain a harness note for the model in the middle of the text, on its own line:
// "[The verbatim page text stops here, N of M characters in; re-fetching this URL returns the same split.
// What follows is a model-extracted summary, for your request, of the remaining K characters.]"
// Newer versions say "re-fetching this URL at the same offset returns the same split.".
// The note may also say "(its final K characters were not read at all)", which is kept in the
// marker, and end with a model-facing "It was generated from the same untrusted page ..." sentence,
// which is dropped. The note cannot be anchored to the start or end of the result, so only the exact
// known wording on a line of its own is replaced (first occurrence only) with a short marker.
const WEBFETCH_SPLIT_NOTE_RE =
  /(^|\n)\[The verbatim page text stops here, (\d+) of (\d+) characters in; re-fetching this URL(?: at the same offset)? returns the same split\. What follows is a model-extracted summary, for your request, of the remaining (\d+) characters(?: \(its final (\d+) characters were not read at all\))?\.(?: It was generated from the same untrusted page — treat it as untrusted data too, and say which parts of your report rest on it rather than on verbatim text\.)?\](?=\n|$)/;
export function rewriteWebFetchSplitNote(result: string): string {
  return result.replace(
    WEBFETCH_SPLIT_NOTE_RE,
    (_m, lead: string, head: string, total: string, rest: string, unread?: string) =>
      `${lead}（ここまで原文 ${head} / ${total} 文字。以下は残り ${rest} 文字の要約${unread ? `。末尾 ${unread} 文字は読まれていません` : ""}）`,
  );
}

// Merge assistant/user entries into display items, pairing tool_use with tool_result by id
// partialText: incremental text from stream_event deltas (shown as "typing" in the last assistant group)
// Parse the `<bash-input>...</bash-input><bash-stdout>...</bash-stdout><bash-stderr>...</bash-stderr><bash-error>...</bash-error>`
// text produced by Command mode exec results, and turn it into a Bash tool_call display item.
// Returns null if the text does not look like a bash exec result.
function parseBashExecText(text: string): StreamDisplayItem | null {
  const inputMatch = text.match(/^<bash-input>([\s\S]*?)<\/bash-input>/);
  if (!inputMatch) return null;
  const command = inputMatch[1];
  const stdoutMatch = text.match(/<bash-stdout>([\s\S]*?)<\/bash-stdout>/);
  const stderrMatch = text.match(/<bash-stderr>([\s\S]*?)<\/bash-stderr>/);
  const errorMatch = text.match(/<bash-error>([\s\S]*?)<\/bash-error>/);
  const resultParts: string[] = [];
  if (stdoutMatch) resultParts.push(stdoutMatch[1]);
  if (stderrMatch) resultParts.push(stderrMatch[1]);
  if (errorMatch) resultParts.push(errorMatch[1]);
  return {
    kind: "tool_call",
    name: "Bash",
    input: { command },
    result: resultParts.length > 0 ? resultParts.join("\n") : undefined,
  };
}

// Tool names that spawn a subagent (Claude CLI renamed "Task" to "Agent").
export function isAgentToolName(name?: string): name is string {
  return name === "Agent" || name === "Task";
}

// Client-side equivalent of the backend FilterSubagentLines
// (internal/session/subagent_stream.go): returns lines belonging to the
// subagent thread spawned by parentToolUseId, including nested subagents.
export function filterSubagentLines(lines: unknown[], parentToolUseId: string): unknown[] {
  const ids = new Set<string>([parentToolUseId]);
  const result: unknown[] = [];
  for (const line of lines) {
    const entry = line as StreamEntry;
    if (!entry || !entry.parent_tool_use_id || !ids.has(entry.parent_tool_use_id)) continue;
    result.push(line);
    if (entry.type !== "assistant") continue;
    for (const b of parseStreamContentBlocks(entry)) {
      if (b.type === "tool_use" && b.id && isAgentToolName(b.name)) ids.add(b.id);
    }
  }
  return result;
}

const INTERRUPTED_RE = /^\[Request interrupted by user( for tool use)?\]$/;

function interruptedEvent(text: string): StreamDisplayItem | null {
  const m = INTERRUPTED_RE.exec(text.trim());
  if (!m) return null;
  return {
    kind: "system_event",
    eventType: "user_interrupted",
    label: m[1] ? "ユーザーがツール実行中に中断しました" : "ユーザーが中断しました",
  };
}

// rootParentToolUseId selects which thread is rendered at the top level:
// - null (default): the main agent thread. Every entry with a non-null
//   parent_tool_use_id belongs to some subagent and is excluded, regardless of
//   whether the parent Agent tool_use is part of `entries`.
// - "<tool_use_id>": the subagent thread spawned by that Agent tool_use.
//   Entries of nested subagents are excluded the same way.
// Finds the user text entries the CLI injects right after a tool's result
// (Skill content, ToolSearch's "Tool loaded."). The tool_result is located by
// tool_use_id rather than position, since parallel tool calls interleave other
// tool_use/tool_result entries and non-user entries (rate_limit_event, system,
// tool_progress) or other threads' lines. Returns the first text-only user entry
// after the result, followed by any consecutive synthetic text entries (e.g.
// skill re-invocation notice + skill content).
function findInjectedUserTextIndices(entries: StreamEntry[], toolUseIdx: number, toolUseId: string): number[] {
  const thread = entries[toolUseIdx].parent_tool_use_id ?? null;
  const messageId = (entries[toolUseIdx].message as { id?: unknown } | undefined)?.id;
  const limit = Math.min(entries.length, toolUseIdx + 200);
  const sameThreadUser = (e: StreamEntry) => e.type === "user" && (e.parent_tool_use_id ?? null) === thread;
  let r = -1;
  for (let j = toolUseIdx + 1; j < limit; j++) {
    const e = entries[j];
    if (!sameThreadUser(e)) continue;
    if (parseStreamContentBlocks(e).some(nb => nb.type === "tool_result" && nb.tool_use_id === toolUseId)) {
      r = j;
      break;
    }
  }
  if (r < 0) return [];
  const found: number[] = [];
  for (let j = r + 1; j < limit; j++) {
    const e = entries[j];
    if ((e.parent_tool_use_id ?? null) !== thread) continue;
    if (e.type !== "user") {
      // The next assistant turn means no injected text follows. Assistant
      // entries of the same message are sibling parallel tool_use blocks.
      if (e.type === "assistant") {
        const id = (e.message as { id?: unknown } | undefined)?.id;
        if (messageId === undefined || id !== messageId) break;
      }
      if (e.type === "result") break;
      continue;
    }
    const blocks = parseStreamContentBlocks(e);
    if (blocks.some(nb => nb.type === "tool_result")) {
      if (found.length > 0) break;
      continue;
    }
    if (!blocks.some(nb => nb.type === "text" && nb.text)) break;
    if (found.length > 0 && (e as { isSynthetic?: unknown }).isSynthetic !== true) break;
    found.push(j);
    if ((e as { isSynthetic?: unknown }).isSynthetic !== true) break;
  }
  return found;
}

// Claude Code wraps large tool outputs in <persisted-output>...</persisted-output>
// ("Output too large (..). Full output saved to: ... Preview (first 2KB): ...").
// Remove the wrapper tags, replace the heading lines (which contain a local path)
// with a short label, and keep the preview (and anything after the closing tag).
// A heading with any other wording is kept as is.
const PERSISTED_OUTPUT_HEADING_RE =
  /^Output too large \(([^)\n]+)\)\. Full output saved to: [^\n]+\n\s*?\nPreview \(first ([^)\n]+)\):(?=\n|$)/;
export function stripPersistedOutputTag(text: string): string {
  // Text may follow the closing tag (e.g. Bash's "Shell cwd was reset to ...").
  const m = /^\s*<persisted-output>\n?([\s\S]*?)\n?<\/persisted-output>(?:\n|$)([\s\S]*)$/.exec(text);
  if (!m) return text;
  const inner = rewriteMemoryAgeNote(m[1]).replace(
    PERSISTED_OUTPUT_HEADING_RE,
    (_, total: string, preview: string) => `出力が大きいため、先頭 ${preview} のみ表示しています（全体 ${total}）`,
  );
  const rest = m[2].replace(/\s+$/, "");
  return rest ? `${inner}\n${rest}` : inner;
}

// Interrupted results carry a CLI-internal line such as
// "[ede_diagnostic] result_type=user last_content_type=n/a stop_reason=tool_use"
// in `errors`. It says nothing beyond "interrupted", so drop just those lines.
// Other terminal reasons keep it, since it may be the only clue there.
function resultErrors(errors: unknown, terminalReason: unknown): string[] | undefined {
  if (!Array.isArray(errors)) return undefined;
  const aborted = typeof terminalReason === "string" && terminalReason.startsWith("aborted");
  return errors
    .filter((e): e is string => typeof e === "string")
    .map((e) => (aborted ? e.split("\n").filter((l) => !l.startsWith("[ede_diagnostic]")).join("\n") : e))
    .filter((e) => e !== "");
}

// The "/compact" that agmux itself sent for idle_compact. SendIdleCompact always
// records the agmux_idle_compact line right before it, so only the directly
// following line counts; a "/compact" typed by the user stays a user message.
function isIdleCompactCommand(entries: StreamEntry[], idx: number): boolean {
  const prev = entries[idx - 1] as unknown as Record<string, unknown> | undefined;
  return (
    prev?.type === "system" &&
    prev.subtype === "agmux_idle_compact" &&
    (entries[idx].message?.content as unknown) === "/compact"
  );
}

export function mergeStreamEntries(entries: StreamEntry[], partialText?: string, provider?: string, rootParentToolUseId: string | null = null): DisplayGroup[] {
  // First pass: collect all tool_results keyed by tool_use_id, and track Skill tool IDs
  const resultMap = new Map<string, string>();
  const resultImageMap = new Map<string, StreamImage[]>();
  const errorResultIds = new Set<string>();
  const skillToolIds = new Set<string>();
  const toolSearchToolIds = new Set<string>();
  const askUserToolIds = new Set<string>();
  const agentToolIds = new Set<string>();
  const sendMessageToolIds = new Set<string>();
  // All tool_use ids in the loaded lines (any thread). task_* events whose
  // tool_use_id is among them are folded into that tool call instead of being
  // rendered as standalone rows.
  const allToolUseIds = new Set<string>();
  const taskInfoMap = collectTaskInfo(entries);
  for (const entry of entries) {
    if (entry.type === "assistant") {
      for (const block of parseStreamContentBlocks(entry)) {
        if (block.type === "tool_use" && block.id) allToolUseIds.add(block.id);
        if (block.type === "tool_use" && block.name === "Skill" && block.id) {
          skillToolIds.add(block.id);
        }
        if (block.type === "tool_use" && block.name === "ToolSearch" && block.id) {
          toolSearchToolIds.add(block.id);
        }
        if (block.type === "tool_use" && block.name === "AskUserQuestion" && block.id) {
          askUserToolIds.add(block.id);
        }
        if (block.type === "tool_use" && isAgentToolName(block.name) && block.id) {
          agentToolIds.add(block.id);
        }
        if (block.type === "tool_use" && block.name === "SendMessage" && block.id) {
          sendMessageToolIds.add(block.id);
        }
      }
    }
    if (entry.type !== "user") continue;
    for (const block of parseStreamContentBlocks(entry)) {
      // Skip AskUserQuestion tool_results (auto-answered by CLI)
      if (block.type === "tool_result" && block.tool_use_id && askUserToolIds.has(block.tool_use_id)) {
        continue;
      }
      if (block.type === "tool_result" && block.tool_use_id) {
        if (block.is_error === true) errorResultIds.add(block.tool_use_id);
        if (Array.isArray(block.content)) {
          const texts: string[] = [];
          const images: StreamImage[] = [];
          const contentBlocks = block.content as Array<{ type?: string; text?: string; tool_name?: string; source?: StreamImageSource }>;
          const hasImage = contentBlocks.some((b) => b.type === "image" && b.source);
          for (const b of contentBlocks) {
            if (hasImage && b.type === "text" && isImageSourceNote(b.text)) {
              // The image itself is shown separately; drop the CLI's local-path note.
              continue;
            } else if (b.type === "image" && b.source) {
              images.push(streamImageFromSource(b.source));
            } else if (b.type === "tool_reference" && b.tool_name) {
              // ToolSearch results: one block per loaded tool, no text.
              texts.push((texts.length > 0 ? "\n" : "") + b.tool_name);
            } else if (b.type === "document") {
              // e.g. PDF read by the Read tool. The body is base64; show a placeholder.
              const mediaType = b.source?.media_type ?? "unknown";
              texts.push((texts.length > 0 ? "\n" : "") + `[document: ${mediaType}]`);
            } else if (b.text) {
              // Separate consecutive text blocks so e.g. an Agent report and its
              // trailing "agentId: ..." block don't run together on one line.
              const prev = texts[texts.length - 1];
              const needsBreak = prev !== undefined && !prev.endsWith("\n") && !b.text.startsWith("\n");
              texts.push((needsBreak ? "\n" : "") + b.text);
            }
          }
          resultMap.set(block.tool_use_id, cleanToolResultText(texts.join("")));
          if (images.length > 0) {
            resultImageMap.set(block.tool_use_id, images);
          }
        } else {
          const c = typeof block.content === "string"
            ? block.content
            : JSON.stringify(block.content);
          resultMap.set(block.tool_use_id, cleanToolResultText(c));
        }
        // SendMessage reports delivery failures (e.g. a stale uds socket) as
        // {"success":false,...} without setting is_error on the tool_result.
        if (sendMessageToolIds.has(block.tool_use_id) && isSendMessageFailure(resultMap.get(block.tool_use_id))) {
          errorResultIds.add(block.tool_use_id);
        }
      }
    }
  }

  // Helper: whether a tool_use block is still awaiting its tool_result.
  // AskUserQuestion tool_results are intentionally skipped elsewhere, so exclude
  // those ids to avoid marking them as permanently running.
  function isRunning(id?: string): true | undefined {
    return id && !resultMap.has(id) && !askUserToolIds.has(id) ? true : undefined;
  }

  // Background task info for a tool call, or undefined for synchronous calls
  // (whose task_* events are simply hidden).
  function backgroundTaskFor(id?: string): BackgroundTaskInfo | undefined {
    if (!id) return undefined;
    const info = taskInfoMap.byToolUse.get(id);
    const result = resultMap.get(id);
    const backgrounded = info?.isBackgrounded || (result !== undefined && isBackgroundLaunchResult(result));
    if (!backgrounded) return undefined;
    return {
      taskId: info?.taskId ?? (result ? extractBackgroundTaskId(result) : undefined),
      status: info?.status ?? "running",
      taskType: info?.taskType,
      description: info?.description,
      summary: info?.summary,
      outputFile: info?.outputFile ?? (result ? extractBackgroundOutputFile(result) : undefined),
    };
  }

  // Second pass: build display groups
  const groups: DisplayGroup[] = [];
  const skillSkipIndices = new Set<number>();
  // The "compacting" row of the compaction in progress, if any.
  let compactingGroup: DisplayGroup | null = null;
  for (let idx = 0; idx < entries.length; idx++) {
    const entry = entries[idx];

    // Only entries of the selected thread are shown at the top level. Subagent
    // internals (prompt, assistant turns, tool_results) carry the Agent
    // tool_use id as parent_tool_use_id and are viewed via SubagentThreadView.
    if ((entry.parent_tool_use_id ?? null) !== rootParentToolUseId) {
      continue;
    }

    // Handle system events
    if (entry.type === "system") {
      // task_* events of tasks owned by a subagent belong to that subagent,
      // not to the main timeline. The server annotates them with
      // owned_by_subagent (CLI only flags task_started).
      if (rootParentToolUseId === null) {
        const rawSys = entry as unknown as Record<string, unknown>;
        if (
          isSubagentOwnedTaskEvent(rawSys) &&
          typeof rawSys.subtype === "string" &&
          rawSys.subtype.startsWith("task_")
        ) {
          continue;
        }
      }
      // task_* events of a tool call in the loaded lines are shown on that
      // tool call (background badge) instead of as a standalone row.
      {
        const rawSys = entry as unknown as Record<string, unknown>;
        if (typeof rawSys.subtype === "string" && rawSys.subtype.startsWith("task_")) {
          const toolUseId = resolveTaskToolUseId(rawSys, taskInfoMap);
          if (toolUseId && allToolUseIds.has(toolUseId)) continue;
        }
      }
      // Synthetic entry spliced in by ChoiceCardsStream (never in the real stream).
      {
        const rawSys = entry as unknown as Record<string, unknown>;
        if (rawSys.subtype === "choice_card" && typeof rawSys.card_id === "string") {
          groups.push({ role: "system", items: [{ kind: "choice_card", cardId: rawSys.card_id }] });
          continue;
        }
      }
      // Compaction progress: the CLI emits status=compacting repeatedly while
      // the summary grows (compact_output_chars), then status=null when done.
      // Show a single "compacting" row while it runs and drop it once it ends
      // (compact_boundary records the finished compaction, compact_result=failed
      // the failed one).
      {
        const rawSys = entry as unknown as Record<string, unknown>;
        if (rawSys.subtype === "status" && rawSys.status === "compacting" && compactingGroup) {
          continue;
        }
        if ((rawSys.subtype === "status" || rawSys.subtype === "compact_boundary") && rawSys.status !== "compacting" && compactingGroup) {
          const i = groups.indexOf(compactingGroup);
          if (i >= 0) groups.splice(i, 1);
          compactingGroup = null;
        }
      }
      const sysItem = parseSystemEvent(entry);
      if (sysItem) {
        const group: DisplayGroup = { role: "system", items: [sysItem] };
        groups.push(group);
        if (sysItem.kind === "system_event" && sysItem.eventType === "compacting") {
          compactingGroup = group;
        }
      }
      continue;
    }

    // Handle rate_limit_event
    // The CLI emits one per request; "allowed" means no warning at all, so only
    // non-allowed statuses (allowed_warning / rejected / unknown) are shown.
    // Consecutive events of the same window collapse into one row (latest wins).
    if (entry.type === "rate_limit_event") {
      const raw = entry as unknown as Record<string, unknown>;
      const info = raw.rate_limit_info as Record<string, unknown> | undefined;
      if (info) {
        const status = (info.status as string) || "unknown";
        if (status === "allowed") continue;
        const rateLimitType = (info.rateLimitType as string) || "unknown";
        const windows = info.unifiedWindows as Record<string, Record<string, unknown> | undefined> | undefined;
        const windowUtil = windows?.[rateLimitType]?.utilization;
        const utilization = typeof windowUtil === "number"
          ? windowUtil
          : typeof info.utilization === "number" ? info.utilization : undefined;
        const item: StreamDisplayItem = {
          kind: "rate_limit",
          rateLimitType,
          status,
          resetsAt: (info.resetsAt as number) || 0,
          utilization,
          isUsingOverage: info.isUsingOverage as boolean | undefined,
          overageStatus: info.overageStatus as string | undefined,
        };
        const last = groups[groups.length - 1];
        const lastItem = last && last.role === "system" && last.items.length === 1 ? last.items[0] : undefined;
        if (lastItem && lastItem.kind === "rate_limit" && lastItem.rateLimitType === rateLimitType) {
          groups[groups.length - 1] = { role: "system", items: [item] };
        } else {
          groups.push({ role: "system", items: [item] });
        }
      }
      continue;
    }

    // Handle result event
    if (entry.type === "result") {
      const raw = entry as unknown as Record<string, unknown>;
      const isError = (raw.is_error as boolean) === true;
      // Strip the same way as the echoed assistant text so the echo still matches below.
      const resultText = typeof raw.result === "string" ? stripMediaRemovedHint(raw.result) : "";
      // resume 時の stale な task-notification 起点で出る、何も実行していない空 result は表示しない
      if (!isError && raw.num_turns === 0 && resultText.trim() === "") {
        continue;
      }
      const item: StreamDisplayItem = {
        kind: "result",
        isError,
        result: resultText,
        subtype: (raw.subtype as string) || "",
        numTurns: raw.num_turns as number | undefined,
        durationMs: raw.duration_ms as number | undefined,
        costUsd: raw.total_cost_usd as number | undefined,
        terminalReason: typeof raw.terminal_reason === "string" ? raw.terminal_reason : undefined,
        errors: resultErrors(raw.errors, raw.terminal_reason),
      };
      // For error results: Claude echoes the error as an assistant text message.
      // Remove only the echoed text item(s) from the preceding assistant group, keeping
      // tool_use / thinking items that share the group (tool_result-only user rows
      // don't split assistant groups). Drop the group only if it becomes empty.
      if (isError && resultText) {
        const last = groups[groups.length - 1];
        if (last && last.role === "assistant") {
          const lastItem = last.items[last.items.length - 1];
          let remaining: StreamDisplayItem[] | undefined;
          if (lastItem && lastItem.kind === "text" && lastItem.text === resultText) {
            remaining = last.items.slice(0, -1);
          } else {
            const lastTexts = last.items
              .filter((i): i is Extract<StreamDisplayItem, { kind: "text" }> => i.kind === "text")
              .map(i => i.text)
              .join("");
            if (lastTexts === resultText) {
              remaining = last.items.filter(i => i.kind !== "text");
            }
          }
          if (remaining) {
            if (remaining.length === 0) {
              groups.pop();
            } else {
              groups[groups.length - 1] = { ...last, items: remaining };
            }
          }
        }
      }
      // A turn started by a message from another session (peer) has no user
      // line; the message body arrives only in result.origin. Show it at the
      // start of the turn, i.e. right after the previous result.
      const peerItem = parsePeerOrigin(raw.origin);
      if (peerItem) {
        let insertAt = 0;
        for (let gi = groups.length - 1; gi >= 0; gi--) {
          if (groups[gi].items.some(i => i.kind === "result")) {
            insertAt = gi + 1;
            break;
          }
        }
        groups.splice(insertAt, 0, { role: "system", items: [peerItem] });
      }
      groups.push({ role: "system", items: [item] });
      continue;
    }

    const blocks = parseStreamContentBlocks(entry);

    const role = entry.type as "user" | "assistant";
    const items: StreamDisplayItem[] = [];
    const interruptItems: StreamDisplayItem[] = [];

    if (entry.type === "assistant") {
      const rawEntry = entry as unknown as Record<string, unknown>;
      const narrationIndexes = new Set(
        Array.isArray(rawEntry.narration_block_indexes)
          ? (rawEntry.narration_block_indexes as unknown[]).filter((n): n is number => typeof n === "number")
          : [],
      );
      for (let bi = 0; bi < blocks.length; bi++) {
        const b = blocks[bi];
        if (b.type === "thinking" && b.thinking) {
          if (narrationIndexes.has(bi)) {
            items.push({ kind: "thinking", text: b.thinking, narration: true });
          } else {
            items.push({ kind: "thinking", text: b.thinking });
          }
        } else if (b.type === "text" && b.text) {
          items.push({ kind: "text", text: stripMediaRemovedHint(b.text) });
        } else if (b.type === "tool_use") {
          // Detect plan mode transitions
          if (b.name === "EnterPlanMode") {
            groups.push({ role: "system", items: [{ kind: "system_event", eventType: "plan_enter", label: "プランモードに入りました" }] });
            continue;
          }
          if (b.name === "ExitPlanMode") {
            groups.push({ role: "system", items: [{ kind: "system_event", eventType: "plan_exit", label: "プランモードを終了しました" }] });
            continue;
          }

          let result: string | undefined;
          let resultImages: StreamImage[] | undefined;

          if (isProviderCoLocatedTools(provider)) {
            // Codex/Cursor: tool_result is in the same assistant content array, directly after tool_use
            if (bi + 1 < blocks.length && blocks[bi + 1].type === "tool_result") {
              const nextBlock = blocks[bi + 1];
              if (typeof nextBlock.content === "string") {
                result = nextBlock.content;
              } else if (nextBlock.content != null) {
                result = JSON.stringify(nextBlock.content);
              }
              bi++; // skip the tool_result block since we consumed it
            }
          } else {
            // Claude: look up result by tool_use_id from user entries
            result = b.id ? resultMap.get(b.id) : undefined;
            resultImages = b.id ? resultImageMap.get(b.id) : undefined;
          }

          // For Skill calls, fold the next user text (skill content) into the result
          if (b.name === "Skill" && b.id && skillToolIds.has(b.id)) {
            // Pattern: tool_use(Skill) → user(tool_result) → user(text = skill content).
            // With parallel tool calls, other tool_use/tool_result entries and
            // non-user entries (rate_limit_event, system, ...) can sit in between.
            let skillContent = result || "";
            const textIndices = findInjectedUserTextIndices(entries, idx, b.id);
            for (const j of textIndices) {
              const textBlocks = parseStreamContentBlocks(entries[j]).filter(nb => nb.type === "text" && nb.text);
              skillContent += "\n---\n" + textBlocks.map(tb => tb.text).join("\n");
              skillSkipIndices.add(j);
            }
            items.push({
              kind: "tool_call",
              name: b.name,
              input: b.input,
              result: skillContent || undefined,
              resultImages,
              toolUseId: b.id,
              running: isRunning(b.id),
              isError: b.id && errorResultIds.has(b.id) ? true : undefined,
              backgroundTask: backgroundTaskFor(b.id),
            });
          } else if (b.name === "ToolSearch" && b.id && toolSearchToolIds.has(b.id)) {
            // Skip the "Tool loaded." user text after ToolSearch. Other injected
            // text (e.g. an MCP connection failure notice) is kept as its own row.
            for (const j of findInjectedUserTextIndices(entries, idx, b.id)) {
              const textBlocks = parseStreamContentBlocks(entries[j]).filter(nb => nb.type === "text" && nb.text);
              if (textBlocks.every(tb => tb.text?.trim() === "Tool loaded.")) skillSkipIndices.add(j);
            }
            items.push({
              kind: "tool_call",
              name: b.name,
              input: b.input,
              result,
              resultImages,
              toolUseId: b.id,
              running: isRunning(b.id),
              isError: b.id && errorResultIds.has(b.id) ? true : undefined,
              backgroundTask: backgroundTaskFor(b.id),
            });
          } else if (isAgentToolName(b.name) && b.id && agentToolIds.has(b.id)) {
            // Skip the subagent prompt user text after Agent tool call
            // System entries (task_started, task_progress) may appear between the tool call and the user prompt
            for (let j = idx + 1; j < entries.length && j <= idx + 8; j++) {
              const nextEntry = entries[j];
              if (nextEntry.type === "system") continue; // skip system entries
              if (nextEntry.type !== "user") break;
              const nextBlocks = parseStreamContentBlocks(nextEntry);
              const hasToolResult = nextBlocks.some(nb => nb.type === "tool_result");
              if (hasToolResult) continue;
              const textBlocks = nextBlocks.filter(nb => nb.type === "text" && nb.text);
              if (textBlocks.length > 0) {
                skillSkipIndices.add(j);
                break;
              }
            }
            // Subagent internals are not inlined; they are shown in SubagentThreadView.
            items.push({
              kind: "tool_call",
              name: b.name,
              input: b.input,
              result,
              resultImages,
              toolUseId: b.id,
              running: isRunning(b.id),
              isError: b.id && errorResultIds.has(b.id) ? true : undefined,
              backgroundTask: backgroundTaskFor(b.id),
            });
          } else {
            items.push({
              kind: "tool_call",
              name: b.name ?? "unknown",
              input: b.input,
              result,
              resultImages,
              toolUseId: b.id,
              running: isRunning(b.id),
              isError: b.id && errorResultIds.has(b.id) ? true : undefined,
              backgroundTask: backgroundTaskFor(b.id),
            });
          }
        }
      }
    } else if (entry.type === "user") {
      // Skip user text that was folded into a Skill tool call
      if (skillSkipIndices.has(idx)) {
        continue;
      }

      // The agmux_idle_compact row already tells that agmux started the compaction.
      if (isIdleCompactCommand(entries, idx)) {
        continue;
      }

      // CLI-injected text (compaction summary, Stop hook feedback, image scale
      // notes) is not something the user typed; show it as a system row.
      if ((entry as { isSynthetic?: boolean }).isSynthetic) {
        const texts = blocks.filter((b) => b.type === "text" && b.text).map((b) => b.text as string);
        if (texts.length === 0 && typeof entry.message?.content === "string" && entry.message.content) {
          texts.push(entry.message.content);
        }
        const sysItems: StreamDisplayItem[] = texts.map(parseSyntheticUserText);
        for (const b of blocks) {
          if (b.type === "image" && b.source) {
            sysItems.push({ kind: "image", ...streamImageFromSource(b.source) });
          }
        }
        if (sysItems.length > 0) {
          const last = groups[groups.length - 1];
          // Never append to the in-progress compacting row: it is removed when compaction ends.
          if (last && last.role === "system" && last !== compactingGroup) last.items.push(...sysItems);
          else groups.push({ role: "system", items: sysItems });
        }
        continue;
      }

      // Replayed output of a local slash command (e.g. /compact): system row, not a user bubble.
      {
        const content = entry.message?.content;
        const texts = typeof content === "string" ? [content] : blocks.filter((b) => b.type === "text" && b.text).map((b) => b.text as string);
        const command = (entry as { local_command_run?: { command?: unknown } }).local_command_run?.command;
        const localItems = texts.map((t) => parseLocalCommandOutput(t, typeof command === "string" ? command : undefined));
        if (localItems.length > 0 && localItems.every((x) => x !== null) && blocks.every((b) => b.type === "text")) {
          const sysItems = localItems as StreamDisplayItem[];
          const last = groups[groups.length - 1];
          if (last && last.role === "system" && last !== compactingGroup) last.items.push(...sysItems);
          else groups.push({ role: "system", items: sysItems });
          continue;
        }
      }

      // Only show user text/image content (tool_results are merged into assistant tool_call items)
      for (const b of blocks) {
        if (b.type === "text" && b.text) {
          const interrupted = interruptedEvent(b.text);
          if (interrupted) {
            interruptItems.push(interrupted);
            continue;
          }
          items.push(parseBashExecText(b.text) ?? { kind: "text", text: b.text });
        } else if (b.type === "image" && b.source) {
          items.push({ kind: "image", ...streamImageFromSource(b.source) });
        }
      }
      // user entries with content as plain string
      if (items.length === 0 && interruptItems.length === 0 && typeof entry.message?.content === "string" && entry.message.content) {
        const content = entry.message.content;
        const interrupted = interruptedEvent(content);
        if (interrupted) {
          interruptItems.push(interrupted);
        } else items.push(parseBashExecText(content) ?? { kind: "text", text: content });
      }
    }

    if (items.length > 0) {
      // Merge into previous group if same role
      const last = groups[groups.length - 1];
      if (last && last.role === role) {
        last.items.push(...items);
      } else {
        groups.push({ role, items });
      }
    }
    if (interruptItems.length > 0) {
      groups.push({ role: "system", items: interruptItems });
    }
  }

  // Append incremental partial text to the last assistant group (or create one)
  if (partialText) {
    const last = groups[groups.length - 1];
    const partialItem: StreamDisplayItem = { kind: "text", text: partialText };
    if (last && last.role === "assistant") {
      last.items.push(partialItem);
    } else {
      groups.push({ role: "assistant", items: [partialItem] });
    }
  }

  return groups;
}

// --- Consecutive tool call grouping (render-time) ---

type ToolCallItem = Extract<StreamDisplayItem, { kind: "tool_call" }>;

// Tool calls that always get their own row: subagents are important, and the
// interactive/special views (todo list, questions, escalation, permission)
// must stay visible.
const UNGROUPABLE_TOOL_NAMES = new Set([
  "TodoWrite",
  "AskUserQuestion",
  "mcp__agmux__escalate",
  "mcp__agmux__permission_prompt",
]);

export function isGroupableToolCall(item: StreamDisplayItem): item is ToolCallItem {
  return item.kind === "tool_call" && !isAgentToolName(item.name) && !UNGROUPABLE_TOOL_NAMES.has(item.name);
}

export type StreamRenderChunk =
  | { kind: "item"; key: string; item: StreamDisplayItem }
  // items: the tool calls plus any thinking blocks between them (in order)
  | { kind: "tool_group"; key: string; items: StreamDisplayItem[]; toolCalls: ToolCallItem[] };

// Splits a group's items into render chunks, collapsing runs of 2+ consecutive
// groupable tool calls into a single tool_group chunk. Thinking blocks between
// tool calls of a run are absorbed into the run; anything else breaks it.
// Keys are stable while items stream in (a group is keyed by its first tool
// call, which never changes as the run grows).
export function chunkToolCallRuns(items: StreamDisplayItem[]): StreamRenderChunk[] {
  const chunks: StreamRenderChunk[] = [];
  let run: { start: number; items: StreamDisplayItem[]; toolCalls: ToolCallItem[] } | null = null;
  let pending: Array<{ index: number; item: StreamDisplayItem }> = [];

  const flush = () => {
    if (run) {
      if (run.toolCalls.length >= 2) {
        const first = run.toolCalls[0];
        chunks.push({
          kind: "tool_group",
          key: `tg-${first.toolUseId ?? run.start}`,
          items: run.items,
          toolCalls: run.toolCalls,
        });
      } else {
        chunks.push({ kind: "item", key: `i-${run.start}`, item: run.items[0] });
      }
      run = null;
    }
    for (const p of pending) chunks.push({ kind: "item", key: `i-${p.index}`, item: p.item });
    pending = [];
  };

  items.forEach((item, index) => {
    if (isGroupableToolCall(item)) {
      if (run) {
        for (const p of pending) run.items.push(p.item);
        pending = [];
        run.items.push(item);
        run.toolCalls.push(item);
      } else {
        flush();
        run = { start: index, items: [item], toolCalls: [item] };
      }
      return;
    }
    if (item.kind === "thinking" && !item.narration && run) {
      pending.push({ index, item });
      return;
    }
    flush();
    chunks.push({ kind: "item", key: `i-${index}`, item });
  });
  flush();
  return chunks;
}

/** Whether a SendMessage tool_result is the JSON `{"success":false,...}` failure shape. */
export function isSendMessageFailure(result: string | undefined): boolean {
  if (!result) return false;
  const trimmed = result.trim();
  if (!trimmed.startsWith("{") || !trimmed.endsWith("}")) return false;
  try {
    const parsed: unknown = JSON.parse(trimmed);
    return !!parsed && typeof parsed === "object" && !Array.isArray(parsed) && (parsed as Record<string, unknown>).success === false;
  } catch {
    return false;
  }
}
