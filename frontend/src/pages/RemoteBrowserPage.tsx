import { useCallback, useEffect, useRef, useState } from "react";
import { Link, useLocation } from "react-router-dom";
import {
  ArrowLeft,
  ArrowRight,
  Check,
  Keyboard,
  KeyRound,
  Loader2,
  Monitor,
  Play,
  RotateCw,
  Smartphone,
  X,
  ZoomOut,
} from "lucide-react";
import { api } from "../api/client";
import {
  containRect,
  IDENTITY_ZOOM,
  initialViewportMode,
  isSecureInput,
  isZoomed,
  mapClientToPage,
  mobileViewportHeight,
  panZoom,
  pinchZoom,
  zoomAt,
  zoomedRect,
  type Point,
  type ZoomState,
  normalizeUrl,
  parseFocusMessage,
  parseHandoffRequestParams,
  parseLoginRequestParams,
  remoteBrowserWsPath,
  screenDeltaToPage,
  sinkInputType,
  VIEWPORT_STORAGE_KEY,
  type ViewportMode,
} from "../lib/remoteBrowser";

interface RemoteBrowserStatus {
  running: boolean;
  userTabReady?: boolean;
}

interface FrameMeta {
  deviceWidth: number;
  deviceHeight: number;
}

type ConnState = "connecting" | "connected" | "disconnected";

const TAP_SLOP_PX = 10;
const TAP_MAX_MS = 400;
const SCROLL_INTERVAL_MS = 30;
/** ctrl+wheel (trackpad pinch) zoom speed per wheel delta unit. */
const WHEEL_ZOOM_SPEED = 0.01;

async function fetchStatus(): Promise<RemoteBrowserStatus> {
  const res = await fetch("/api/remote-browser/status");
  if (!res.ok) throw new Error(`status ${res.status}`);
  return res.json();
}

type LoginState = "loading" | "pending" | "gone" | "completed" | "cancelled";

function loadViewportMode(): ViewportMode {
  let saved: string | null = null;
  try {
    saved = localStorage.getItem(VIEWPORT_STORAGE_KEY);
  } catch {
    /* storage unavailable */
  }
  return initialViewportMode(saved, window.innerWidth);
}

function saveViewportMode(mode: ViewportMode) {
  try {
    localStorage.setItem(VIEWPORT_STORAGE_KEY, mode);
  } catch {
    /* storage unavailable */
  }
}

export function RemoteBrowserPage() {
  const location = useLocation();
  const loginReq = parseLoginRequestParams(location.search);
  const loginUrlParamGiven = new URLSearchParams(location.search).has("url");
  const [loginState, setLoginState] = useState<LoginState>("loading");
  const [loginReason, setLoginReason] = useState<string | null>(null);
  const [loginBusy, setLoginBusy] = useState(false);
  const [loginError, setLoginError] = useState<string | null>(null);
  const loginNavigatedRef = useRef(false);
  // Browser handoff: the user operates the agent's own tab.
  const handoffReq = parseHandoffRequestParams(location.search);
  const handoffId = handoffReq?.escalationId ?? null;
  const handoffSessionId = handoffReq?.sessionId ?? null;
  const [handoffState, setHandoffState] = useState<LoginState>("loading");
  const [handoffMessage, setHandoffMessage] = useState<string | null>(null);
  const [handoffBusy, setHandoffBusy] = useState(false);
  const [handoffError, setHandoffError] = useState<string | null>(null);
  const [running, setRunning] = useState<boolean | null>(null);
  const [starting, setStarting] = useState(false);
  const [startError, setStartError] = useState<string | null>(null);
  const [conn, setConn] = useState<ConnState>("connecting");
  const [frameSrc, setFrameSrc] = useState<string | null>(null);
  const [urlInput, setUrlInput] = useState("");
  const [keyboardOpen, setKeyboardOpen] = useState(false);
  // Password mode: detected from the page's focused field and/or toggled manually.
  const [detectedSecure, setDetectedSecure] = useState(false);
  const [manualSecure, setManualSecure] = useState(false);
  const secure = isSecureInput(manualSecure, detectedSecure);

  const wsRef = useRef<WebSocket | null>(null);
  const metaRef = useRef<FrameMeta | null>(null);
  const imgRef = useRef<HTMLImageElement | null>(null);
  const kbRef = useRef<HTMLInputElement | null>(null);
  const urlFocusedRef = useRef(false);
  const composingRef = useRef(false);

  const send = useCallback((msg: Record<string, unknown>) => {
    const ws = wsRef.current;
    if (ws && ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify(msg));
  }, []);

  // Viewport (PC / mobile) of the remote tab. Sent on every connect; the
  // server ignores it when the tab is already in that mode.
  const [viewportMode, setViewportMode] = useState<ViewportMode>(loadViewportMode);
  const viewportModeRef = useRef(viewportMode);
  const frameAreaRef = useRef<HTMLDivElement | null>(null);

  // Client-side zoom of the displayed frame (the remote viewport is unchanged).
  const [zoom, setZoomState] = useState<ZoomState>(IDENTITY_ZOOM);
  const zoomRef = useRef<ZoomState>(IDENTITY_ZOOM);
  const setZoom = useCallback((z: ZoomState) => {
    zoomRef.current = z;
    setZoomState(z);
  }, []);
  const resetZoom = useCallback(() => setZoom(IDENTITY_ZOOM), [setZoom]);

  const sendViewport = useCallback(
    (mode: ViewportMode) => {
      if (handoffId) return; // the agent's tab keeps its own viewport
      const r = frameAreaRef.current?.getBoundingClientRect();
      const height = mode === "mobile" && r ? mobileViewportHeight(r.width, r.height) : 0;
      send({ type: "viewport", mode, height });
    },
    [send, handoffId],
  );
  const changeViewport = (mode: ViewportMode) => {
    if (mode === viewportModeRef.current) return;
    viewportModeRef.current = mode;
    setViewportMode(mode);
    saveViewportMode(mode);
    resetZoom();
    sendViewport(mode);
  };

  // Browser-login request: look up the pending request (reason) for the bar.
  const loginEscalationId = loginReq?.escalationId;
  const loginSessionId = loginReq?.sessionId;
  useEffect(() => {
    if (!loginEscalationId || !loginSessionId) return;
    let cancelled = false;
    setLoginState("loading");
    api
      .getPendingEscalation(loginSessionId)
      .then((r) => {
        if (cancelled) return;
        if (r.escalation && r.escalation.id === loginEscalationId) {
          setLoginReason(r.escalation.message ?? null);
          setLoginState("pending");
        } else {
          setLoginState("gone");
        }
      })
      .catch(() => !cancelled && setLoginState("gone"));
    return () => {
      cancelled = true;
    };
  }, [loginEscalationId, loginSessionId]);

  // Browser handoff: look up the pending request (agent's message) for the bar.
  useEffect(() => {
    if (!handoffId || !handoffSessionId) return;
    let cancelled = false;
    setHandoffState("loading");
    api
      .getPendingEscalation(handoffSessionId)
      .then((r) => {
        if (cancelled) return;
        if (r.escalation && r.escalation.id === handoffId) {
          setHandoffMessage(r.escalation.message ?? null);
          setHandoffState("pending");
        } else {
          setHandoffState("gone");
        }
      })
      .catch(() => !cancelled && setHandoffState("gone"));
    return () => {
      cancelled = true;
    };
  }, [handoffId, handoffSessionId]);

  // Initial status
  useEffect(() => {
    let cancelled = false;
    fetchStatus()
      .then((s) => !cancelled && setRunning(s.running))
      .catch(() => !cancelled && setRunning(false));
    return () => {
      cancelled = true;
    };
  }, []);

  // WebSocket with automatic reconnect while Chrome is running
  useEffect(() => {
    if (!running) return;
    // Handoff: only attach while the request is pending (never reconnect once ended).
    if (handoffId && handoffState !== "pending") {
      setConn("disconnected");
      return;
    }
    let disposed = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let backoff = 1000;

    const connect = () => {
      setConn("connecting");
      const protocol = window.location.protocol === "https:" ? "wss:" : "ws:";
      const ws = new WebSocket(`${protocol}//${window.location.host}${remoteBrowserWsPath(handoffId)}`);
      wsRef.current = ws;
      ws.onopen = () => {
        backoff = 1000;
        setConn("connected");
        sendViewport(viewportModeRef.current);
      };
      ws.onmessage = (ev) => {
        let msg: { type?: string; data?: string; url?: string; metadata?: FrameMeta };
        try {
          msg = JSON.parse(ev.data);
        } catch {
          return;
        }
        if (msg.type === "handoff_ended") {
          // Effect cleanup closes the socket and prevents reconnecting.
          setHandoffState((s) => (s === "completed" || s === "cancelled" ? s : "gone"));
          return;
        }
        const focus = parseFocusMessage(msg);
        if (focus) {
          setDetectedSecure(focus.secure);
          return;
        }
        if (msg.type === "frame" && msg.data && msg.metadata) {
          const prev = metaRef.current;
          if (prev && (prev.deviceWidth !== msg.metadata.deviceWidth || prev.deviceHeight !== msg.metadata.deviceHeight)) {
            resetZoom();
          }
          metaRef.current = msg.metadata;
          setFrameSrc(`data:image/jpeg;base64,${msg.data}`);
        } else if (msg.type === "url" && typeof msg.url === "string") {
          if (!urlFocusedRef.current) setUrlInput(msg.url);
        }
      };
      ws.onclose = () => {
        if (disposed || wsRef.current !== ws) return;
        wsRef.current = null;
        setConn("disconnected");
        // The server may have stopped Chrome: re-check before retrying.
        fetchStatus()
          .then((s) => {
            if (disposed) return;
            if (!s.running) setRunning(false);
            else timer = setTimeout(connect, backoff);
          })
          .catch(() => {
            if (!disposed) timer = setTimeout(connect, backoff);
          });
        backoff = Math.min(backoff * 2, 10000);
      };
    };
    connect();

    return () => {
      disposed = true;
      clearTimeout(timer);
      const ws = wsRef.current;
      wsRef.current = null;
      ws?.close();
    };
  }, [running, sendViewport, resetZoom, handoffId, handoffState]);

  const start = async () => {
    setStarting(true);
    setStartError(null);
    try {
      const res = await fetch("/api/remote-browser/start", { method: "POST" });
      if (!res.ok) {
        let message = `Failed to start (${res.status})`;
        try {
          const body = await res.json();
          if (body && typeof body.error === "string") message = body.error;
        } catch {
          /* ignore */
        }
        setStartError(message);
        return;
      }
      setRunning(true);
    } catch (e) {
      setStartError(e instanceof Error ? e.message : "Failed to start");
    } finally {
      setStarting(false);
    }
  };

  // Start Chrome automatically for a pending login request.
  const autoStartedRef = useRef(false);
  useEffect(() => {
    if (loginReq && loginState === "pending" && running === false && !autoStartedRef.current) {
      autoStartedRef.current = true;
      void start();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loginReq?.escalationId, loginState, running]);

  // Navigate the user tab to the login URL exactly once (not on WS reconnects).
  useEffect(() => {
    if (loginReq && loginState === "pending" && conn === "connected" && !loginNavigatedRef.current) {
      loginNavigatedRef.current = true;
      send({ type: "navigate", url: loginReq.url });
    }
  }, [loginReq, loginState, conn, send]);

  const answerLogin = async (outcome: "completed" | "cancelled") => {
    if (!loginReq || loginBusy) return;
    setLoginBusy(true);
    setLoginError(null);
    try {
      await api.respondEscalation(
        loginReq.sessionId,
        loginReq.escalationId,
        outcome === "completed" ? "login_completed" : "login_cancelled",
      );
      setLoginState(outcome);
    } catch (e) {
      setLoginError(e instanceof Error ? e.message : "送信に失敗しました");
    } finally {
      setLoginBusy(false);
    }
  };

  const answerHandoff = async (outcome: "completed" | "cancelled") => {
    if (!handoffReq || handoffBusy) return;
    setHandoffBusy(true);
    setHandoffError(null);
    try {
      await api.respondEscalation(
        handoffReq.sessionId,
        handoffReq.escalationId,
        outcome === "completed" ? "handoff_completed" : "handoff_cancelled",
      );
      setHandoffState(outcome);
    } catch (e) {
      setHandoffError(e instanceof Error ? e.message : "送信に失敗しました");
    } finally {
      setHandoffBusy(false);
    }
  };

  // ---- gestures ----
  // One-finger gesture (tap / drag). Cancelled when a second finger goes down.
  const gesture = useRef<{
    id: number;
    startX: number;
    startY: number;
    lastX: number;
    lastY: number;
    startT: number;
    moved: boolean;
    lastSent: number;
    pendingDX: number;
    pendingDY: number;
  } | null>(null);
  // All active pointers on the frame (client coordinates).
  const pointers = useRef(new Map<number, Point>());
  // Two-finger pinch in progress: zoom, midpoint (local) and distance at its start.
  const pinch = useRef<{ start: ZoomState; mid: Point; dist: number } | null>(null);
  // Set once a pinch starts; no tap/scroll is sent until all fingers are lifted.
  const suppressRef = useRef(false);

  // Untransformed frame area (the image fills it at 1x) and the drawn content in it.
  const areaGeometry = () => {
    const area = frameAreaRef.current;
    const img = imgRef.current;
    if (!area) return null;
    const r = area.getBoundingClientRect();
    const size = { width: r.width, height: r.height };
    return {
      rect: { left: r.left, top: r.top, width: r.width, height: r.height },
      size,
      content: containRect(size, img?.naturalWidth ?? 0, img?.naturalHeight ?? 0),
    };
  };

  // Client rect of the (possibly zoomed) image. Computed from the zoom state
  // rather than getBoundingClientRect so it is not one render behind while
  // panning; both agree for a uniform translate+scale, and object-contain
  // letterboxing scales with the element, so mapClientToPage stays valid.
  const geometry = () => {
    const img = imgRef.current;
    const meta = metaRef.current;
    const area = areaGeometry();
    if (!img || !meta || !img.naturalWidth || !area) return null;
    return {
      rect: zoomedRect(area.rect, zoomRef.current),
      iw: img.naturalWidth,
      ih: img.naturalHeight,
      dw: meta.deviceWidth,
      dh: meta.deviceHeight,
    };
  };

  const flushScroll = (g: NonNullable<typeof gesture.current>, clientX: number, clientY: number) => {
    const geo = geometry();
    if (!geo) return;
    const at = mapClientToPage(clientX, clientY, geo.rect, geo.iw, geo.ih, geo.dw, geo.dh);
    if (!at) return;
    // Finger moving up scrolls the page down: invert.
    const d = screenDeltaToPage(-g.pendingDX, -g.pendingDY, geo.rect, geo.iw, geo.ih, geo.dw, geo.dh);
    g.pendingDX = 0;
    g.pendingDY = 0;
    if (d.x === 0 && d.y === 0) return;
    send({ type: "scroll", x: at.x, y: at.y, deltaX: d.x, deltaY: d.y });
  };

  // When zoomed, a drag pans the view first; only the rest scrolls the page.
  const addDrag = (g: NonNullable<typeof gesture.current>, dx: number, dy: number) => {
    const area = areaGeometry();
    if (area && isZoomed(zoomRef.current)) {
      const r = panZoom(zoomRef.current, dx, dy, area.size, area.content);
      if (r.zoom.tx !== zoomRef.current.tx || r.zoom.ty !== zoomRef.current.ty) setZoom(r.zoom);
      g.pendingDX += r.restX;
      g.pendingDY += r.restY;
    } else {
      g.pendingDX += dx;
      g.pendingDY += dy;
    }
  };

  const pinchPoints = () => {
    const area = areaGeometry();
    const [a, b] = [...pointers.current.values()];
    if (!area || !a || !b) return null;
    return {
      area,
      mid: { x: (a.x + b.x) / 2 - area.rect.left, y: (a.y + b.y) / 2 - area.rect.top },
      dist: Math.hypot(a.x - b.x, a.y - b.y),
    };
  };

  const startPinch = () => {
    const p = pinchPoints();
    pinch.current = p ? { start: zoomRef.current, mid: p.mid, dist: p.dist } : null;
  };

  const onPointerDown = (e: React.PointerEvent) => {
    e.currentTarget.setPointerCapture(e.pointerId);
    if (e.isPrimary) {
      // First finger of a new gesture: drop anything left over from a pointer
      // whose up/cancel was never delivered.
      pointers.current.clear();
      pinch.current = null;
      suppressRef.current = false;
      gesture.current = null;
    }
    pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (pointers.current.size >= 2) {
      // Second finger: cancel the one-finger gesture (no tap) and pinch instead.
      gesture.current = null;
      suppressRef.current = true;
      startPinch();
      return;
    }
    if (gesture.current || suppressRef.current) return;
    gesture.current = {
      id: e.pointerId,
      startX: e.clientX,
      startY: e.clientY,
      lastX: e.clientX,
      lastY: e.clientY,
      startT: Date.now(),
      moved: false,
      lastSent: 0,
      pendingDX: 0,
      pendingDY: 0,
    };
  };

  const onPointerMove = (e: React.PointerEvent) => {
    if (pointers.current.has(e.pointerId)) pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (pinch.current) {
      const p = pinchPoints();
      if (p) {
        const pc = pinch.current;
        setZoom(pinchZoom(pc.start, pc.mid, pc.dist, p.mid, p.dist, p.area.size, p.area.content));
      }
      return;
    }
    const g = gesture.current;
    if (!g || g.id !== e.pointerId) return;
    if (!g.moved && Math.hypot(e.clientX - g.startX, e.clientY - g.startY) > TAP_SLOP_PX) g.moved = true;
    if (!g.moved) return;
    addDrag(g, e.clientX - g.lastX, e.clientY - g.lastY);
    g.lastX = e.clientX;
    g.lastY = e.clientY;
    const now = Date.now();
    if (now - g.lastSent >= SCROLL_INTERVAL_MS) {
      g.lastSent = now;
      flushScroll(g, e.clientX, e.clientY);
    }
  };

  const releasePointer = (id: number) => {
    if (!pointers.current.delete(id)) return;
    if (pinch.current) {
      if (pointers.current.size >= 2) startPinch();
      else pinch.current = null;
    }
    if (pointers.current.size === 0) suppressRef.current = false;
  };

  const onPointerUp = (e: React.PointerEvent) => {
    releasePointer(e.pointerId);
    const g = gesture.current;
    if (!g || g.id !== e.pointerId) return;
    gesture.current = null;
    if (g.moved) {
      addDrag(g, e.clientX - g.lastX, e.clientY - g.lastY);
      flushScroll(g, e.clientX, e.clientY);
      return;
    }
    if (Date.now() - g.startT > TAP_MAX_MS * 3) return;
    const geo = geometry();
    if (!geo) return;
    const at = mapClientToPage(e.clientX, e.clientY, geo.rect, geo.iw, geo.ih, geo.dw, geo.dh);
    if (at) send({ type: "tap", x: at.x, y: at.y });
  };

  const onPointerCancel = (e: React.PointerEvent) => {
    releasePointer(e.pointerId);
    if (gesture.current?.id === e.pointerId) gesture.current = null;
  };

  // Wheel: plain wheel scrolls the remote page; ctrl+wheel (trackpad pinch)
  // zooms the frame. Attached natively because React wheel listeners are
  // passive and could not stop the browser's own page zoom.
  const onWheelRef = useRef<(e: WheelEvent) => void>(() => {});
  onWheelRef.current = (e: WheelEvent) => {
    if (e.ctrlKey) {
      e.preventDefault();
      const area = areaGeometry();
      if (!area || !imgRef.current) return;
      const anchor = { x: e.clientX - area.rect.left, y: e.clientY - area.rect.top };
      const z = zoomRef.current;
      setZoom(zoomAt(z, anchor, z.scale * Math.exp(-e.deltaY * WHEEL_ZOOM_SPEED), area.size, area.content));
      return;
    }
    if (e.target !== imgRef.current) return;
    const geo = geometry();
    if (!geo) return;
    const at = mapClientToPage(e.clientX, e.clientY, geo.rect, geo.iw, geo.ih, geo.dw, geo.dh);
    if (at) send({ type: "scroll", x: at.x, y: at.y, deltaX: e.deltaX, deltaY: e.deltaY });
  };
  useEffect(() => {
    const el = frameAreaRef.current;
    if (!el) return;
    const handler = (e: WheelEvent) => onWheelRef.current(e);
    el.addEventListener("wheel", handler, { passive: false });
    return () => el.removeEventListener("wheel", handler);
  }, [running]);

  // ---- keyboard ----
  const sendKey = (key: string, code: string, keyCode: number, text?: string) =>
    send({ type: "key", action: "press", key, code, keyCode, ...(text ? { text } : {}) });

  const specialKeys: Record<string, [string, number]> = {
    Enter: ["Enter", 13],
    Backspace: ["Backspace", 8],
    Tab: ["Tab", 9],
    Escape: ["Escape", 27],
    ArrowUp: ["ArrowUp", 38],
    ArrowDown: ["ArrowDown", 40],
    ArrowLeft: ["ArrowLeft", 37],
    ArrowRight: ["ArrowRight", 39],
  };

  // Forward typed text, then clear the field so nothing lingers in the DOM.
  const flushKeyboardText = (el: HTMLInputElement) => {
    const text = el.value;
    el.value = "";
    if (text) send({ type: "text", text });
  };

  const onKbKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.nativeEvent.isComposing || e.keyCode === 229) return;
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    const k = specialKeys[e.key];
    if (!k) return;
    e.preventDefault();
    sendKey(k[0], e.code || k[0], k[1]);
  };

  // Virtual keyboards (Android) may not emit usable keydown for these.
  useEffect(() => {
    const el = kbRef.current;
    if (!el) return;
    const onBeforeInput = (ev: InputEvent) => {
      if (ev.inputType === "deleteContentBackward" && el.value === "") {
        ev.preventDefault();
        sendKey("Backspace", "Backspace", 8);
      } else if (ev.inputType === "insertLineBreak" || ev.inputType === "insertParagraph") {
        ev.preventDefault();
        sendKey("Enter", "Enter", 13);
      }
    };
    el.addEventListener("beforeinput", onBeforeInput);
    return () => el.removeEventListener("beforeinput", onBeforeInput);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [running]);

  const toggleKeyboard = () => {
    const el = kbRef.current;
    if (!el) return;
    if (document.activeElement === el) el.blur();
    else el.focus(); // must happen inside the click handler for iOS
  };

  // The sink's type is switched by React on commit. iOS keeps the old keyboard
  // mode while the same element stays focused, so re-focus synchronously
  // (blur -> focus in one task) to make it pick up the new type. Focus is never
  // released across a task boundary, so the keyboard should stay up; this can
  // not be verified without a real iOS device.
  useEffect(() => {
    const el = kbRef.current;
    if (el && document.activeElement === el) {
      el.blur();
      el.focus();
    }
  }, [secure]);

  const submitUrl = (e: React.FormEvent) => {
    e.preventDefault();
    const url = normalizeUrl(urlInput);
    if (!url) return;
    send({ type: "navigate", url });
    (document.activeElement as HTMLElement | null)?.blur();
  };

  if (running === null) {
    return (
      <div className="h-dvh flex items-center justify-center text-gray-400">
        <Loader2 className="h-6 w-6 animate-spin" />
      </div>
    );
  }

  const connColor =
    conn === "connected" ? "bg-green-500" : conn === "connecting" ? "bg-yellow-400" : "bg-red-500";
  const connLabel =
    conn === "connected" ? "Connected" : conn === "connecting" ? "Connecting..." : "Disconnected. Reconnecting...";

  return (
    <div className="h-dvh flex flex-col bg-white overflow-hidden">
      <header className="flex items-center gap-2 px-2 py-1.5 border-b border-gray-200">
        <Link to="/" className="p-1.5 text-gray-500 hover:text-gray-700 rounded-lg hover:bg-gray-100" title="Back to sessions">
          <ArrowLeft className="h-5 w-5" />
        </Link>
        <h1 className="text-sm font-semibold text-gray-800">Remote Browser</h1>
        {running && !handoffId && (
          <div
            role="group"
            aria-label="表示モード"
            className="ml-auto flex items-center rounded-lg border border-gray-300 p-0.5"
            data-testid="rb-viewport"
            data-mode={viewportMode}
          >
            {(
              [
                ["desktop", "PC", Monitor],
                ["mobile", "スマホ", Smartphone],
              ] as const
            ).map(([mode, label, Icon]) => (
              <button
                key={mode}
                type="button"
                onClick={() => changeViewport(mode)}
                aria-pressed={viewportMode === mode}
                title={`${label}表示`}
                className={`flex items-center gap-1 px-2 py-1 text-xs rounded-md ${
                  viewportMode === mode ? "bg-blue-600 text-white" : "text-gray-600 hover:bg-gray-100"
                }`}
              >
                <Icon className="h-3.5 w-3.5" />
                {label}
              </button>
            ))}
          </div>
        )}
        {running && (
          <span className="flex items-center gap-1.5 text-xs text-gray-500" data-testid="rb-conn" data-state={conn} title={connLabel}>
            <span className={`h-2 w-2 rounded-full ${connColor}`} />
            {/* Dot only on narrow screens: the header also holds the PC/mobile switch. */}
            <span className="hidden sm:inline">{connLabel}</span>
          </span>
        )}
      </header>

      {loginUrlParamGiven && !loginReq && (
        <div role="alert" className="px-3 py-2 text-sm bg-red-50 text-red-700 border-b border-red-200">
          ログイン依頼の URL が不正です（http/https のみ対応）。
        </div>
      )}
      {handoffReq && (
        <div className="px-3 py-2 border-b border-amber-300 bg-amber-50 space-y-2" data-testid="rb-handoff-bar" data-state={handoffState}>
          {handoffState === "loading" && <div className="text-xs text-gray-500">引き継ぎ依頼を確認中...</div>}
          {handoffState === "gone" && (
            <div className="text-sm text-gray-700">この引き継ぎ依頼は既に終了しています</div>
          )}
          {handoffState === "pending" && (
            <>
              <div className="text-sm text-gray-800 break-words">
                {handoffMessage && <div className="font-medium">{handoffMessage}</div>}
                <div className="text-xs text-gray-500">エージェントが操作中のタブです。続きを操作して、終わったら「完了」を押してください</div>
              </div>
              <div className="flex gap-2">
                <button
                  onClick={() => answerHandoff("completed")}
                  disabled={handoffBusy}
                  className="flex-1 flex items-center justify-center gap-1 px-3 py-2 text-sm rounded-lg bg-green-600 text-white hover:bg-green-700 disabled:opacity-50"
                >
                  <Check className="h-4 w-4" />
                  完了
                </button>
                <button
                  onClick={() => answerHandoff("cancelled")}
                  disabled={handoffBusy}
                  className="flex items-center justify-center gap-1 px-3 py-2 text-sm rounded-lg border border-gray-300 text-gray-700 bg-white hover:bg-gray-100 disabled:opacity-50"
                >
                  <X className="h-4 w-4" />
                  キャンセル
                </button>
              </div>
              {handoffError && <p role="alert" className="text-xs text-red-600">{handoffError}</p>}
            </>
          )}
          {(handoffState === "completed" || handoffState === "cancelled") && (
            <div className="text-sm text-gray-800">
              {handoffState === "completed" ? "完了を送信しました。エージェントが作業を再開します。" : "キャンセルしました。"}
            </div>
          )}
          {(handoffState === "gone" || handoffState === "completed" || handoffState === "cancelled") && (
            <Link to={`/sessions/${handoffReq.sessionId}`} className="inline-block text-sm text-blue-600 underline">
              セッションに戻る
            </Link>
          )}
        </div>
      )}
      {loginReq && (
        <div className="px-3 py-2 border-b border-amber-300 bg-amber-50 space-y-2" data-testid="rb-login-bar" data-state={loginState}>
          {loginState === "loading" && <div className="text-xs text-gray-500">ログイン依頼を確認中...</div>}
          {loginState === "gone" && (
            <div className="text-sm text-gray-700">このログイン依頼は既に終了しています（応答済みまたはタイムアウト）。</div>
          )}
          {loginState === "pending" && (
            <>
              <div className="text-sm text-gray-800 break-words">
                {loginReason && <div className="font-medium">{loginReason}</div>}
                <div className="text-xs text-gray-600">
                  移動先: <span className="font-mono font-semibold" data-testid="rb-login-host">{loginReq.host}</span>
                </div>
                <div className="text-xs text-gray-500">パスワード等は、下の画面上でご自身で入力してください。</div>
              </div>
              <div className="flex gap-2">
                <button
                  onClick={() => answerLogin("completed")}
                  disabled={loginBusy}
                  className="flex-1 flex items-center justify-center gap-1 px-3 py-2 text-sm rounded-lg bg-green-600 text-white hover:bg-green-700 disabled:opacity-50"
                >
                  <Check className="h-4 w-4" />
                  ログイン完了
                </button>
                <button
                  onClick={() => answerLogin("cancelled")}
                  disabled={loginBusy}
                  className="flex items-center justify-center gap-1 px-3 py-2 text-sm rounded-lg border border-gray-300 text-gray-700 bg-white hover:bg-gray-100 disabled:opacity-50"
                >
                  <X className="h-4 w-4" />
                  キャンセル
                </button>
              </div>
              {loginError && <p role="alert" className="text-xs text-red-600">{loginError}</p>}
            </>
          )}
          {(loginState === "completed" || loginState === "cancelled") && (
            <div className="text-sm text-gray-800">
              {loginState === "completed" ? "完了を送信しました。エージェントが作業を再開します。" : "キャンセルしました。"}
            </div>
          )}
          {(loginState === "gone" || loginState === "completed" || loginState === "cancelled") && (
            <Link to={`/sessions/${loginReq.sessionId}`} className="inline-block text-sm text-blue-600 underline">
              セッションに戻る
            </Link>
          )}
        </div>
      )}

      {!running ? (
        <div className="flex-1 flex flex-col items-center justify-center gap-4 p-6 text-center">
          <p className="text-sm text-gray-600">Remote browser is not running.</p>
          <button
            onClick={start}
            disabled={starting}
            className="flex items-center gap-2 px-4 py-2 rounded-lg bg-blue-600 text-white text-sm hover:bg-blue-700 disabled:opacity-50"
          >
            {starting ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}
            Start
          </button>
          {startError && (
            <p role="alert" className="text-sm text-red-600 max-w-sm break-words">
              {startError}
            </p>
          )}
        </div>
      ) : (
        <>
          <form onSubmit={submitUrl} className="flex gap-2 px-2 py-1.5 border-b border-gray-200">
            <input
              type="text"
              inputMode="url"
              autoCapitalize="off"
              autoCorrect="off"
              spellCheck={false}
              value={urlInput}
              onChange={(e) => setUrlInput(e.target.value)}
              onFocus={(e) => {
                urlFocusedRef.current = true;
                e.currentTarget.select();
              }}
              onBlur={() => {
                urlFocusedRef.current = false;
              }}
              placeholder="URL"
              aria-label="URL"
              className="flex-1 min-w-0 px-3 py-1.5 text-base border border-gray-300 rounded-lg focus:outline-none focus:ring-2 focus:ring-blue-500"
            />
            <button type="submit" className="px-3 text-sm rounded-lg bg-blue-600 text-white hover:bg-blue-700">
              Go
            </button>
          </form>

          <div ref={frameAreaRef} className="relative flex-1 min-h-0 bg-gray-100 overflow-hidden" data-testid="rb-frame-area">
            {frameSrc ? (
              <img
                ref={imgRef}
                src={frameSrc}
                alt="Remote browser"
                draggable={false}
                onMouseDown={(e) => e.preventDefault() /* keep the software keyboard open */}
                onPointerDown={onPointerDown}
                onPointerMove={onPointerMove}
                onPointerUp={onPointerUp}
                onPointerCancel={onPointerCancel}
                onLostPointerCapture={onPointerCancel}
                onContextMenu={(e) => e.preventDefault()}
                className="absolute inset-0 w-full h-full object-contain select-none"
                data-testid="rb-frame"
                data-zoom={zoom.scale.toFixed(2)}
                style={{
                  touchAction: "none",
                  WebkitTouchCallout: "none",
                  WebkitUserSelect: "none",
                  transformOrigin: "0 0",
                  transform: isZoomed(zoom) ? `translate(${zoom.tx}px, ${zoom.ty}px) scale(${zoom.scale})` : undefined,
                }}
              />
            ) : (
              <div className="absolute inset-0 flex items-center justify-center text-gray-400 text-sm">
                <Loader2 className="h-5 w-5 animate-spin mr-2" />
                {conn === "connected" ? "Waiting for frames..." : connLabel}
              </div>
            )}
            {/* Overlay (not in flow): a layout change would resize the frame and shift tap coordinates. */}
            {secure && (
              <div
                className="absolute bottom-2 left-1/2 -translate-x-1/2 flex items-center gap-1 px-2.5 py-1 text-xs text-amber-800 bg-amber-50 border border-amber-300 rounded-full shadow pointer-events-none"
                data-testid="rb-secure-indicator"
              >
                <KeyRound className="h-3.5 w-3.5" />
                パスワード入力モード
              </div>
            )}
            {isZoomed(zoom) && (
              <button
                type="button"
                onClick={resetZoom}
                onMouseDown={(e) => e.preventDefault() /* keep the software keyboard open */}
                className="absolute top-2 right-2 flex items-center gap-1 px-2 py-1 text-xs text-gray-700 bg-white/90 border border-gray-300 rounded-full shadow"
                title="ズームをリセット"
                aria-label="ズームをリセット"
                data-testid="rb-zoom-reset"
              >
                <ZoomOut className="h-3.5 w-3.5" />
                1x
              </button>
            )}
          </div>

          <div className="flex items-center justify-around px-2 py-1.5 border-t border-gray-200">
            <button
              onClick={() => send({ type: "back" })}
              className="p-2.5 text-gray-600 rounded-lg hover:bg-gray-100"
              title="Back"
              aria-label="Back"
            >
              <ArrowLeft className="h-5 w-5" />
            </button>
            <button
              onClick={() => send({ type: "reload" })}
              className="p-2.5 text-gray-600 rounded-lg hover:bg-gray-100"
              title="Reload"
              aria-label="Reload"
            >
              <RotateCw className="h-5 w-5" />
            </button>
            <button
              onClick={toggleKeyboard}
              className={`p-2.5 rounded-lg hover:bg-gray-100 ${keyboardOpen ? "text-blue-600 bg-blue-50" : "text-gray-600"}`}
              title="Keyboard"
              aria-label="Keyboard"
            >
              <Keyboard className="h-5 w-5" />
            </button>
            <button
              onClick={() => setManualSecure((v) => !v)}
              className={`p-2.5 rounded-lg hover:bg-gray-100 ${manualSecure ? "text-amber-700 bg-amber-50" : "text-gray-600"}`}
              title="パスワード入力モード"
              aria-label="パスワード入力モード"
              aria-pressed={manualSecure}
              data-testid="rb-secure-toggle"
              onMouseDown={(e) => e.preventDefault() /* keep the sink focused so the keyboard stays open */}
            >
              <KeyRound className="h-5 w-5" />
            </button>
            <button
              onClick={() => send({ type: "key", action: "press", key: "Enter", code: "Enter", keyCode: 13 })}
              className="p-2.5 text-gray-600 rounded-lg hover:bg-gray-100"
              title="Enter"
              aria-label="Enter"
            >
              <ArrowRight className="h-5 w-5" />
            </button>
          </div>

          {/* Text sink for the software keyboard. Visually hidden but focusable;
              16px font avoids iOS zoom. Content is forwarded and cleared immediately. */}
          <input
            ref={kbRef}
            type={sinkInputType(secure)}
            aria-label="Remote keyboard input"
            autoCapitalize="off"
            autoCorrect="off"
            autoComplete="off"
            spellCheck={false}
            onFocus={() => setKeyboardOpen(true)}
            onBlur={() => setKeyboardOpen(false)}
            onKeyDown={onKbKeyDown}
            onCompositionStart={() => {
              composingRef.current = true;
            }}
            onCompositionEnd={(e) => {
              composingRef.current = false;
              flushKeyboardText(e.currentTarget);
            }}
            onInput={(e) => {
              if (composingRef.current) return;
              flushKeyboardText(e.currentTarget);
            }}
            className="fixed bottom-0 left-0 w-px h-px opacity-0 pointer-events-none"
            style={{ fontSize: 16 }}
          />
        </>
      )}
    </div>
  );
}
