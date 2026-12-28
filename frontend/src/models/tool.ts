import {
  Terminal, FileText, FilePen, PenLine, Search, Sparkles, Globe, Wrench, Bot, AlertTriangle,
} from "lucide-react";
import type { AskUserQuestionItem } from "./stream";

export function toolIcon(name: string) {
  switch (name) {
    case "Bash": return Terminal;
    case "Read": return FileText;
    case "Write": return FilePen;
    case "Edit": return PenLine;
    case "Grep":
    case "Glob":
    case "ToolSearch": return Search;
    case "Skill": return Sparkles;
    case "WebFetch":
    case "WebSearch": return Globe;
    case "Agent":
    case "Task": return Bot;
    case "mcp__agmux__escalate": return AlertTriangle;
    default: return Wrench;
  }
}

export function toolDescription(name: string, input: unknown): string | null {
  const inp = input && typeof input === "object" ? (input as Record<string, unknown>) : null;
  if (name === "Bash" && inp) {
    if ("description" in inp && inp.description) return String(inp.description);
    if ("command" in inp) return String(inp.command).split("\n")[0].slice(0, 120);
  }
  if ((name === "Read" || name === "Write" || name === "Edit") && inp) {
    // Claude Code accepts `path` as an alias of `file_path`.
    const raw = inp.file_path ?? inp.path;
    if (typeof raw !== "string") return null;
    const fp = raw;
    const parts = fp.split("/");
    return parts[parts.length - 1] || fp;
  }
  if (name === "Skill" && inp && "skill" in inp) {
    const args = inp.args ? ` ${String(inp.args).split("\n")[0]}` : "";
    return `${String(inp.skill)}${args}`;
  }
  if ((name === "Grep" || name === "Glob") && inp && "pattern" in inp) {
    return String(inp.pattern);
  }
  if (name === "ToolSearch" && inp && "query" in inp) {
    return String(inp.query);
  }
  if (name === "WebSearch" && inp && "query" in inp) {
    return String(inp.query);
  }
  if ((name === "Agent" || name === "Task") && inp && "description" in inp) {
    return String(inp.description);
  }
  if (name === "AskUserQuestion" && inp && "questions" in inp && Array.isArray(inp.questions)) {
    const questions = inp.questions as AskUserQuestionItem[];
    return questions[0]?.question?.slice(0, 60) || null;
  }
  if (name === "mcp__agmux__escalate" && inp && "message" in inp) {
    return String(inp.message).slice(0, 80);
  }
  return null;
}

// Category label used to summarize a group of tool calls.
export function toolCategoryLabel(name: string): string {
  switch (name) {
    case "Bash": return "コマンド実行";
    case "Read": return "ファイル読み込み";
    case "Grep":
    case "Glob": return "検索";
    case "Edit":
    case "Write":
    case "NotebookEdit": return "ファイル編集";
    case "WebFetch":
    case "WebSearch": return "Web";
    case "Agent":
    case "Task": return "サブエージェント";
  }
  // mcp__<server>__<tool> -> <tool>
  if (name.startsWith("mcp__")) {
    const parts = name.split("__");
    return parts[parts.length - 1] || name;
  }
  return name;
}

// "コマンド実行 3 · ファイル読み込み 4" (in order of first appearance)
export function summarizeToolCategories(names: string[]): string {
  const counts = new Map<string, number>();
  for (const n of names) {
    const label = toolCategoryLabel(n);
    counts.set(label, (counts.get(label) ?? 0) + 1);
  }
  return Array.from(counts, ([label, count]) => `${label} ${count}`).join(" · ");
}

export function toolSubDetail(name: string, input: unknown): string | null {
  const inp = input && typeof input === "object" ? (input as Record<string, unknown>) : null;
  if (name === "Bash" && inp && "command" in inp) {
    const cmd = String(inp.command).split("\n")[0].slice(0, 120);
    // descriptionがある場合のみコマンドをサブ詳細として表示
    if ("description" in inp && inp.description) return `$ ${cmd}`;
  }
  return null;
}

// --- Todo model ---

export interface TodoItem {
  content: string;
  status: "pending" | "in_progress" | "completed";
  activeForm: string;
}

export function parseTodoInput(input: unknown): TodoItem[] | null {
  const inp = input as { todos?: TodoItem[] } | null;
  if (inp?.todos && Array.isArray(inp.todos)) return inp.todos;
  return null;
}

const HANDBACK_MARKER = "[Subagent hand-back]";
const HANDBACK_REPORT_START = "The report follows:";
const REPORT_INDENT = "  ";

// Bracketed notes the harness may put before the "[Subagent hand-back]" marker.
// A note can span several lines (e.g. a list of files WebFetch saved) and ends
// at the first line that closes the bracket.
const HANDBACK_NOTE_STARTS = [
  "[Harness note, not part of the agent's report:",
  "[harness: subagent output matched instruction-shaped pattern(s):",
];

// When a subagent is cut off by an API error (e.g. a usage limit), the harness
// puts these two lines before the frame. The error line is kept for the reader.
const TERMINATED_EARLY_PREFIX = "Agent terminated early due to an API error:";
const PARTIAL_OUTPUT_PREFIX = "Everything below is PARTIAL output recovered from the agent";
const PARTIAL_OUTPUT_NOTE = "(以下はサブエージェントが打ち切られる前の途中までの出力です)";

// Returns the reader-facing notes when every line is something the harness
// puts before the marker: the tools-used note, a bracketed note, the
// "terminated early" lines, or SendMessage's "Resumed agent" JSON. Returns
// null when any other line is present.
function parseHandbackPreamble(lines: string[]): string[] | null {
  const notes: string[] = [];
  let inNote = false;
  for (const line of lines) {
    const l = line.trim();
    if (inNote || HANDBACK_NOTE_STARTS.some((s) => l.startsWith(s))) {
      inNote = !l.endsWith("]");
      continue;
    }
    if (l.startsWith(TERMINATED_EARLY_PREFIX)) {
      notes.push(l);
      continue;
    }
    if (l.startsWith(PARTIAL_OUTPUT_PREFIX)) {
      notes.push(PARTIAL_OUTPUT_NOTE);
      continue;
    }
    const known =
      l === "" ||
      /^<tools-used-before-summary>[\s\S]*<\/tools-used-before-summary>$/.test(l) ||
      (l.startsWith("{") && l.endsWith("}") && l.includes('"message":"Resumed agent.'));
    if (!known) return null;
  }
  return inNote ? null : notes;
}

/**
 * Claude Code wraps an Agent/Task tool_result in a "[Subagent hand-back]"
 * frame: an optional `<tools-used-before-summary>` note, a fixed preamble that
 * ends with "The report follows:", then the report with every line indented by
 * two spaces. Trailers such as `agentId: ...` and `<usage>` follow at column
 * zero. This strips the note and preamble, un-indents the report and keeps the
 * trailers. If the subagent was cut off by an API error, the error line and a
 * short note that the report is partial are kept above the report. Results without the frame are returned unchanged.
 */
export function stripSubagentHandback(result: string): string {
  const lines = result.split("\n");
  const markerIdx = lines.findIndex((l) => l.startsWith(HANDBACK_MARKER));
  if (markerIdx < 0) return result;
  // Only known harness lines (or blank lines) may precede the marker;
  // otherwise this is not the hand-back frame and nothing is stripped.
  const notes = parseHandbackPreamble(lines.slice(0, markerIdx));
  if (!notes) return result;
  const startIdx = lines.findIndex((l, i) => i >= markerIdx && l.includes(HANDBACK_REPORT_START));
  if (startIdx < 0) return result;
  const head = lines[startIdx];
  const inline = head.slice(head.indexOf(HANDBACK_REPORT_START) + HANDBACK_REPORT_START.length).trim();

  const report: string[] = inline ? [inline] : [];
  let i = startIdx + 1;
  for (; i < lines.length; i++) {
    const l = lines[i];
    if (l.startsWith(REPORT_INDENT)) report.push(l.slice(REPORT_INDENT.length));
    else if (l.trim() === "") report.push("");
    else break;
  }
  const rest = lines.slice(i).join("\n");
  const reportBody = report.join("\n").trim();
  const body = notes.length ? [notes.join("\n"), reportBody].filter(Boolean).join("\n\n") : reportBody;
  return rest ? `${body}\n\n${rest}` : body;
}

// Both trailers are matched only at the end of the result, so the same text
// quoted inside the report itself is left alone. With `isolation: "worktree"`
// the harness puts `worktreePath:` / `worktreeBranch:` lines between the
// agentId line and `<usage>`, so only those known lines may follow it.
const USAGE_TRAILER = /\n?<usage>([^<]*)<\/usage>\s*$/;
const AGENT_ID_TRAILER =
  /(^|\n)(agentId: \S+) \(use SendMessage with [^\n]*\)((?:\n(?:worktreePath|worktreeBranch): [^\n]*)*)\s*$/;

/**
 * Agent/Task tool_results end with trailers meant for the model:
 * `agentId: X (use SendMessage with to: 'X', ... to continue this agent)` and
 * `<usage>subagent_tokens: N\ntool_uses: M\nduration_ms: D</usage>`. This keeps
 * the agentId and the usage numbers but drops the instruction in parentheses
 * and the raw `<usage>` tags.
 */
export function formatAgentResultTrailers(result: string): string {
  let body = result;
  let usage: string | null = null;
  const u = USAGE_TRAILER.exec(body);
  if (u) {
    usage = u[1].trim();
    body = body.slice(0, u.index);
  }
  body = body.replace(AGENT_ID_TRAILER, "$1$2$3");
  if (usage === null) return body;
  return body ? `${body}\n${usage}` : usage;
}

/**
 * Guidance the harness appends to SendMessage results for the model, not the user.
 * Each pattern is replaced with the paired text (empty to drop it).
 */
const SEND_MESSAGE_MODEL_NOTES: [RegExp, string][] = [
  // Queued for a running agent.
  [/\s*If it finishes first, it is resumed with the message and notifies again, so wait for that notification before resending\.\s*$/, ""],
  // A stopped agent was resumed: the notification promise and the output file path.
  [/\s*You'll be notified when it finishes\.(?:\s*Output:\s*\S+)?\s*$/, ""],
  // Sending to a stale uds socket failed: the explanation and the ListAgents instruction.
  [/\s*— the peer process may have restarted, so this socket path is stale\. Call ListAgents to get the current address\.\s*$/, ""],
  // Delivered to another session's inbox: keep only the delivery state, not the notice explanation.
  [/\s*\(another Claude session on this machine; in that session's inbox, not yet read by its Claude — a \[Cross-session delivery notice\] follows if that session holds it[^)]*(?:\([^)]*\)[^)]*)*\)\s*$/, " (another session; in its inbox, not yet read)"],
  // Same, for a uds address: the note follows a semicolon instead of being parenthesized.
  [/; in that session's inbox, not yet read by its Claude — a \[Cross-session delivery notice\] follows if that session holds it[^\n]*$/, " (another session; in its inbox, not yet read)"],
  // Unknown recipient: drop the ListAgents instruction.
  [/\s*Use ListAgents to see everyone you can message\.\s*$/, ""],
  // A stopped agent could not be resumed: drop the repeated "cannot be resumed" phrase
  // (only right after the leading 'Agent "<id>" could not be resumed:').
  [/^(Agent "[^"\n]*" could not be resumed:) This agent cannot be resumed:/, "$1"],
];

/**
 * SendMessage results are a JSON object such as
 * `{"success":true,"message":"Message queued for delivery to <id> at its next tool round. If it finishes first, ...","pin":{...}}`.
 * Returns just the human-readable message (without the resend instruction aimed
 * at the model), or null when the result is not that JSON shape.
 */
export function formatSendMessageResult(result: string): string | null {
  const trimmed = result.trim();
  if (!trimmed.startsWith("{") || !trimmed.endsWith("}")) return null;
  let parsed: unknown;
  try {
    parsed = JSON.parse(trimmed);
  } catch {
    return null;
  }
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return null;
  const message = (parsed as Record<string, unknown>).message;
  if (typeof message !== "string" || message.trim() === "") return null;
  return SEND_MESSAGE_MODEL_NOTES.reduce((text, [note, replacement]) => text.replace(note, replacement), message).trim();
}
