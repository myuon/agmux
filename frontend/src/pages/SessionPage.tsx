import { Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { SessionLink } from "../components/SessionLink";
import { useNavigateUp, useSessionNavigate } from "../hooks/useHierNav";
import { useParams, useNavigate, useLoaderData, Await, Link } from "react-router-dom";
import { handoffRequestPath, loginRequestPath, loginUrlHost } from "../lib/remoteBrowser";
import { SECRET_RESPONSE_CANCELLED, secretRequestPath, type SecretRequestInfo } from "../lib/secret";
import Markdown from "react-markdown";
import remarkGfm from "remark-gfm";
import {
  Square, RefreshCw, Trash2, ArrowLeft, GitBranch, FolderOpen,
  Sparkles, Settings, Copy,
  RotateCcw, ImagePlus, SendHorizonal, Plus, Slash,
  Code, Eye, X, AlertTriangle, LayoutTemplate, ChevronDown,
  Terminal, Pencil, Inbox,
} from "lucide-react";
import { useExperimental } from "../hooks/useExperimental";
import { useDesktopPane } from "../App";
import { Modal } from "../components/ui/Modal";
import { FileCodeViewer } from "../components/ui/FileCodeViewer";
import { Toast } from "../components/ui/Toast";
import { Chip } from "../components/ui/Chip";
import { IconButton } from "../components/ui/IconButton";
import { IconText } from "../components/ui/IconText";
import { ActionMenu, ActionMenuItem } from "../components/ui/ActionMenu";
import type { Session } from "../types/session";
import { api, type DiffFile, type PromptTemplate } from "../api/client";
import { StatusDot } from "../components/StatusBadge";
import { useMarkSessionRead } from "../hooks/useMarkSessionRead";
import { setActiveSessionName } from "../activeSession";
import { useWebSocket, useStreamSubscription } from "../hooks/useWebSocket";
import { applyStreamCursor } from "../lib/streamCursor";
import { useVisibleInterval } from "../hooks/usePageVisible";
import { ChoiceCardsStream } from "../components/session/ChoiceCards";
import { StreamOutputView, ActiveTasksPanel } from "../components/session/StreamOutputView";
import { ArtifactList } from "../components/session/ArtifactList";
import { ForkPanel } from "../components/session/ForkPanel";
import { DiffDropdown } from "../components/session/DiffDropdown";
import { GoalPanel } from "../components/ui/GoalPanel";
import { ConnectionStatusIndicator } from "../components/ui/ConnectionStatus";
import { PullRequestBadge } from "../components/ui/PullRequestBadge";
import { AlertBanner } from "../components/ui/AlertBanner";
import type { ActiveTask } from "../models/stream";
import type { BackgroundTaskDTO } from "../api/client";

function dtoToActiveTask(dto: BackgroundTaskDTO): ActiveTask {
  return {
    taskId: dto.taskId,
    taskType: dto.taskType,
    agentId: dto.agentId,
    toolUseId: dto.toolUseId,
    description: dto.description,
    startedAt: dto.startedAt,
    lastToolName: dto.lastToolName,
    lastToolInput: dto.lastToolInput,
    output: dto.output,
    usage: dto.usage,
  };
}

type DeferredData = {
  streamOutput: { lines: unknown[]; total: number; start?: number };
  providerVersion: string | null;
  promptTemplates: PromptTemplate[];
};

// Page size for loading older history (scroll-to-top / auto-fill). Same as the
// initial load: on mobile data every extra line costs.
const HISTORY_PAGE_SIZE = 50;
// If a catch-up fetch returns more lines than this, reload the tail instead of
// appending a huge gap.
const CATCHUP_MAX_LINES = 500;

function initialHistoryStart(resp: { lines: unknown[]; total: number; start?: number }): number {
  if (typeof resp.start === "number") return resp.start;
  return Math.max(0, resp.total - resp.lines.length);
}

function ParentSessionLink({ parentId }: { parentId: string }) {
  const [parentName, setParentName] = useState<string | null>(null);
  useEffect(() => {
    api.getSession(parentId).then((s) => setParentName(s.name)).catch(() => {});
  }, [parentId]);
  return (
    <div className="flex items-center gap-1 mb-1 text-xs sm:text-sm text-blue-500">
      <GitBranch className="w-3.5 h-3.5 shrink-0" />
      <span>Sub-session of</span>
      <SessionLink to={`/sessions/${parentId}`} className="underline hover:text-blue-700">
        {parentName ?? parentId}
      </SessionLink>
    </div>
  );
}

// ModelSwitcher renders the model Chip in the session header. For providers
// with a model list API (claude / codex), the Chip becomes clickable and shows
// a dropdown to switch the session's model. The dropdown also has a free-text
// input so any model name can be entered (the candidate list may be outdated).
// Cursor has no model list API, so its Chip stays non-clickable. While a turn
// is in progress the switch is reserved by the backend and applied from the
// next turn; the reservation is shown next to the Chip (session.pendingModel).
function ModelSwitcher({ session, onSwitched, onError }: {
  session: Session;
  onSwitched: (result: { model?: string; pendingModel?: string }) => void;
  onError: () => void;
}) {
  const [open, setOpen] = useState(false);
  const [models, setModels] = useState<{ id: string; name: string }[] | null>(null);
  const [loading, setLoading] = useState(false);
  const [switching, setSwitching] = useState(false);
  const [customModel, setCustomModel] = useState("");
  const containerRef = useRef<HTMLDivElement>(null);

  const switchable = session.provider === "claude" || session.provider === "codex";
  const pendingModel = session.pendingModel || "";

  // Close the dropdown on outside click
  useEffect(() => {
    if (!open) return;
    const handler = (e: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
        setOpen(false);
        setCustomModel("");
      }
    };
    document.addEventListener("mousedown", handler);
    return () => document.removeEventListener("mousedown", handler);
  }, [open]);

  if (!switchable) {
    return (
      <span className="inline-flex items-center"><Chip color="purple">{session.model}</Chip></span>
    );
  }

  const toggleOpen = () => {
    if (open) {
      setOpen(false);
      setCustomModel("");
      return;
    }
    setOpen(true);
    if (models === null && !loading) {
      setLoading(true);
      const fetchModels = session.provider === "codex"
        ? api.getCodexModels().then((ms) => ms.map((m) => ({ id: m.id, name: m.name || m.id })))
        : api.getClaudeModels().then((ms) => ms.map((m) => ({ id: m.id, name: m.name })));
      fetchModels
        .then(setModels)
        .catch(() => setModels([]))
        .finally(() => setLoading(false));
    }
  };

  const switchTo = async (modelId: string) => {
    setOpen(false);
    setCustomModel("");
    // Re-selecting the current model is a no-op, except while a reservation
    // exists: then it cancels the reservation.
    if (switching || modelId === pendingModel) return;
    if (modelId === session.model && !pendingModel) return;
    setSwitching(true);
    try {
      const res = await api.updateSessionModel(session.id, modelId);
      onSwitched({ model: res.model ?? modelId, pendingModel: res.pendingModel ?? "" });
    } catch {
      onError();
    } finally {
      setSwitching(false);
    }
  };

  return (
    <div ref={containerRef} className="relative inline-flex items-center">
      <button
        type="button"
        onClick={toggleOpen}
        disabled={switching}
        title="クリックでモデルを切替"
        className={`inline-flex items-center ${switching ? "opacity-60 cursor-not-allowed" : "hover:opacity-80 cursor-pointer"}`}
      >
        <Chip color="purple">
          {session.model}
          <ChevronDown className="w-3 h-3 ml-0.5" />
        </Chip>
      </button>
      {pendingModel && (
        <span
          className="ml-1 text-[10px] sm:text-xs text-purple-600 whitespace-nowrap"
          title="現在のターンが終わると切り替わります"
        >
          → 次のターンから {pendingModel} に切替予定
        </span>
      )}
      {open && (
        <div className="absolute top-full left-0 mt-1 bg-white border border-gray-200 rounded-lg shadow-lg max-h-60 overflow-y-auto z-50 min-w-44">
          <div className="px-2 py-2 border-b border-gray-100">
            <input
              type="text"
              value={customModel}
              onChange={(e) => setCustomModel(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && !e.nativeEvent.isComposing && customModel.trim()) {
                  void switchTo(customModel.trim());
                }
              }}
              placeholder="モデル名を入力してEnter"
              className="w-full px-2 py-1 text-xs border border-gray-200 rounded focus:outline-none focus:border-purple-400"
              autoFocus
            />
          </div>
          {loading ? (
            <div className="px-3 py-2 text-xs text-gray-400">Loading models...</div>
          ) : models && models.length > 0 ? (
            models.map((m) => (
              <button
                key={m.id}
                type="button"
                className={`w-full text-left px-3 py-2 text-xs hover:bg-purple-50 ${
                  m.id === session.model ? "bg-purple-100 text-purple-800" : "text-gray-700"
                }`}
                onClick={() => void switchTo(m.id)}
              >
                {m.name}
                {m.id === pendingModel && <span className="ml-1 text-purple-600">(予約中)</span>}
                {m.id === session.model && pendingModel && <span className="ml-1 text-gray-400">(選ぶと予約取消)</span>}
              </button>
            ))
          ) : (
            <div className="px-3 py-2 text-xs text-gray-400">No models available</div>
          )}
        </div>
      )}
    </div>
  );
}

function formatTokenCount(n: number): string {
  if (n >= 1000) return `${(n / 1000).toFixed(n >= 10000 ? 0 : 1)}K`;
  return String(n);
}

function ContextUsageRing({ contextTokens, contextWindow }: { contextTokens: number; contextWindow: number }) {
  if (contextTokens <= 0) return null;
  const pct = contextWindow > 0 ? Math.round((contextTokens / contextWindow) * 100) : null;
  const stroke = pct === null ? "#9ca3af" : pct >= 90 ? "#ef4444" : pct >= 75 ? "#f59e0b" : "#60a5fa";
  const tooltip = pct !== null
    ? `${formatTokenCount(contextTokens)} / ${formatTokenCount(contextWindow)} (${pct}%)`
    : formatTokenCount(contextTokens);
  const r = 6;
  const circ = 2 * Math.PI * r;
  const offset = circ - (circ * Math.min(pct ?? 0, 100)) / 100;
  return (
    <span className="inline-flex items-center gap-0.5 text-[10px] text-gray-500" title={tooltip}>
      <svg width="16" height="16" viewBox="0 0 16 16" className="shrink-0">
        <circle cx="8" cy="8" r={r} fill="none" stroke="#e5e7eb" strokeWidth="2" />
        <circle cx="8" cy="8" r={r} fill="none" stroke={stroke} strokeWidth="2"
          strokeDasharray={circ} strokeDashoffset={offset}
          strokeLinecap="round" transform="rotate(-90 8 8)" />
      </svg>
      {pct !== null && <span>{pct}%</span>}
    </span>
  );
}

function SessionPageSkeleton({ sessionId }: { sessionId?: string }) {
  const isDesktopPane = useDesktopPane();
  return (
    <div className={`${isDesktopPane ? "h-full pt-2" : "h-dvh pt-4 sm:pt-8"} flex flex-col px-4 sm:px-8 ${isDesktopPane ? "" : "max-w-4xl mx-auto"}`}>
      <div className="flex items-center gap-3 mb-3">
        {!isDesktopPane && <div className="w-4 h-4 bg-gray-200 rounded animate-pulse" />}
        <span className="inline-flex shrink-0" style={sessionId ? { viewTransitionName: `session-dot-${sessionId}` } : undefined}>
          <div className="w-3 h-3 rounded-full bg-gray-200 animate-pulse" />
        </span>
        <div className="h-7 w-40 bg-gray-200 rounded animate-pulse" style={sessionId ? { viewTransitionName: `session-name-${sessionId}` } : undefined} />
      </div>
      <div className="flex-1 bg-gray-50 rounded-lg animate-pulse" />
    </div>
  );
}

export function SessionPage() {
  const { id: paramId } = useParams<{ id: string }>();
  const loaderData = useLoaderData<{
    session: Session;
    streamOutput: Promise<DeferredData["streamOutput"]>;
    providerVersion: Promise<string | null>;
    promptTemplates: Promise<PromptTemplate[]>;
  }>();
  // Embedded in the project page there is no :id param; the loader decides.
  const sessionId = paramId ?? loaderData.session.id;

  const deferredPromise = useMemo(
    () =>
      Promise.all([loaderData.streamOutput, loaderData.providerVersion, loaderData.promptTemplates]).then(
        ([streamOutput, providerVersion, promptTemplates]) => ({ streamOutput, providerVersion, promptTemplates })
      ),
    [loaderData.streamOutput, loaderData.providerVersion, loaderData.promptTemplates]
  );

  return (
    <Suspense key={sessionId} fallback={<SessionPageSkeleton sessionId={sessionId} />}>
      <Await resolve={deferredPromise}>
        {(deferred: DeferredData) => (
          <SessionPageInner session={loaderData.session} deferred={deferred} />
        )}
      </Await>
    </Suspense>
  );
}

function SessionPageInner({ session: initialSession, deferred }: { session: Session; deferred: DeferredData }) {
  const sessionId = initialSession.id;
  const navigate = useNavigate();
  const sessionNavigate = useSessionNavigate();
  const navigateUp = useNavigateUp();
  const isDesktopPane = useDesktopPane();
  const learningEnabled = useExperimental("learning_inbox");

  const [session, setSession] = useState<Session | null>(initialSession);
  // Viewing the screen reads the session (#859); a turn that ends while it is
  // open is read too.
  const clearUnread = useCallback(() => setSession((prev) => (prev && prev.unread ? { ...prev, unread: false } : prev)), []);
  useMarkSessionRead(sessionId, session?.unread, clearUnread);
  const [message, setMessage] = useState("");
  const [inputMode, setInputMode] = useState<"chat" | "command">("chat");
  const [streamLines, setStreamLines] = useState<unknown[]>(deferred.streamOutput.lines);
  const [partialText, setPartialText] = useState("");
  // Latest estimated thinking tokens (system:thinking_tokens live events); null when not thinking
  const [thinkingTokens, setThinkingTokens] = useState<number | null>(null);
  // CLI-reported elapsed seconds for in-progress tool calls (tool_progress heartbeats),
  // keyed by parent_tool_use_id (the id of the tool_use actually running)
  const [toolProgress, setToolProgress] = useState<Record<string, number>>({});
  const [contextUsage, setContextUsage] = useState<{ contextTokens: number; contextWindow: number } | null>(null);
  // Changed-file summary (path + status, no diff text) for the header badge.
  // The full diff is fetched by DiffDropdown only while its modal is open.
  const [diffFiles, setDiffFiles] = useState<DiffFile[]>([]);


  const [pendingImages, setPendingImages] = useState<{ data: string; mediaType: string; preview: string }[]>([]);
  const [isSending, setIsSending] = useState(false);
  const [sendError, setSendError] = useState<string | null>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const [pendingEscalationId, setPendingEscalationId] = useState<string | null>(null);
  const pendingEscalationIdRef = useRef<string | null>(null);
  pendingEscalationIdRef.current = pendingEscalationId;
  const [escalationMessage, setEscalationMessage] = useState<string | null>(null);
  const [escalationTimedOut, setEscalationTimedOut] = useState(false);
  const [escalationTimeoutSeconds, setEscalationTimeoutSeconds] = useState(300);
  const [escalationLoginUrl, setEscalationLoginUrl] = useState<string | null>(null);
  const [escalationHandoff, setEscalationHandoff] = useState(false);
  const [escalationSecretRequest, setEscalationSecretRequest] = useState<SecretRequestInfo | null>(null);
  const [pendingPermission, setPendingPermission] = useState<{ id: string; toolName: string; input: unknown; timedOut?: boolean; timeoutSeconds?: number } | null>(null);
  const [reconnectToast, setReconnectToast] = useState(false);
  const [restartToast, setRestartToast] = useState<"success" | "error" | null>(null);
  const [disconnectToast, setDisconnectToast] = useState(false);
  const [clearToast, setClearToast] = useState<"success" | "error" | null>(null);
  const [modelToast, setModelToast] = useState<"success" | "reserved" | "cancelled" | "error" | null>(null);
  const [copiedToast, setCopiedToast] = useState(false);
  const [editingName, setEditingName] = useState(false);
  const [nameDraft, setNameDraft] = useState("");
  const [renameError, setRenameError] = useState(false);
  // Guards against saving twice (Enter followed by the resulting blur).
  const nameEditDoneRef = useRef(false);

  const startEditName = () => {
    if (!session) return;
    nameEditDoneRef.current = false;
    setNameDraft(session.name);
    setEditingName(true);
  };

  const finishEditName = (save: boolean) => {
    if (nameEditDoneRef.current) return;
    nameEditDoneRef.current = true;
    setEditingName(false);
    const name = nameDraft.trim();
    if (!save || !session || name === "" || name === session.name) return;
    const prevName = session.name;
    setSession((prev) => (prev ? { ...prev, name } : prev));
    api.renameSession(session.id, name).then((updated) => {
      setSession((prev) => (prev ? { ...prev, name: updated.name, nameSource: updated.nameSource } : prev));
      setActiveSessionName(updated.name);
    }).catch(() => {
      setSession((prev) => (prev ? { ...prev, name: prevName } : prev));
      setRenameError(true);
      setTimeout(() => setRenameError(false), 2000);
    });
  };
  const [showSlashMenu, setShowSlashMenu] = useState(false);
  const [showActionMenu, setShowActionMenu] = useState(false);
  const [showTemplateMenu, setShowTemplateMenu] = useState(false);
  const [slashFilter, setSlashFilter] = useState("");
  const [slashSelectedIndex, setSlashSelectedIndex] = useState(0);
  const [claudeMDOpen, setClaudeMDOpen] = useState(false);
  const [claudeMDFiles, setClaudeMDFiles] = useState<{ path: string; content: string }[] | null>(null);
  const [claudeMDLoading, setClaudeMDLoading] = useState(false);
  const [claudeMDViewMode, setClaudeMDViewMode] = useState<"preview" | "source">("preview");
  const [settingsJSONOpen, setSettingsJSONOpen] = useState(false);
  const [settingsJSONFiles, setSettingsJSONFiles] = useState<{ name: string; content: string }[]>([]);
  const [settingsJSONLoading, setSettingsJSONLoading] = useState(false);
  const [showForkModal, setShowForkModal] = useState(false);
  const [forkMessage, setForkMessage] = useState("");
  const [forkLoading, setForkLoading] = useState(false);
  const [forkPreserveContext, setForkPreserveContext] = useState(true);

  const providerVersion = deferred.providerVersion;
  const streamCursorRef = useRef<number | null>(null);

  // Index of streamLines[0] within the full persisted history. > 0 means older
  // lines exist on the server and can be paged in with getStreamOutputBefore.
  const [historyStart, setHistoryStart] = useState<number>(() => initialHistoryStart(deferred.streamOutput));
  const [loadingOlder, setLoadingOlder] = useState(false);
  const loadingOlderRef = useRef(false);
  // Bumped whenever streamLines is replaced wholesale (reconnect reload,
  // clear) so an in-flight older-page response for the old snapshot is dropped.
  const historyGenRef = useRef(0);
  const historyStartRef = useRef(historyStart);
  historyStartRef.current = historyStart;

  const loadOlderHistory = useCallback(async () => {
    const before = historyStartRef.current;
    if (!sessionId || loadingOlderRef.current || before <= 0) return;
    loadingOlderRef.current = true;
    setLoadingOlder(true);
    const gen = historyGenRef.current;
    try {
      const resp = await api.getStreamOutputBefore(sessionId, before, HISTORY_PAGE_SIZE);
      if (gen !== historyGenRef.current) return;
      // Older lines are prepended; the live cursor (streamCursorRef) tracks the
      // tail of the history and is unaffected.
      setStreamLines((prev) => [...resp.lines, ...prev]);
      setHistoryStart(Math.min(resp.start, before));
    } catch {
      // ignore; user can retry by scrolling to the top again
    } finally {
      loadingOlderRef.current = false;
      setLoadingOlder(false);
    }
  }, [sessionId]);

  // Active tasks (background-running agent / tool calls). Fetched from the
  // backend so the source of truth is the DB. Refetched when new stream
  // lines arrive (the backend updates the table on each line).
  const [activeTasks, setActiveTasks] = useState<ActiveTask[]>([]);
  useEffect(() => {
    if (!sessionId) return;
    let cancelled = false;
    const refresh = async () => {
      try {
        const resp = await api.listBackgroundTasks(sessionId);
        if (cancelled) return;
        setActiveTasks(resp.tasks.map(dtoToActiveTask));
      } catch {
        // ignore; UI will show last known state
      }
    };
    refresh();
    return () => { cancelled = true; };
  }, [sessionId, streamLines.length]);

  // Extract slash_commands from system init messages
  const slashCommands = useMemo(() => {
    for (const line of streamLines) {
      const entry = line as Record<string, unknown>;
      if (entry.type === "system" && entry.subtype === "init") {
        const cmds = entry.slash_commands as string[] | undefined;
        return cmds && cmds.length > 0 ? cmds : [];
      }
    }
    return [];
  }, [streamLines]);

  // Track active session name for notification suppression
  useEffect(() => {
    return () => {
      setActiveSessionName(null);
    };
  }, []);

  // Apply stream lines (live stream_update or an incremental catch-up fetch)
  // to the view. `total` is the persisted line count after these lines.
  const applyStreamLines = useCallback((lines: unknown[], total: number) => {
    if (lines.length === 0) return;
    {
      {
        const regular: unknown[] = [];
        for (const line of lines) {
          const entry = line as Record<string, unknown>;
          if (entry.type === "stream_event") {
            // Extract text delta from content_block_delta events
            const evt = entry.event as { type?: string; delta?: { type?: string; text?: string } } | undefined;
            if (evt?.type === "content_block_delta" && evt.delta?.type === "text_delta" && evt.delta.text) {
              setPartialText((prev) => prev + evt.delta!.text!);
            }
          } else if (entry.type === "system" && entry.subtype === "thinking_tokens") {
            // Transient thinking progress meter: keep only the latest count,
            // never push to streamLines (see issue #675)
            if (typeof entry.estimated_tokens === "number") {
              setThinkingTokens(entry.estimated_tokens);
            }
          } else if (entry.type === "tool_progress") {
            // Transient heartbeat for a long-running tool: keep only the latest
            // elapsed_time_seconds per running tool_use, never push to streamLines
            const parentId = typeof entry.parent_tool_use_id === "string"
              ? entry.parent_tool_use_id
              : typeof entry.tool_use_id === "string" ? entry.tool_use_id : undefined;
            if (parentId && typeof entry.elapsed_time_seconds === "number") {
              const elapsed = entry.elapsed_time_seconds;
              setToolProgress((prev) => ({ ...prev, [parentId]: elapsed }));
            }
          } else {
            // Clear partial text and thinking indicator when a complete assistant message arrives
            if (entry.type === "assistant") {
              setPartialText("");
              setThinkingTokens(null);
            }
            // Also clear the thinking indicator at turn end
            if (entry.type === "result") {
              setThinkingTokens(null);
              setToolProgress({});
            }
            regular.push(line);
          }
        }
        // Cursor-based dedupe (see applyStreamCursor). The cursor must advance
        // here, otherwise a catch-up after a hidden-tab resume or reconnect
        // re-fetches and re-appends everything since the initial load (#1029).
        const { fresh, nextCursor, reset } = applyStreamCursor(regular, total, streamCursorRef.current);
        if (reset) {
          // History was reset; the old start index no longer applies.
          historyGenRef.current++;
          setHistoryStart(0);
        }
        streamCursorRef.current = nextCursor;
        if (fresh.length > 0) {
          setStreamLines((prev) => [...prev, ...fresh]);
        }
      }
    }
  }, []);

  // Fetch what we missed since the cursor. Falls back to a full reload when
  // the stream was reset (total shrank) or the gap is large.
  const catchUpStreamRef = useRef<() => void>(() => {});
  catchUpStreamRef.current = () => {
    if (!sessionId) return;
    const cursor = streamCursorRef.current;
    const fullReload = () =>
      api.getStreamOutput(sessionId).then((resp) => {
        historyGenRef.current++;
        setStreamLines(resp.lines);
        setHistoryStart(initialHistoryStart(resp));
        setPartialText("");
        setThinkingTokens(null);
        streamCursorRef.current = resp.total;
      });
    if (cursor === null) {
      fullReload().catch(() => {});
      return;
    }
    api.getStreamOutputDelta(sessionId, cursor).then((resp) => {
      if (resp.total < cursor || resp.lines.length > CATCHUP_MAX_LINES) {
        return fullReload();
      }
      applyStreamLines(resp.lines, resp.total);
    }).catch(() => {});
  };

  // Listen for WebSocket messages (escalation + stream updates)
  const handleWsMessage = useCallback((msg: { type: string; data: unknown }) => {
    if (msg.type === "escalation") {
      const data = msg.data as { id: string; sessionId: string; message?: string; timeoutSeconds?: number; loginUrl?: string; handoff?: boolean; secretRequest?: SecretRequestInfo | null };
      if (data.sessionId === sessionId) {
        setPendingEscalationId(data.id);
        setEscalationLoginUrl(data.loginUrl || null);
        setEscalationHandoff(data.handoff === true);
        setEscalationSecretRequest(data.secretRequest ?? null);
        setEscalationMessage(data.message ?? null);
        setEscalationTimedOut(false);
        setEscalationTimeoutSeconds(data.timeoutSeconds ?? 300);
      }
    }
    if (msg.type === "escalation_timeout") {
      const data = msg.data as { id: string; sessionId: string };
      if (data.sessionId === sessionId) {
        setEscalationTimedOut(true);
      }
    }
    if (msg.type === "escalation_cancelled") {
      // The waiting request went away (client disconnected / call cancelled).
      const data = msg.data as { id: string; sessionId: string };
      if (data.sessionId === sessionId && pendingEscalationIdRef.current === data.id) {
        setPendingEscalationId(null);
        setEscalationMessage(null);
        setEscalationTimedOut(false);
        setEscalationLoginUrl(null);
        setEscalationSecretRequest(null);
      }
    }
    if (msg.type === "permission_cancelled") {
      const data = msg.data as { id: string; sessionId: string };
      if (data.sessionId === sessionId) {
        setPendingPermission((prev) => (prev && prev.id === data.id ? null : prev));
      }
    }
    if (msg.type === "permission_prompt") {
      const data = msg.data as { id: string; sessionId: string; toolName: string; input: unknown; timeoutSeconds?: number };
      if (data.sessionId === sessionId) {
        setPendingPermission({ id: data.id, toolName: data.toolName, input: data.input, timeoutSeconds: data.timeoutSeconds ?? 300 });
      }
    }
    if (msg.type === "permission_timeout") {
      const data = msg.data as { id: string; sessionId: string };
      if (data.sessionId === sessionId) {
        setPendingPermission((prev) => prev && prev.id === data.id ? { ...prev, timedOut: true } : prev);
      }
    }
    if (msg.type === "status_change") {
      const data = msg.data as { sessionId: string; status: Session["status"]; lastError?: string; unread?: boolean };
      if (data.sessionId === sessionId) {
        setSession(prev => prev ? { ...prev, status: data.status, ...(data.lastError !== undefined ? { lastError: data.lastError } : {}), ...(data.unread !== undefined ? { unread: data.unread } : {}) } : prev);
        // Clear the thinking indicator when the turn ends without an
        // assistant/result event (e.g. the CLI process died mid-thinking)
        if (data.status !== "working") {
          setThinkingTokens(null);
          // A model switch reserved during the turn is applied when it ends;
          // refetch so the model Chip / reservation label stay in sync.
          api.getSession(sessionId).then(setSession).catch(() => {});
        }
      }
    }
    if (msg.type === "session_update") {
      // Pick up renames (manual from elsewhere, or auto-title).
      const list = msg.data as Session[] | null;
      const updated = list?.find((s) => s.id === sessionId);
      if (updated) {
        setSession((prev) => (prev && prev.name !== updated.name ? { ...prev, name: updated.name, nameSource: updated.nameSource } : prev));
      }
    }
    if (msg.type === "context_usage") {
      const data = msg.data as { sessionId: string; contextTokens: number; contextWindow: number };
      if (data.sessionId === sessionId) {
        setContextUsage({ contextTokens: data.contextTokens, contextWindow: data.contextWindow });
      }
    }
    if (msg.type === "subscribed") {
      // The server applied our stream subscription (first open, reconnect or
      // resume from a hidden tab). Lines broadcast before that were not
      // delivered to us, so catch up from the cursor.
      const data = msg.data as { sessionIds?: string[] };
      if (sessionId && data.sessionIds?.includes(sessionId)) catchUpStreamRef.current();
    }
    if (msg.type === "stream_update") {
      const data = msg.data as { sessionId: string; lines: unknown[]; total: number };
      if (data.sessionId === sessionId) applyStreamLines(data.lines, data.total);
    }
  }, [sessionId, applyStreamLines]);
  const { connectionState } = useWebSocket(handleWsMessage);
  useStreamSubscription(useMemo(() => (sessionId ? [sessionId] : []), [sessionId]));

  // After a real disconnect or a hidden-tab pause, resync the session. The
  // stream itself catches up when the server acks the re-subscription. The
  // diff summary is refreshed only after a real disconnect: on resume from a
  // hidden tab the visible-interval poll below already refreshes it.
  const needsSyncRef = useRef(false);
  const needsDiffSyncRef = useRef(false);
  const sawDisconnectRef = useRef(false);
  useEffect(() => {
    if (connectionState === "disconnected" || connectionState === "paused") needsSyncRef.current = true;
    if (connectionState === "disconnected") needsDiffSyncRef.current = true;
    if (connectionState === "connected" && needsSyncRef.current && sessionId) {
      needsSyncRef.current = false;
      api.getSession(sessionId).then(setSession).catch(() => {});
      if (needsDiffSyncRef.current) {
        needsDiffSyncRef.current = false;
        api.getDiffSummary(sessionId).then((r) => setDiffFiles(r.files ?? [])).catch(() => {});
      }
    }
  }, [connectionState, sessionId]);

  // Show toasts on WebSocket connection state changes. "paused" (tab hidden)
  // is intentional and silent.
  useEffect(() => {
    if (connectionState === "disconnected") {
      sawDisconnectRef.current = true;
      setDisconnectToast(true);
    } else if (connectionState === "connected") {
      setDisconnectToast(false);
      if (sawDisconnectRef.current) {
        sawDisconnectRef.current = false;
        setReconnectToast(true);
        const timer = setTimeout(() => setReconnectToast(false), 3000);
        return () => clearTimeout(timer);
      }
    } else if (connectionState === "paused") {
      setDisconnectToast(false);
    }
  }, [connectionState]);

  const MAX_IMAGE_SIZE = 5 * 1024 * 1024; // 5MB
  const ALLOWED_TYPES = ["image/jpeg", "image/png", "image/gif", "image/webp"];

  const addImageFiles = (files: FileList | File[]) => {
    Array.from(files).forEach((file) => {
      if (!ALLOWED_TYPES.includes(file.type)) {
        alert(`Unsupported format: ${file.type}. Supported: JPEG, PNG, GIF, WebP`);
        return;
      }
      if (file.size > MAX_IMAGE_SIZE) {
        alert(`File too large: ${(file.size / 1024 / 1024).toFixed(1)}MB. Max: 5MB`);
        return;
      }
      const reader = new FileReader();
      reader.onload = () => {
        const result = reader.result as string;
        const base64 = result.split(",")[1];
        setPendingImages((prev) => [
          ...prev,
          { data: base64, mediaType: file.type, preview: result },
        ]);
      };
      reader.readAsDataURL(file);
    });
  };

  const removeImage = (index: number) => {
    setPendingImages((prev) => prev.filter((_, i) => i !== index));
  };

  useEffect(() => {
    if (!sessionId) return;
    // Initialize cursor from loader data
    streamCursorRef.current = deferred.streamOutput.total || null;
    setActiveSessionName(initialSession.name);

    api.getPendingEscalation(sessionId).then((r) => {
      if (r.escalation) {
        setPendingEscalationId(r.escalation.id);
        setEscalationLoginUrl(r.escalation.loginUrl || null);
        setEscalationHandoff(r.escalation.handoff === true);
        setEscalationSecretRequest(r.escalation.secretRequest ?? null);
        setEscalationMessage(r.escalation.message ?? null);
        setEscalationTimedOut(r.escalation.timedOut ?? false);
        setEscalationTimeoutSeconds(r.escalation.timeoutSeconds ?? 300);
      }
    }).catch(() => {});
    api.getPendingPermission(sessionId).then((r) => {
      if (r.permission) {
        setPendingPermission({ id: r.permission.id, toolName: r.permission.toolName, input: r.permission.input, timedOut: r.permission.timedOut, timeoutSeconds: r.permission.timeoutSeconds ?? 300 });
      }
    }).catch(() => {});

  }, [sessionId, initialSession.name, deferred.streamOutput.total]);

  // Initial diff summary (not in the route loader so it doesn't delay render).
  useEffect(() => {
    if (!sessionId) return;
    api.getDiffSummary(sessionId).then((r) => setDiffFiles(r.files ?? [])).catch(() => {});
  }, [sessionId]);

  // Polling as fallback (stream updates are primarily via WebSocket).
  // Paused while the tab is hidden. Only the cheap diff summary is polled.
  useVisibleInterval(() => {
    if (!sessionId) return;
    api.getSession(sessionId).then((s) => {
      setSession(s);
    }).catch(() => {});
    api.getDiffSummary(sessionId).then((r) => setDiffFiles(r.files ?? [])).catch(() => {});
  }, 10000);

  const handleSend = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!sessionId || isSending || (!message.trim() && pendingImages.length === 0)) return;
    const text = message;
    const prevImages = pendingImages;
    const images = prevImages.length > 0
      ? prevImages.map(({ data, mediaType }) => ({ data, mediaType }))
      : undefined;
    // Optimistic clear
    setMessage("");
    setPendingImages([]);
    setSendError(null);
    setIsSending(true);
    try {
      if (inputMode === "command") {
        await api.execInSession(sessionId, text);
      } else {
        await api.sendToSession(sessionId, text, images);
      }
      // Stream mode updates arrive via WebSocket automatically
    } catch (err) {
      console.error("Failed to send message:", err);
      // Rollback on failure
      setMessage(text);
      setPendingImages(prevImages);
      setSendError(err instanceof Error ? err.message : "送信に失敗しました");
    } finally {
      setIsSending(false);
    }
  };

  const promptTemplates = deferred.promptTemplates;

  const sendForm = session ? (
    <div className="shrink-0 sticky bottom-0 bg-white -mx-4 sm:-mx-8">
    <form onSubmit={handleSend} className="pt-2 pb-4 px-4 sm:px-8">
      {pendingImages.length > 0 && (
        <div className="flex gap-2 mb-2 flex-wrap">
          {pendingImages.map((img, i) => (
            <div key={i} className="relative group">
              <img
                src={img.preview}
                alt={`preview ${i}`}
                className="w-16 h-16 object-cover rounded border border-gray-200"
              />
              <button
                type="button"
                onClick={() => removeImage(i)}
                disabled={isSending}
                className="absolute -top-1.5 -right-1.5 w-4 h-4 bg-red-500 text-white rounded-full flex items-center justify-center text-[10px] disabled:opacity-60 disabled:cursor-not-allowed"
              >
                <X className="w-2.5 h-2.5" />
              </button>
            </div>
          ))}
        </div>
      )}
      {inputMode === "command" && (
        <div className="flex items-center mb-1.5">
          <span className="inline-flex items-center gap-1 rounded-md bg-amber-100 text-amber-800 px-2 py-0.5 text-xs font-medium">
            <Terminal className="w-3.5 h-3.5" />
            Command mode
            <button
              type="button"
              onClick={() => setInputMode("chat")}
              title="Exit command mode"
              className="ml-0.5 -mr-0.5 rounded hover:bg-amber-200 p-0.5"
            >
              <X className="w-3 h-3" />
            </button>
          </span>
        </div>
      )}
      <div className="flex gap-2 items-center">
        {/* Left action menu */}
        <div className="relative">
          <IconButton
            shape="circle"
            variant="secondary"
            onClick={() => { setShowActionMenu((v) => !v); setShowTemplateMenu(false); }}
            disabled={isSending}
            title={isSending ? "送信中..." : "Actions"}
          >
            <Plus className="w-4 h-4" />
          </IconButton>
          {showActionMenu && (
            <ActionMenu className="absolute bottom-full left-0 mb-1 z-50">
              <ActionMenuItem
                icon={<ImagePlus className="w-4 h-4" />}
                label="Add image"
                onClick={() => {
                  fileInputRef.current?.click();
                  setShowActionMenu(false);
                }}
              />
              {session.type !== "controller" && (
                <ActionMenuItem
                  icon={<Terminal className="w-4 h-4" />}
                  label="Command mode"
                  onClick={() => {
                    setInputMode("command");
                    setShowSlashMenu(false);
                    setShowActionMenu(false);
                  }}
                />
              )}
              {slashCommands.length > 0 && (
                <ActionMenuItem
                  icon={<Slash className="w-4 h-4" />}
                  label="Slash commands"
                  onClick={() => {
                    setMessage("/");
                    setSlashFilter("");
                    setSlashSelectedIndex(0);
                    setShowSlashMenu(true);
                    setShowActionMenu(false);
                  }}
                />
              )}
              {promptTemplates.length > 0 && (
                <ActionMenuItem
                  icon={<LayoutTemplate className="w-4 h-4" />}
                  label="Templates"
                  onClick={() => {
                    setShowActionMenu(false);
                    setShowTemplateMenu(true);
                  }}
                />
              )}
              {learningEnabled && session.type !== "controller" && (
                <ActionMenuItem
                  icon={<Inbox className="w-4 h-4" />}
                  label="振り返る"
                  onClick={async () => {
                    setShowActionMenu(false);
                    try {
                      const r = await api.reviewSessionLearning(session.id);
                      alert(r.started ? "振り返りを開始しました。提案ができたら学びの受信箱に届きます。" : "このセッションは振り返り中です。");
                    } catch (e) {
                      alert(`振り返りを開始できませんでした: ${(e as Error).message}`);
                    }
                  }}
                />
              )}
              {session.type !== "controller" && (
                <ActionMenuItem
                  icon={<Copy className="w-4 h-4" />}
                  label="Duplicate"
                  onClick={async () => {
                    setShowActionMenu(false);
                    try {
                      const newSession = await api.duplicateSession(session.id);
                      sessionNavigate(newSession.id);
                    } catch {
                      alert("Failed to duplicate session");
                    }
                  }}
                />
              )}
              {session.type !== "controller" && (
                <ActionMenuItem
                  icon={<GitBranch className="w-4 h-4" />}
                  label="Fork"
                  onClick={() => {
                    setShowActionMenu(false);
                    setForkMessage("");
                    setForkPreserveContext(true);
                    setShowForkModal(true);
                  }}
                />
              )}
              <ActionMenuItem
                icon={<RotateCcw className="w-4 h-4" />}
                label="Clear context"
                onClick={async () => {
                  setShowActionMenu(false);
                  if (!confirm("Clear session context? This will start a fresh conversation.")) return;
                  try {
                    await api.clearSession(session.id);
                    historyGenRef.current++;
                    setStreamLines([]);
                    setHistoryStart(0);
                    setPartialText("");
                    setContextUsage(null);
                    streamCursorRef.current = 0;
                    api.getSession(session.id).then(setSession);
                    setClearToast("success");
                    setTimeout(() => setClearToast(null), 3000);
                  } catch {
                    setClearToast("error");
                    setTimeout(() => setClearToast(null), 3000);
                  }
                }}
              />
              <ActionMenuItem
                icon={<RefreshCw className="w-4 h-4" />}
                label="Reconnect"
                onClick={async () => {
                  setShowActionMenu(false);
                  if (!confirm("セッションを再接続しますか？")) return;
                  try {
                    await api.reconnectSession(session.id);
                    api.getSession(session.id).then(setSession);
                    setReconnectToast(true);
                    setTimeout(() => setReconnectToast(false), 3000);
                  } catch {
                    alert("再接続に失敗しました");
                  }
                }}
              />
              {session.conversationStarted && (
                <ActionMenuItem
                  icon={<RotateCcw className="w-4 h-4" />}
                  label="Restart (keep history)"
                  onClick={async () => {
                    setShowActionMenu(false);
                    if (!confirm("会話履歴を保持したままセッションを再起動しますか？")) return;
                    try {
                      await api.restartSession(session.id);
                      api.getSession(session.id).then(setSession).catch(() => {});
                      setRestartToast("success");
                      setTimeout(() => setRestartToast(null), 3000);
                    } catch {
                      setRestartToast("error");
                      setTimeout(() => setRestartToast(null), 3000);
                    }
                  }}
                />
              )}
              {session.status !== "paused" && session.status !== "exited" && session.type !== "controller" && (
                <ActionMenuItem
                  icon={<Square className="w-4 h-4" />}
                  label="Stop session"
                  variant="danger"
                  onClick={async () => {
                    setShowActionMenu(false);
                    await api.stopSession(session.id);
                    api.getSession(session.id).then(setSession);
                  }}
                />
              )}
              {session.type !== "controller" && (
                <ActionMenuItem
                  icon={<Trash2 className="w-4 h-4" />}
                  label="Delete session"
                  variant="danger"
                  onClick={async () => {
                    setShowActionMenu(false);
                    if (!confirm("Delete this session?")) return;
                    await api.deleteSession(session.id);
                    navigate("/");
                  }}
                />
              )}
            </ActionMenu>
          )}
        </div>
        <input
          ref={fileInputRef}
          type="file"
          accept="image/jpeg,image/png,image/gif,image/webp"
          multiple
          className="hidden"
          onChange={(e) => {
            if (e.target.files) addImageFiles(e.target.files);
            e.target.value = "";
          }}
        />
        {/* Message input with slash command popup */}
        <div className="relative flex-1">
          {inputMode === "chat" && showSlashMenu && (() => {
            const filtered = slashCommands.filter((cmd) =>
              slashFilter === "" || cmd.toLowerCase().includes(slashFilter.toLowerCase())
            );
            if (filtered.length === 0) return null;
            return (
              <div className="absolute bottom-full left-0 right-0 mb-1 bg-white border border-gray-200 rounded-lg shadow-lg max-h-60 overflow-y-auto z-50">
                {filtered.map((cmd, i) => (
                  <button
                    key={cmd}
                    type="button"
                    className={`w-full text-left px-3 py-2 text-sm hover:bg-blue-50 ${
                      i === slashSelectedIndex ? "bg-blue-100 text-blue-800" : "text-gray-700"
                    }`}
                    onMouseDown={(e) => {
                      e.preventDefault();
                      setMessage(`/${cmd} `);
                      setShowSlashMenu(false);
                    }}
                  >
                    /{cmd}
                  </button>
                ))}
              </div>
            );
          })()}
          <textarea
            ref={(el) => {
              if (el) {
                el.style.height = "36px";
                el.style.height = Math.max(36, Math.min(el.scrollHeight, 120)) + "px";
              }
            }}
            value={message}
            rows={1}
            onChange={(e) => {
              const val = e.target.value;
              setMessage(val);
              if (inputMode === "chat" && val.startsWith("/") && slashCommands.length > 0) {
                const filter = val.slice(1).split(" ")[0];
                if (!val.includes(" ") || val === "/") {
                  setSlashFilter(filter);
                  setSlashSelectedIndex(0);
                  setShowSlashMenu(true);
                } else {
                  setShowSlashMenu(false);
                }
              } else {
                setShowSlashMenu(false);
              }
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter" && e.metaKey && !showSlashMenu) {
                e.preventDefault();
                e.currentTarget.form?.requestSubmit();
                return;
              }
              if (e.key === "Enter" && !showSlashMenu) {
                // Allow default newline behavior; do not submit
                return;
              }
              if (inputMode !== "chat" || !showSlashMenu) return;
              const filtered = slashCommands.filter((cmd) =>
                slashFilter === "" || cmd.toLowerCase().includes(slashFilter.toLowerCase())
              );
              if (filtered.length === 0) return;
              if (e.key === "ArrowDown") {
                e.preventDefault();
                setSlashSelectedIndex((prev) => Math.min(prev + 1, filtered.length - 1));
              } else if (e.key === "ArrowUp") {
                e.preventDefault();
                setSlashSelectedIndex((prev) => Math.max(prev - 1, 0));
              } else if (e.key === "Enter" || e.key === "Tab") {
                e.preventDefault();
                setMessage(`/${filtered[slashSelectedIndex]} `);
                setShowSlashMenu(false);
              } else if (e.key === "Escape") {
                setShowSlashMenu(false);
              }
            }}
            onBlur={() => { setShowSlashMenu(false); setShowActionMenu(false); setShowTemplateMenu(false); }}
            onPaste={(e) => {
              const items = e.clipboardData?.items;
              if (!items) return;
              const imageFiles: File[] = [];
              for (const item of Array.from(items)) {
                if (item.type.startsWith("image/")) {
                  const file = item.getAsFile();
                  if (file) imageFiles.push(file);
                }
              }
              if (imageFiles.length > 0) {
                e.preventDefault();
                addImageFiles(imageFiles);
              }
            }}
            disabled={isSending}
            placeholder={
              inputMode === "command"
                ? `Run a shell command in ${session.projectPath}…`
                : "Send a message..."
            }
            className={`block w-full rounded px-3 py-2 text-sm resize-none h-9 overflow-auto disabled:bg-gray-50 disabled:text-gray-500 disabled:cursor-not-allowed ${
              inputMode === "command"
                ? "border border-amber-400 bg-amber-50 focus:outline-none focus:ring-1 focus:ring-amber-400"
                : "border border-gray-300"
            }`}
          />
        </div>
        {/* Send button */}
        <IconButton
          shape="circle"
          variant="primary"
          type="submit"
          disabled={isSending || (!message.trim() && pendingImages.length === 0)}
          title={isSending ? "送信中..." : message.trim() || pendingImages.length > 0 ? "Send" : "入力してください"}
          className={isSending ? "opacity-60 cursor-not-allowed" : ""}
        >
          <SendHorizonal className="w-4 h-4" />
        </IconButton>
      </div>
      {sendError && (
        <p className="text-red-600 text-xs mt-1" role="alert">
          {sendError}
        </p>
      )}
    </form>
    </div>
  ) : null;

  return (
    <div className={`${isDesktopPane ? "h-full pt-2" : "h-dvh pt-4 sm:pt-8"} flex flex-col px-4 sm:px-8 ${isDesktopPane ? "" : "max-w-4xl mx-auto"}`}>
      {disconnectToast && <Toast message="WebSocket接続が切断されました。再接続を試みています..." variant="warning" />}
      {reconnectToast && <Toast message="再接続に成功しました" />}
      {restartToast === "success" && <Toast message="セッションを再起動しました" />}
      {restartToast === "error" && <Toast message="再起動に失敗しました" variant="error" />}
      {clearToast === "success" && <Toast message="セッションをクリアしました" />}
      {clearToast === "error" && <Toast message="クリアに失敗しました" variant="error" />}
      {modelToast === "success" && <Toast message="モデルを切り替えました" />}
      {modelToast === "reserved" && <Toast message="ターン終了後、次のターンからモデルを切り替えます" />}
      {modelToast === "cancelled" && <Toast message="モデル切替の予約を取り消しました" />}
      {modelToast === "error" && <Toast message="モデルの切替に失敗しました" variant="error" />}
      {copiedToast && <Toast message="セッション名をコピーしました" />}
      {renameError && <Toast message="セッション名の変更に失敗しました" variant="error" />}
      <div className="flex flex-wrap items-center gap-2 sm:gap-3 mb-3 shrink-0">
        {!isDesktopPane && (
          <IconButton onClick={() => navigateUp("/", "/", { viewTransition: true } as never)} title="Back">
            <ArrowLeft className="w-4 h-4" />
          </IconButton>
        )}
        {session ? (
          <>
            <span className="inline-flex shrink-0" style={{ viewTransitionName: `session-dot-${session.id}` }}><StatusDot status={session.status} unread={session.unread} /></span>
            {editingName ? (
              <input
                autoFocus
                value={nameDraft}
                onChange={(e) => setNameDraft(e.target.value)}
                onKeyDown={(e) => {
                  if (e.nativeEvent.isComposing) return;
                  if (e.key === "Enter") {
                    e.preventDefault();
                    finishEditName(true);
                  } else if (e.key === "Escape") {
                    e.preventDefault();
                    finishEditName(false);
                  }
                }}
                onBlur={() => finishEditName(true)}
                aria-label="セッション名"
                className="text-xl sm:text-2xl font-bold min-w-0 grow basis-[17rem] px-1 py-0 rounded border border-indigo-400 bg-white dark:bg-gray-800 focus:outline-none focus:ring-2 focus:ring-indigo-300"
              />
            ) : (
              <span className="inline-flex items-center gap-1 min-w-0 max-w-full">
                <h2
                  className="text-xl sm:text-2xl font-bold hover:text-indigo-600 transition-colors cursor-pointer truncate min-w-0"
                  style={{ viewTransitionName: `session-name-${session.id}` }}
                  onClick={() => {
                    navigator.clipboard.writeText(session.name).then(() => {
                      setCopiedToast(true);
                      setTimeout(() => setCopiedToast(false), 1500);
                    }).catch(() => {});
                  }}
                  title="クリックでセッション名をコピー"
                >{session.name}</h2>
                {session.type !== "external" && (
                  <IconButton onClick={startEditName} title="セッション名を編集">
                    <Pencil className="w-3.5 h-3.5" />
                  </IconButton>
                )}
              </span>
            )}
            <span className="text-xs text-gray-400" style={{ viewTransitionName: `session-status-${session.id}` }}>{session.status}</span>
            {session.provider && (() => {
              const versionMatch = providerVersion?.match(/\d+\.\d+\.\d+/)?.[0];
              const chip = (
                <Chip color={session.provider === "codex" ? "green" : session.provider === "claude" ? "blue" : "gray"}>
                  {session.provider.charAt(0).toUpperCase() + session.provider.slice(1)}
                  {versionMatch && ` ${versionMatch}`}
                </Chip>
              );
              if (versionMatch) {
                let href: string | undefined;
                if (session.provider === "claude") {
                  const fragment = versionMatch.replace(/\./g, "-");
                  href = `https://code.claude.com/docs/en/changelog#${fragment}`;
                } else if (session.provider === "codex") {
                  href = `https://github.com/openai/codex/releases/tag/rust-v${versionMatch}`;
                }
                if (href) {
                  return (
                    <a
                      href={href}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="hover:opacity-80 inline-flex items-center"
                    >
                      {chip}
                    </a>
                  );
                }
              }
              return chip;
            })()}
            {session.model && (
              <ModelSwitcher
                session={session}
                onSwitched={({ model, pendingModel }) => {
                  const hadPending = !!session.pendingModel;
                  setSession((prev) => (prev ? { ...prev, model, pendingModel } : prev));
                  api.getSession(session.id).then(setSession).catch(() => {});
                  setModelToast(pendingModel ? "reserved" : hadPending && model === session.model ? "cancelled" : "success");
                  setTimeout(() => setModelToast(null), 3000);
                }}
                onError={() => {
                  setModelToast("error");
                  setTimeout(() => setModelToast(null), 3000);
                }}
              />
            )}
            {contextUsage && (
              <ContextUsageRing contextTokens={contextUsage.contextTokens} contextWindow={contextUsage.contextWindow} />
            )}
            {session.roleTemplate && (
              <span className="inline-flex items-center" style={{ viewTransitionName: `session-role-${session.id}` }}><Chip color="orange">{session.roleTemplate}</Chip></span>
            )}
            {session.type === "ephemeral" && (
              <Chip color="blue">Ephemeral</Chip>
            )}
          </>
        ) : (
          <>
            <span className="inline-flex shrink-0" style={{ viewTransitionName: `session-dot-${sessionId}` }}>
              <div className="w-3 h-3 rounded-full bg-gray-200 animate-pulse" />
            </span>
            <div className="h-7 w-40 bg-gray-200 rounded animate-pulse" style={{ viewTransitionName: `session-name-${sessionId}` }} />
          </>
        )}
      </div>
      {session?.parentSessionId && (
        <ParentSessionLink parentId={session.parentSessionId} />
      )}
      {session?.status === "archived" && session?.completionReport && (
        <div className="mb-2 px-3 py-2 bg-green-50 border border-green-200 rounded text-xs text-green-800">
          <span className="font-medium">Completion Report: </span>{session.completionReport}
        </div>
      )}
      {session ? (
        <div className="flex items-center gap-1.5 mb-2 shrink-0 text-xs sm:text-sm text-gray-500 min-w-0">
          <IconText icon={<FolderOpen className="w-3.5 h-3.5" />} className="text-xs sm:text-sm min-w-0 flex-1">
            <span className="truncate" title={session.projectPath}>{session.projectPath}</span>
          </IconText>
        {session.githubUrl && (
          <a
            href={session.githubUrl}
            target="_blank"
            rel="noopener noreferrer"
            className="text-gray-400 hover:text-gray-700 shrink-0 ml-0.5"
            title="Open on GitHub"
          >
            <svg className="w-3.5 h-3.5" viewBox="0 0 16 16" fill="currentColor"><path d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27.68 0 1.36.09 2 .27 1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.013 8.013 0 0016 8c0-4.42-3.58-8-8-8z"/></svg>
          </a>
        )}
        <button
          onClick={() => {
            setClaudeMDOpen(true);
            if (claudeMDFiles === null && !claudeMDLoading) {
              setClaudeMDLoading(true);
              api.getClaudeMD(session.id).then((res) => {
                setClaudeMDFiles(res.files);
              }).catch(() => {
                setClaudeMDFiles([{ path: "CLAUDE.md", content: "CLAUDE.md not found" }]);
              }).finally(() => {
                setClaudeMDLoading(false);
              });
            }
          }}
          className="text-gray-400 hover:text-purple-600 shrink-0 ml-0.5"
          title="Show CLAUDE.md"
        >
          <Sparkles className="w-3.5 h-3.5" />
        </button>
        <button
          onClick={() => {
            setSettingsJSONOpen(true);
            setSettingsJSONLoading(true);
            api.getSettingsJSON(session.id).then((res) => {
              setSettingsJSONFiles(res.files);
            }).catch(() => {
              setSettingsJSONFiles([]);
            }).finally(() => {
              setSettingsJSONLoading(false);
            });
          }}
          className="text-gray-400 hover:text-blue-600 shrink-0 ml-0.5"
          title="Show settings.json"
        >
          <Settings className="w-3.5 h-3.5" />
        </button>
        </div>
      ) : (
        <div className="flex items-center gap-1.5 mb-2 shrink-0 text-xs sm:text-sm">
          <FolderOpen className="w-3.5 h-3.5 text-gray-300 shrink-0" />
          <div className="h-4 w-60 bg-gray-200 rounded animate-pulse" />
        </div>
      )}
      {session && (session.branch || (session.pullRequests && session.pullRequests.length > 0) || diffFiles.length > 0) && (
        <div className="flex flex-wrap items-center gap-2 mb-2 shrink-0">
          {session.branch && (
            <>
              <GitBranch className="w-3.5 h-3.5 text-gray-400 shrink-0" />
              <span className="font-mono text-xs text-gray-700">{session.branch}</span>
            </>
          )}
          {session.pullRequests && session.pullRequests.map((pr) => (
            <PullRequestBadge key={pr.number} number={pr.number} state={pr.state} url={pr.url} />
          ))}
          <DiffDropdown files={diffFiles} sessionId={sessionId} />
        </div>
      )}

      {session && (session.currentTask || session.goal) && (
        <GoalPanel
          currentTask={session.currentTask}
          goal={session.goal}
          goals={session.goals}
        />
      )}

      {session && session.status === "exited" && session.lastError && (
        <div className="mb-2 shrink-0">
          <AlertBanner variant="error">
            {session.lastError}
          </AlertBanner>
        </div>
      )}

      {session && connectionState !== "connected" && (
        <div className="mb-2 shrink-0">
          <ConnectionStatusIndicator state={connectionState === "paused" ? "connecting" : connectionState} />
        </div>
      )}

      {!session ? (
        <div className="flex flex-col flex-1 min-h-0 items-center justify-center">
          <div className="space-y-3 w-full max-w-2xl px-4">
            <div className="h-4 bg-gray-200 rounded animate-pulse w-3/4" />
            <div className="h-4 bg-gray-200 rounded animate-pulse w-full" />
            <div className="h-4 bg-gray-200 rounded animate-pulse w-5/6" />
            <div className="h-4 bg-gray-200 rounded animate-pulse w-2/3" />
          </div>
        </div>
      ) : (
        <div className="flex flex-col flex-1 min-h-0">
          <ChoiceCardsStream sessionId={sessionId} lines={streamLines} historyStart={historyStart}>
            {(lines) => (
          <StreamOutputView lines={lines} partialText={partialText} thinkingTokens={thinkingTokens} className="flex-1 min-h-0" sessionId={sessionId} pendingPermission={pendingPermission ?? undefined} onPermissionResponded={() => { setPendingPermission(null); }} provider={session?.provider ?? undefined} sessionActive={session?.status === "working"} toolProgress={toolProgress} hasOlderHistory={historyStart > 0} loadingOlderHistory={loadingOlder} onLoadOlderHistory={loadOlderHistory} onAnswer={async (text) => {
            if (!sessionId) return;
            await api.sendToSession(sessionId, text);
          }} />
            )}
          </ChoiceCardsStream>
          {activeTasks.length > 0 && (
            <div className="shrink-0 pt-2 px-4 sm:px-8 -mx-4 sm:-mx-8">
              <ActiveTasksPanel tasks={activeTasks} sessionId={sessionId} lines={streamLines} sessionActive={session?.status === "working"} toolProgress={toolProgress} />
            </div>
          )}
          {sessionId && <ArtifactList sessionId={sessionId} />}
          {sessionId && <ForkPanel sessionId={sessionId} />}
          {pendingPermission && sessionId ? (
            <PermissionPromptBanner
              permission={pendingPermission}
              sessionId={sessionId}
              onResponded={() => setPendingPermission(null)}
            />
          ) : pendingEscalationId && sessionId ? (
            <EscalationBanner
              escalationId={pendingEscalationId}
              message={escalationMessage}
              timedOut={escalationTimedOut}
              timeoutSeconds={escalationTimeoutSeconds}
              loginUrl={escalationLoginUrl}
              handoff={escalationHandoff}
              secretRequest={escalationSecretRequest}
              sessionId={sessionId}
              onResponded={() => { setPendingEscalationId(null); setEscalationMessage(null); setEscalationTimedOut(false); setEscalationLoginUrl(null); setEscalationHandoff(false); setEscalationSecretRequest(null); }}
            />
          ) : sendForm}
        </div>
      )}

      {/* CLAUDE.md Modal */}
      <Modal
        open={claudeMDOpen}
        onClose={() => setClaudeMDOpen(false)}
        title={
          <span className="flex items-center gap-2">
            <Sparkles className="w-4 h-4 text-purple-500" />
            CLAUDE.md
            <span className="flex items-center gap-0.5 ml-2">
              <button
                onClick={(e) => { e.stopPropagation(); setClaudeMDViewMode("preview"); }}
                className={`p-1 rounded ${claudeMDViewMode === "preview" ? "bg-purple-100 text-purple-700" : "text-gray-400 hover:text-gray-700"}`}
                title="Preview"
              >
                <Eye className="w-3.5 h-3.5" />
              </button>
              <button
                onClick={(e) => { e.stopPropagation(); setClaudeMDViewMode("source"); }}
                className={`p-1 rounded ${claudeMDViewMode === "source" ? "bg-purple-100 text-purple-700" : "text-gray-400 hover:text-gray-700"}`}
                title="Source"
              >
                <Code className="w-3.5 h-3.5" />
              </button>
            </span>
          </span>
        }
      >
        {claudeMDLoading ? (
          <div className="text-gray-400 text-sm">Loading...</div>
        ) : claudeMDFiles && claudeMDFiles.length > 0 ? (
          <FileCodeViewer
            files={claudeMDFiles.map((f) => ({ name: f.path, content: f.content }))}
            defaultExpanded
            lineClickable={claudeMDViewMode === "source"}
            renderContent={claudeMDViewMode === "preview" ? (content) => (
              <div className="prose prose-sm max-w-none">
                <Markdown remarkPlugins={[remarkGfm]}>{content}</Markdown>
              </div>
            ) : undefined}
          />
        ) : (
          <div className="text-gray-400 text-sm">No content</div>
        )}
      </Modal>

      {/* settings.json Modal */}
      <Modal
        open={settingsJSONOpen}
        onClose={() => setSettingsJSONOpen(false)}
        title={
          <span className="flex items-center gap-2">
            <Settings className="w-4 h-4 text-blue-500" />
            settings.json
          </span>
        }
      >
        {settingsJSONLoading ? (
          <div className="text-gray-400 text-sm">Loading...</div>
        ) : (
          <FileCodeViewer
            files={settingsJSONFiles}
            formatContent={(content) => {
              try {
                return JSON.stringify(JSON.parse(content), null, 2);
              } catch {
                return content;
              }
            }}
            emptyMessage="No settings files found"
          />
        )}
      </Modal>

      {/* Template Modal */}
      <Modal open={showTemplateMenu} onClose={() => setShowTemplateMenu(false)} title="Templates">
        {(() => {
          const grouped = promptTemplates.reduce<Record<string, typeof promptTemplates>>((acc, t) => {
            const key = t.category ?? "";
            if (!acc[key]) acc[key] = [];
            acc[key].push(t);
            return acc;
          }, {});
          const categories = Object.keys(grouped).sort((a, b) => {
            if (a === "") return 1;
            if (b === "") return -1;
            return a.localeCompare(b);
          });
          return (
            <div className="flex flex-col gap-1">
              {categories.map((cat) => (
                <div key={cat}>
                  {cat !== "" && (
                    <div className="px-1 pt-3 pb-1 text-xs font-medium text-gray-400 uppercase tracking-wide">
                      {cat}
                    </div>
                  )}
                  {grouped[cat].map((t, i) => (
                    <button
                      key={i}
                      type="button"
                      className="w-full text-left px-3 py-2.5 text-sm text-gray-700 hover:bg-gray-50 rounded-lg transition-colors"
                      title={t.prompt}
                      onClick={() => {
                        setMessage(t.prompt);
                        setShowTemplateMenu(false);
                      }}
                    >
                      {t.name}
                    </button>
                  ))}
                </div>
              ))}
            </div>
          );
        })()}
      </Modal>

      {/* Fork Modal */}
      <Modal open={showForkModal} onClose={() => setShowForkModal(false)} title="セッションをフォーク">
        <form
          onSubmit={async (e) => {
            e.preventDefault();
            if (forkLoading || !session) return;
            if (!forkMessage.trim()) return;
            setForkLoading(true);
            try {
              const newSession = await api.forkSession(session.id, forkMessage.trim(), forkPreserveContext);
              setShowForkModal(false);
              sessionNavigate(newSession.id);
            } catch {
              alert("フォークに失敗しました");
            } finally {
              setForkLoading(false);
            }
          }}
          className="space-y-3"
        >
          <label className="flex items-center gap-2 text-sm text-gray-700">
            <input
              type="checkbox"
              checked={forkPreserveContext}
              onChange={(e) => setForkPreserveContext(e.target.checked)}
              className="rounded border-gray-300"
            />
            コンテキストを維持する
          </label>
          <div className="flex flex-wrap gap-1.5">
            {[
              "別のアプローチを試す",
              "質問・相談する",
              "レビューする",
            ].map((template) => (
              <button
                key={template}
                type="button"
                onClick={() => setForkMessage(template)}
                className="px-2.5 py-1 text-xs text-blue-700 bg-blue-50 hover:bg-blue-100 border border-blue-200 rounded-full"
              >
                {template}
              </button>
            ))}
          </div>
          <textarea
            value={forkMessage}
            onChange={(e) => setForkMessage(e.target.value)}
            placeholder="新しい方向性を入力してください（必須）"
            className="w-full border border-gray-200 rounded-lg px-3 py-2 text-sm resize-none focus:outline-none focus:ring-1 focus:ring-blue-400"
            rows={3}
            autoFocus
            required
          />
          <div className="flex justify-end gap-2">
            <button
              type="button"
              onClick={() => setShowForkModal(false)}
              className="px-3 py-1.5 text-sm text-gray-600 hover:bg-gray-100 rounded-lg"
            >
              キャンセル
            </button>
            <button
              type="submit"
              disabled={forkLoading || !forkMessage.trim()}
              className="px-3 py-1.5 text-sm text-white bg-blue-600 hover:bg-blue-700 rounded-lg disabled:opacity-50"
            >
              {forkLoading ? "フォーク中..." : "フォーク"}
            </button>
          </div>
        </form>
      </Modal>

    </div>
  );
}

function formatTimeout(seconds: number): string {
  if (seconds >= 60) {
    const min = Math.floor(seconds / 60);
    return `${min}分`;
  }
  return `${seconds}秒`;
}

export function EscalationBanner({ escalationId, message, timedOut, timeoutSeconds, loginUrl, handoff, secretRequest, sessionId, onResponded }: {
  escalationId: string;
  message: string | null;
  timedOut: boolean;
  timeoutSeconds: number;
  loginUrl?: string | null;
  handoff?: boolean;
  secretRequest?: SecretRequestInfo | null;
  sessionId: string;
  onResponded: () => void;
}) {
  const [response, setResponse] = useState("");
  const loginHost = loginUrl ? loginUrlHost(loginUrl) : null;
  const [sending, setSending] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const messageIsLong = message != null && message.split("\n").length > 6;

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!response.trim() || sending) return;
    setSending(true);
    try {
      await api.respondEscalation(sessionId, escalationId, response.trim());
      setResponse("");
      onResponded();
    } catch {
      // ignore
    } finally {
      setSending(false);
    }
  };

  // Cancels a login / handoff / secret request. With a message, the response
  // is "<cancelled>:<message>" so the agent receives what the user wrote.
  const cancelRequest = async (cancelled: string, msg?: string): Promise<boolean> => {
    if (sending) return false;
    setSending(true);
    try {
      const trimmed = msg?.trim();
      await api.respondEscalation(sessionId, escalationId, trimmed ? `${cancelled}:${trimmed}` : cancelled);
      onResponded();
      return true;
    } catch {
      return false;
    } finally {
      setSending(false);
    }
  };

  return (
    <div className="shrink-0 sticky bottom-0 bg-white pt-2 pb-4 px-4 sm:px-8 -mx-4 sm:-mx-8 border-t border-gray-100">
      <div className="border border-red-300 rounded-lg bg-red-50 p-3 space-y-2">
        <div className="flex items-center gap-2">
          <AlertTriangle className="w-4 h-4 text-red-500 shrink-0" />
          <span className="font-medium text-sm text-red-800">{secretRequest ? "シークレット入力依頼" : loginUrl ? "ログイン依頼" : handoff ? "ブラウザ引き継ぎ依頼" : "Escalation"}</span>
          {timeoutSeconds && !timedOut && (
            <span className="text-xs text-gray-500">
              (タイムアウト: {formatTimeout(timeoutSeconds)})
            </span>
          )}
        </div>
        {message && (
          <div>
            <div className="relative">
              <div className={`text-sm text-gray-800 prose prose-sm max-w-none bg-white border border-gray-200 rounded px-2 py-1.5 ${!expanded && messageIsLong ? "max-h-24 overflow-hidden" : "max-h-80 overflow-y-auto"}`}>
                <Markdown remarkPlugins={[remarkGfm]}>{message}</Markdown>
              </div>
              {messageIsLong && !expanded && (
                <div className="absolute bottom-0 left-0 right-0 h-8 bg-gradient-to-t from-white to-transparent rounded-b pointer-events-none" />
              )}
            </div>
            {messageIsLong && (
              <button
                onClick={() => setExpanded(!expanded)}
                className="text-xs text-red-700 hover:text-red-900 hover:underline mt-1.5 relative z-10"
              >
                {expanded ? "折りたたむ" : "すべて表示"}
              </button>
            )}
          </div>
        )}
        {timedOut ? (
          <div className="text-xs text-amber-700">タイムアウト - エージェントは自動続行しました</div>
        ) : secretRequest ? (
          <div className="space-y-2" data-testid="secret-request-banner">
            <div className="flex flex-wrap items-center gap-2">
              <Link
                to={secretRequestPath(escalationId, sessionId)}
                className="px-4 py-1.5 text-sm bg-red-600 text-white rounded-md hover:bg-red-700 transition-colors"
              >
                入力画面を開く（<span className="font-mono">{secretRequest.name}</span>）
              </Link>
              <button
                onClick={() => cancelRequest(SECRET_RESPONSE_CANCELLED)}
                disabled={sending}
                className="px-3 py-1.5 text-sm border border-gray-300 rounded-md bg-white text-gray-700 hover:bg-gray-100 disabled:opacity-50"
              >
                キャンセル
              </button>
            </div>
            <CancelWithMessageForm
              sending={sending}
              onSubmit={(msg) => cancelRequest(SECRET_RESPONSE_CANCELLED, msg)}
              note="シークレットの値はここに入力しないでください（エージェントに渡ります）"
            />
          </div>
        ) : loginUrl ? (
          <div className="space-y-2">
            <div className="flex flex-wrap items-center gap-2">
              {loginHost ? (
                <Link
                  to={loginRequestPath(loginUrl, escalationId, sessionId)}
                  className="px-4 py-1.5 text-sm bg-red-600 text-white rounded-md hover:bg-red-700 transition-colors"
                >
                  リモートブラウザでログイン（{loginHost}）
                </Link>
              ) : (
                <span className="text-xs text-red-700">URL が不正なため開けません</span>
              )}
              <button
                onClick={() => cancelRequest("login_cancelled")}
                disabled={sending}
                className="px-3 py-1.5 text-sm border border-gray-300 rounded-md bg-white text-gray-700 hover:bg-gray-100 disabled:opacity-50"
              >
                キャンセル
              </button>
            </div>
            <CancelWithMessageForm sending={sending} onSubmit={(msg) => cancelRequest("login_cancelled", msg)} />
          </div>
        ) : handoff ? (
          <div className="space-y-2">
            <div className="flex flex-wrap items-center gap-2">
              <Link
                to={handoffRequestPath(escalationId, sessionId)}
                className="px-4 py-1.5 text-sm bg-red-600 text-white rounded-md hover:bg-red-700 transition-colors"
              >
                ブラウザを開いて引き継ぐ
              </Link>
              <button
                onClick={() => cancelRequest("handoff_cancelled")}
                disabled={sending}
                className="px-3 py-1.5 text-sm border border-gray-300 rounded-md bg-white text-gray-700 hover:bg-gray-100 disabled:opacity-50"
              >
                キャンセル
              </button>
            </div>
            <CancelWithMessageForm sending={sending} onSubmit={(msg) => cancelRequest("handoff_cancelled", msg)} />
          </div>
        ) : (
          <form onSubmit={handleSubmit} className="flex gap-2">
            <input
              type="text"
              value={response}
              onChange={(e) => setResponse(e.target.value)}
              placeholder="応答を入力..."
              className="flex-1 border border-gray-300 rounded-md px-3 py-1.5 text-sm focus:outline-none focus:ring-2 focus:ring-red-300 focus:border-red-300"
              disabled={sending}
              autoFocus
            />
            <button
              type="submit"
              disabled={sending || !response.trim()}
              className="px-4 py-1.5 text-sm bg-red-600 text-white rounded-md hover:bg-red-700 disabled:opacity-50 transition-colors"
            >
              {sending ? "..." : "応答"}
            </button>
          </form>
        )}
      </div>
    </div>
  );
}

// CancelWithMessageForm lets the user cancel a pending request while leaving a
// message for the agent (e.g. "ログインできないので別の方法で").
function CancelWithMessageForm({ sending, onSubmit, note }: {
  sending: boolean;
  onSubmit: (message: string) => Promise<boolean>;
  note?: string;
}) {
  const [text, setText] = useState("");
  return (
    <form
      onSubmit={async (e) => {
        e.preventDefault();
        if (!text.trim() || sending) return;
        if (await onSubmit(text)) setText("");
      }}
      className="space-y-1"
      data-testid="cancel-with-message"
    >
      <div className="flex gap-2">
        <input
          type="text"
          value={text}
          onChange={(e) => setText(e.target.value)}
          placeholder="メッセージを添えてキャンセル..."
          autoComplete="off"
          className="flex-1 min-w-0 border border-gray-300 rounded-md px-3 py-1.5 text-sm bg-white focus:outline-none focus:ring-2 focus:ring-red-300 focus:border-red-300"
          disabled={sending}
        />
        <button
          type="submit"
          disabled={sending || !text.trim()}
          className="shrink-0 px-3 py-1.5 text-sm border border-red-300 rounded-md bg-white text-red-700 hover:bg-red-100 disabled:opacity-50 transition-colors"
        >
          送信してキャンセル
        </button>
      </div>
      {note && <div className="text-xs text-red-700">{note}</div>}
    </form>
  );
}

export function PermissionPromptBanner({ permission, sessionId, onResponded }: {
  permission: { id: string; toolName: string; input: unknown; timedOut?: boolean; timeoutSeconds?: number };
  sessionId: string;
  onResponded: () => void;
}) {
  const [sending, setSending] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const inp = permission.input as Record<string, unknown> | undefined;
  const planText = typeof inp?.plan === "string" ? inp.plan : null;
  const planIsLong = planText != null && planText.split("\n").length > 6;

  // Build tool-specific title suffix and content (matching PermissionPromptCallView)
  const toolName = permission.toolName;
  const titleSuffix = (() => {
    if (toolName === "Bash" && inp?.description) {
      return String(inp.description);
    }
    if ((toolName === "Edit" || toolName === "Write") && inp?.file_path) {
      return String(inp.file_path);
    }
    if (inp?.description) {
      return String(inp.description);
    }
    return "";
  })();
  const bashCommand = toolName === "Bash" && inp?.command ? String(inp.command) : null;

  const handleRespond = async (response: "allow" | "deny") => {
    if (sending) return;
    setSending(true);
    try {
      await api.respondPermission(sessionId, permission.id, response);
      onResponded();
    } catch {
      // ignore
    } finally {
      setSending(false);
    }
  };

  return (
    <div className="shrink-0 sticky bottom-0 bg-white pt-2 pb-4 px-4 sm:px-8 -mx-4 sm:-mx-8">
      <div className="border border-amber-300 rounded-lg bg-amber-50 p-3 space-y-2">
        <div className="flex items-center gap-2">
          <AlertTriangle className="w-4 h-4 text-amber-500 shrink-0" />
          <span className="font-medium text-sm text-amber-800">Permission Request</span>
          <span className="text-xs text-gray-500 font-mono">{permission.toolName}{titleSuffix ? `: ${titleSuffix}` : ""}</span>
        </div>
        {bashCommand && (
          // Long commands are capped so the approve/deny buttons stay on screen
          // (this panel is sticky; a taller-than-viewport panel hid them).
          <pre className="text-xs bg-gray-900 text-gray-100 border border-gray-700 rounded px-2 py-1.5 overflow-x-auto whitespace-pre-wrap max-h-[40vh] overflow-y-auto">
            {bashCommand}
          </pre>
        )}
        {planText && (
          <div>
            <div className="relative">
              <pre className={`text-xs text-gray-600 bg-white border border-gray-200 rounded px-2 py-1.5 overflow-x-auto whitespace-pre-wrap ${!expanded && planIsLong ? "max-h-24 overflow-hidden" : "max-h-80 overflow-y-auto"}`}>
                {planText}
              </pre>
              {planIsLong && !expanded && (
                <div className="absolute bottom-0 left-0 right-0 h-8 bg-gradient-to-t from-white to-transparent rounded-b pointer-events-none" />
              )}
            </div>
            {planIsLong && (
              <button
                onClick={() => setExpanded(!expanded)}
                className="text-xs text-amber-700 hover:text-amber-900 hover:underline mt-1.5 relative z-10"
              >
                {expanded ? "折りたたむ" : "すべて表示"}
              </button>
            )}
          </div>
        )}
        {permission.timedOut ? (
          <div className="text-xs text-amber-700">タイムアウト - 自動承認しました</div>
        ) : (
          <div className="flex gap-2">
            <button
              onClick={() => handleRespond("allow")}
              disabled={sending}
              className="px-4 py-1.5 text-sm bg-green-600 text-white rounded-md hover:bg-green-700 disabled:opacity-50 transition-colors"
            >
              {sending ? "..." : "承認"}
            </button>
            <button
              onClick={() => handleRespond("deny")}
              disabled={sending}
              className="px-4 py-1.5 text-sm border border-gray-300 text-gray-700 rounded-md hover:bg-gray-100 disabled:opacity-50 transition-colors"
            >
              {sending ? "..." : "拒否"}
            </button>
          </div>
        )}
      </div>
    </div>
  );
}
