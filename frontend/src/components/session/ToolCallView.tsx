import { useState, useEffect } from "react";
import Markdown from "react-markdown";
import remarkGfm from "remark-gfm";
import {
  CheckCircle2, ListTodo, Circle, AlertTriangle, Loader2, CheckCheck, Clock, CircleSlash,
} from "lucide-react";
import { AnimatePresence, motion } from "motion/react";
import { Modal } from "../ui/Modal";
import type { StreamDisplayItem, AskUserQuestionItem, BackgroundTaskInfo } from "../../models/stream";
import { isAgentToolName, streamImageSrc } from "../../models/stream";
import { toolIcon, toolDescription, toolSubDetail, parseTodoInput } from "../../models/tool";
import { api } from "../../api/client";
import { ToolInputView, ToolResultView } from "./ToolInputView";
import { SubagentThreadView } from "./SubagentThreadView";

const expandTransition = { type: "spring" as const, damping: 25, stiffness: 300 };


function TodoCallView({ item }: { item: Extract<StreamDisplayItem, { kind: "tool_call" }> }) {
  const [open, setOpen] = useState(false);
  const todos = parseTodoInput(item.input);
  if (!todos || todos.length === 0) return null;

  const completed = todos.filter(t => t.status === "completed").length;

  return (
    <>
      <button
        onClick={() => setOpen(true)}
        className="w-full text-left border border-gray-200 rounded-lg overflow-hidden px-2.5 py-1.5 bg-gray-50 hover:bg-gray-100 transition-colors"
      >
        <div className="flex items-center gap-2 mb-1.5">
          <ListTodo className="w-3.5 h-3.5 text-gray-400" />
          <span className="font-medium text-xs text-gray-800">Tasks</span>
          <span className="text-[10px] text-gray-400 ml-auto">{completed}/{todos.length}</span>
        </div>
        <div className="space-y-0.5">
          {todos.map((todo, i) => (
            <div key={i} className="flex items-start gap-1.5 text-xs">
              {todo.status === "completed" ? (
                <CheckCircle2 className="w-3.5 h-3.5 text-green-500 shrink-0 mt-0.5" />
              ) : todo.status === "in_progress" ? (
                <Circle className="w-3.5 h-3.5 text-blue-500 fill-blue-500 shrink-0 mt-0.5" />
              ) : (
                <Circle className="w-3.5 h-3.5 text-gray-300 shrink-0 mt-0.5" />
              )}
              <span className={todo.status === "completed" ? "text-gray-400 line-through" : "text-gray-700"}>
                {todo.content}
              </span>
            </div>
          ))}
        </div>
      </button>
      <Modal
        open={open}
        onClose={() => setOpen(false)}
        title={<span className="flex items-center gap-2"><ListTodo className="w-4 h-4 text-gray-500" />TodoWrite</span>}
      >
        <div className="space-y-3">
          <ToolInputView input={item.input} />
          {item.result !== undefined && (
            <div>
              <span className="text-gray-400 text-[10px] uppercase tracking-wide">Output</span>
              <pre className="text-gray-600 text-xs overflow-x-auto whitespace-pre-wrap mt-0.5">{item.result!.slice(0, 2000)}</pre>
            </div>
          )}
        </div>
      </Modal>
    </>
  );
}

function AskUserQuestionCallView({ item, onAnswer }: { item: Extract<StreamDisplayItem, { kind: "tool_call" }>; onAnswer?: (text: string) => void }) {
  const [expanded, setExpanded] = useState(true);
  const inp = item.input as { questions?: AskUserQuestionItem[] } | undefined;
  const Icon = toolIcon(item.name);
  const desc = toolDescription(item.name, item.input);

  return (
    <div className="border border-orange-200 rounded-lg overflow-hidden bg-orange-50">
      <button
        onClick={() => setExpanded(!expanded)}
        className="w-full text-left px-2.5 py-1.5 hover:bg-orange-100 transition-colors"
      >
        <div className="flex items-center gap-2">
          <Icon className="w-3.5 h-3.5 text-orange-500 shrink-0" />
          <span className="font-medium text-xs text-orange-800">{item.name}</span>
          {desc && (
            <span className="text-xs text-orange-600 truncate min-w-0">{desc}</span>
          )}
        </div>
      </button>
      <AnimatePresence initial={false}>
      {expanded && Array.isArray(inp?.questions) && (
        <motion.div
          className="px-3 pb-3 space-y-3"
          initial={{ height: 0, opacity: 0 }}
          animate={{ height: "auto", opacity: 1 }}
          exit={{ height: 0, opacity: 0 }}
          transition={expandTransition}
          style={{ overflow: "hidden" }}
        >
          {inp.questions.map((q, qi) => (
            <div key={qi}>
              {q.header && (
                <span className="inline-block px-1.5 py-0.5 text-[10px] font-medium bg-orange-200 text-orange-800 rounded mb-1">
                  {q.header}
                </span>
              )}
              <p className="text-sm text-gray-800 mb-2">{q.question}</p>
              <div className="flex flex-wrap gap-2">
                {q.options.map((opt, oi) => (
                  <button
                    key={oi}
                    onClick={() => onAnswer?.(opt.label)}
                    className="px-3 py-1.5 text-xs rounded-lg border bg-white border-gray-300 text-gray-700 hover:bg-blue-50 hover:border-blue-300 hover:text-blue-700 transition-colors"
                    title={opt.description}
                  >
                    {opt.label}
                  </button>
                ))}
              </div>
            </div>
          ))}
        </motion.div>
      )}
      </AnimatePresence>
    </div>
  );
}

function EscalateCallView({ item }: {
  item: Extract<StreamDisplayItem, { kind: "tool_call" }>;
}) {
  const [expanded, setExpanded] = useState(true);
  const inp = item.input as { message?: string } | undefined;
  const isResolved = item.result !== undefined;

  return (
    <div className="border border-red-200 rounded-lg overflow-hidden bg-red-50">
      <button
        onClick={() => setExpanded(!expanded)}
        className="w-full text-left px-2.5 py-1.5 hover:bg-red-100 transition-colors"
      >
        <div className="flex items-center gap-2">
          <AlertTriangle className="w-3.5 h-3.5 text-red-500 shrink-0" />
          <span className="font-medium text-xs text-red-800">Escalation</span>
          {isResolved && <CheckCircle2 className="w-3 h-3 text-green-500 ml-auto shrink-0" />}
          {!isResolved && (
            <span className="text-xs text-amber-600 ml-auto shrink-0">待機中...</span>
          )}
        </div>
      </button>
      <AnimatePresence initial={false}>
      {expanded && (
        <motion.div
          className="px-3 pb-3 space-y-2"
          initial={{ height: 0, opacity: 0 }}
          animate={{ height: "auto", opacity: 1 }}
          exit={{ height: 0, opacity: 0 }}
          transition={expandTransition}
          style={{ overflow: "hidden" }}
        >
          <div className="text-sm text-gray-800 prose prose-sm max-w-none">
            <Markdown remarkPlugins={[remarkGfm]}>{inp?.message ?? ""}</Markdown>
          </div>
          {isResolved && (
            <div className="text-xs text-gray-500 bg-white border border-gray-200 rounded px-2 py-1.5">
              <span className="text-gray-400">Response: </span>
              {item.result}
            </div>
          )}
        </motion.div>
      )}
      </AnimatePresence>
    </div>
  );
}

function PermissionPromptCallView({ item, sessionId, pendingPermission, onResponded }: {
  item: Extract<StreamDisplayItem, { kind: "tool_call" }>;
  sessionId?: string;
  pendingPermission?: { id: string; toolName: string; input: unknown; timedOut?: boolean; timeoutSeconds?: number };
  onResponded?: () => void;
}) {
  const [expanded, setExpanded] = useState(true);
  const [detailsExpanded, setDetailsExpanded] = useState(false);
  const [sending, setSending] = useState(false);
  const inp = item.input as { tool_name?: string; input?: unknown } | undefined;
  const toolInput = inp?.input as Record<string, unknown> | undefined;
  const isResolved = item.result !== undefined;

  // Build tool-specific title suffix and content
  const toolName = inp?.tool_name ?? "";
  const titleSuffix = (() => {
    if (toolName === "Bash" && toolInput?.description) {
      return String(toolInput.description);
    }
    if ((toolName === "Edit" || toolName === "Write") && toolInput?.file_path) {
      return String(toolInput.file_path);
    }
    if (toolInput?.description) {
      return String(toolInput.description);
    }
    return "";
  })();
  const bashCommand = toolName === "Bash" && toolInput?.command ? String(toolInput.command) : null;

  const handleRespond = async (response: "allow" | "deny") => {
    if (!sessionId || sending) return;
    if (!pendingPermission) return;
    setSending(true);
    try {
      await api.respondPermission(sessionId, pendingPermission.id, response);
      onResponded?.();
    } catch {
      // ignore errors
    } finally {
      setSending(false);
    }
  };

  return (
    <div className="border border-amber-200 rounded-lg overflow-hidden bg-amber-50">
      <button
        onClick={() => setExpanded(!expanded)}
        className="w-full text-left px-2.5 py-1.5 hover:bg-amber-100 transition-colors"
      >
        <div className="flex items-center gap-2">
          <AlertTriangle className="w-3.5 h-3.5 text-amber-500 shrink-0" />
          <span className="font-medium text-xs text-amber-800">Permission Request</span>
          <span className="text-xs text-gray-600">{toolName}{titleSuffix ? `: ${titleSuffix}` : ""}</span>
          {pendingPermission?.timedOut && !isResolved && (
            <span className="text-xs text-amber-600 bg-amber-50 border border-amber-200 rounded px-1.5 py-0.5">
              タイムアウト - 自動承認しました
            </span>
          )}
          {isResolved && <CheckCircle2 className="w-3 h-3 text-green-500 ml-auto shrink-0" />}
        </div>
      </button>
      <AnimatePresence initial={false}>
      {expanded && (
        <motion.div
          className="px-3 pb-3 space-y-2"
          initial={{ height: 0, opacity: 0 }}
          animate={{ height: "auto", opacity: 1 }}
          exit={{ height: 0, opacity: 0 }}
          transition={expandTransition}
          style={{ overflow: "hidden" }}
        >
          <div className="text-sm text-gray-800">
            <span className="font-medium">Tool:</span> {toolName}{titleSuffix ? ` — ${titleSuffix}` : ""}
          </div>
          {bashCommand && (
            <pre className="text-xs text-gray-600 bg-gray-900 text-gray-100 border border-gray-700 rounded px-2 py-1.5 overflow-x-auto whitespace-pre-wrap">
              {bashCommand}
            </pre>
          )}
          {inp?.input != null && (
            <details open={detailsExpanded} onToggle={(e) => setDetailsExpanded((e.target as HTMLDetailsElement).open)}>
              <summary className="text-xs text-gray-500 cursor-pointer hover:text-gray-700">詳細 (JSON)</summary>
              <pre className="text-xs text-gray-600 bg-white border border-gray-200 rounded px-2 py-1.5 overflow-x-auto whitespace-pre-wrap mt-1">
                {JSON.stringify(inp.input, null, 2)}
              </pre>
            </details>
          )}
          {isResolved ? (
            <div className="text-xs text-gray-500 bg-white border border-gray-200 rounded px-2 py-1.5">
              <span className="text-gray-400">Response: </span>
              {item.result}
            </div>
          ) : pendingPermission?.timedOut ? (
            <div className="text-xs text-amber-700 bg-amber-50 border border-amber-200 rounded px-2 py-1.5">
              タイムアウト - 自動承認しました
            </div>
          ) : (
            <div className="flex gap-2">
              <button
                onClick={() => handleRespond("allow")}
                disabled={sending}
                className="px-3 py-1.5 text-xs bg-green-600 text-white rounded hover:bg-green-700 disabled:opacity-50"
              >
                {sending ? "..." : "承認"}
              </button>
              <button
                onClick={() => handleRespond("deny")}
                disabled={sending}
                className="px-3 py-1.5 text-xs bg-red-600 text-white rounded hover:bg-red-700 disabled:opacity-50"
              >
                {sending ? "..." : "拒否"}
              </button>
            </div>
          )}
        </motion.div>
      )}
      </AnimatePresence>
    </div>
  );
}

// Shows a spinner and an elapsed-seconds counter, starting from mount time.
// The stream JSONL has no timestamp for when a tool_use started, so mount time
// is used as a stand-in (resets to 0 on page reload). When the CLI reports its
// own elapsed time via tool_progress heartbeats (reportedSeconds), we take the
// max of the two: the heartbeat only ticks every 30s (coarse), and the local
// timer resets to 0 on reload, so neither alone is reliably accurate.
export function RunningBadge({ reportedSeconds }: { reportedSeconds?: number }) {
  const [elapsed, setElapsed] = useState(0);

  useEffect(() => {
    const start = Date.now();
    const id = setInterval(() => {
      setElapsed(Math.floor((Date.now() - start) / 1000));
    }, 1000);
    return () => clearInterval(id);
  }, []);

  const displaySeconds = Math.max(elapsed, reportedSeconds ?? 0);

  return (
    <span className="ml-auto shrink-0 flex items-center gap-1">
      <Loader2 className="w-3 h-3 animate-spin text-blue-500" />
      <span className="text-[11px] text-blue-500 tabular-nums">{displaySeconds}s</span>
    </span>
  );
}

// Labels/colors for a background task status. The tool call itself has
// already finished (it only launched the task); this conveys the task state.
export function backgroundTaskStatusLabel(status: string): { label: string; className: string } {
  switch (status) {
    case "running":
      return { label: "バックグラウンド実行中", className: "text-blue-600 bg-blue-50 border-blue-200" };
    case "completed":
      return { label: "バックグラウンド完了", className: "text-green-700 bg-green-50 border-green-200" };
    case "failed":
      return { label: "バックグラウンド失敗", className: "text-red-600 bg-red-50 border-red-200" };
    case "killed":
    case "stopped":
      return { label: "バックグラウンド停止", className: "text-gray-600 bg-gray-100 border-gray-300" };
    case "dismissed":
      return { label: "バックグラウンド取り消し", className: "text-gray-600 bg-gray-100 border-gray-300" };
    default:
      return { label: `バックグラウンド ${status}`, className: "text-gray-600 bg-gray-100 border-gray-300" };
  }
}

// Compact icon-only indicator for the background task state; the full label
// is available as a tooltip and in the tool call modal.
export function BackgroundTaskBadge({ task, sessionActive }: { task: BackgroundTaskInfo; sessionActive?: boolean }) {
  const { label } = backgroundTaskStatusLabel(task.status);
  const title = task.taskId ? `${label} (task ${task.taskId})` : label;
  let icon;
  switch (task.status) {
    case "running":
      icon = sessionActive
        ? <Loader2 className="w-3.5 h-3.5 animate-spin text-blue-500" />
        : <Clock className="w-3.5 h-3.5 text-blue-500" />;
      break;
    case "completed":
      icon = <CheckCheck className="w-3.5 h-3.5 text-green-600" />;
      break;
    case "failed":
      icon = <AlertTriangle className="w-3.5 h-3.5 text-red-500" />;
      break;
    default:
      icon = <CircleSlash className="w-3.5 h-3.5 text-gray-400" />;
  }
  return (
    <span className="shrink-0 flex items-center" title={title} aria-label={title}>
      {icon}
    </span>
  );
}

function BackgroundTaskSection({ task }: { task: BackgroundTaskInfo }) {
  const { label, className } = backgroundTaskStatusLabel(task.status);
  return (
    <div>
      <span className="text-gray-400 text-[10px] uppercase tracking-wide">バックグラウンドタスク</span>
      <div className="mt-1 space-y-1.5 text-xs">
        <div className="flex items-center gap-2 flex-wrap">
          <span className={`border rounded px-1.5 py-0.5 text-[11px] ${className}`}>{label}</span>
          {task.taskId && <span className="font-mono text-gray-500">ID: {task.taskId}</span>}
          {task.taskType && <span className="text-gray-400">{task.taskType}</span>}
        </div>
        {task.outputFile && (
          <div className="text-gray-500">
            <span className="text-gray-400">Output file: </span>
            <span className="font-mono break-all">{task.outputFile}</span>
          </div>
        )}
        {task.summary && (
          <pre className="text-gray-600 text-xs overflow-x-auto whitespace-pre-wrap">{task.summary.slice(0, 4000)}</pre>
        )}
      </div>
    </div>
  );
}

export function ToolCallView({ item, onAnswer, sessionId, pendingPermission, onPermissionResponded, sessionActive, toolProgress }: {
  item: Extract<StreamDisplayItem, { kind: "tool_call" }>;
  onAnswer?: (text: string) => void;
  sessionId?: string;
  pendingPermission?: { id: string; toolName: string; input: unknown; timedOut?: boolean; timeoutSeconds?: number };
  onPermissionResponded?: () => void;
  sessionActive?: boolean;
  toolProgress?: Record<string, number>;
}) {
  // Hooks must be called before any conditional returns (React Rules of Hooks)
  const [open, setOpen] = useState(false);

  if (item.name === "TodoWrite") {
    return <TodoCallView item={item} />;
  }
  if (item.name === "AskUserQuestion") {
    return <AskUserQuestionCallView item={item} onAnswer={onAnswer} />;
  }
  if (item.name === "mcp__agmux__escalate") {
    return <EscalateCallView item={item} />;
  }
  if (item.name === "mcp__agmux__permission_prompt") {
    return <PermissionPromptCallView item={item} sessionId={sessionId} pendingPermission={pendingPermission} onResponded={onPermissionResponded} />;
  }
  const Icon = toolIcon(item.name);
  const desc = toolDescription(item.name, item.input);
  const subDetail = toolSubDetail(item.name, item.input);
  const done = item.result !== undefined;
  const isAgent = isAgentToolName(item.name) && !!item.toolUseId;

  return (
    <>
      <button
        onClick={() => setOpen(true)}
        className="w-full text-left border border-gray-200 rounded-lg overflow-hidden px-2.5 py-1.5 bg-gray-50 hover:bg-gray-100 transition-colors"
      >
        <div className="flex items-center gap-2">
          <Icon className="w-3.5 h-3.5 text-gray-500 shrink-0" />
          <span className="font-medium text-xs text-gray-800">{item.name}</span>
          {desc && (
            <span className="text-xs text-gray-500 truncate min-w-0">{desc}</span>
          )}
          {done && item.isError ? (
            <AlertTriangle className="w-3 h-3 text-red-500 ml-auto shrink-0" />
          ) : done ? (
            <CheckCircle2 className="w-3 h-3 text-green-500 ml-auto shrink-0" />
          ) : item.running && sessionActive ? (
            <RunningBadge reportedSeconds={item.toolUseId ? toolProgress?.[item.toolUseId] : undefined} />
          ) : null}
          {item.backgroundTask && <BackgroundTaskBadge task={item.backgroundTask} sessionActive={sessionActive} />}
        </div>
        {subDetail && (
          <div className="mt-0.5 ml-[22px] font-mono text-[11px] text-gray-400 truncate">{subDetail}</div>
        )}
      </button>
      <Modal
        open={open}
        onClose={() => setOpen(false)}
        title={<span className="flex items-center gap-2"><Icon className="w-4 h-4 text-gray-500" />{item.name} {desc && <span className="text-gray-400 font-normal">{desc}</span>}</span>}
      >
        <div className="space-y-3">
          <ToolInputView input={item.input} toolName={item.name} />
          {item.resultImages && item.resultImages.length > 0 && (
            <div>
              <span className="text-gray-400 text-[10px] uppercase tracking-wide">Images</span>
              <div className="mt-1 flex flex-wrap gap-2">
                {item.resultImages.map((img, i) => (
                  <img
                    key={i}
                    src={streamImageSrc(img)}
                    loading="lazy"
                    alt={`result-${i}`}
                    className="max-w-full max-h-96 rounded border border-gray-200"
                  />
                ))}
              </div>
            </div>
          )}
          {done && item.result && (
            <div>
              <span className="text-gray-400 text-[10px] uppercase tracking-wide">Output</span>
              <div className="mt-0.5">
                <ToolResultView toolName={item.name} input={item.input} result={item.result} isError={item.isError} />
              </div>
            </div>
          )}
          {item.backgroundTask && <BackgroundTaskSection task={item.backgroundTask} />}
          {isAgent && (
            <div>
              <span className="text-gray-400 text-[10px] uppercase tracking-wide">Subagent Thread</span>
              <div className="mt-1">
                <SubagentThreadView
                  sessionId={sessionId}
                  parentToolUseId={item.toolUseId!}
                  live={!done || item.backgroundTask?.status === "running"}
                  sessionActive={sessionActive}
                  toolProgress={toolProgress}
                />
              </div>
            </div>
          )}
        </div>
      </Modal>
    </>
  );
}
