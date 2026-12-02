import { MarkdownText } from "../ui/MarkdownText";
import { SystemEventRow } from "../ui/SystemEventRow";
import { RateLimitEventRow } from "../ui/RateLimitEventRow";
import { ApiRetryEventRow } from "../ui/ApiRetryEventRow";
import type { StreamDisplayItem } from "../../models/stream";
import { chunkToolCallRuns, streamImageSrc } from "../../models/stream";
import { ToolCallView } from "./ToolCallView";
import { ToolCallGroupView } from "./ToolCallGroupView";
import { ChoiceCardView } from "./ChoiceCards";
import { AlertTriangle, CheckCircle } from "lucide-react";
import { resultErrorFooter } from "./resultErrorFooter";

function SystemEventView({ item }: { item: Extract<StreamDisplayItem, { kind: "system_event" }> }) {
  return <SystemEventRow label={item.label} detail={item.detail} />;
}

export function StreamDisplayItemView({ item, onAnswer, sessionId, pendingPermission, onPermissionResponded, sessionActive, toolProgress }: {
  item: StreamDisplayItem;
  onAnswer?: (text: string) => void;
  sessionId?: string;
  pendingPermission?: { id: string; toolName: string; input: unknown; timedOut?: boolean; timeoutSeconds?: number };
  onPermissionResponded?: () => void;
  sessionActive?: boolean;
  toolProgress?: Record<string, number>;
}) {
  if (item.kind === "text") {
    return <MarkdownText text={item.text} />;
  }
  if (item.kind === "thinking" && item.narration) {
    // Narration blocks are the CLI's summaries of the words between tool calls,
    // so show them like body text with the same "· summarized" hint Claude Code uses.
    return (
      <div>
        <MarkdownText text={item.text} />
        <span className="text-xs text-gray-400"> · summarized</span>
      </div>
    );
  }
  if (item.kind === "thinking") {
    return (
      <details className="text-xs text-gray-400">
        <summary className="cursor-pointer select-none hover:text-gray-600">Thinking...</summary>
        <pre className="mt-1 whitespace-pre-wrap text-gray-500 bg-gray-50 rounded p-2 overflow-x-auto">{item.text}</pre>
      </details>
    );
  }
  if (item.kind === "image") {
    return (
      <img
        src={streamImageSrc(item)}
        loading="lazy"
        alt="attached"
        className="max-w-xs max-h-48 rounded border border-gray-200"
      />
    );
  }
  if (item.kind === "tool_call") {
    return <ToolCallView item={item} onAnswer={onAnswer} sessionId={sessionId} pendingPermission={pendingPermission} onPermissionResponded={onPermissionResponded} sessionActive={sessionActive} toolProgress={toolProgress} />;
  }
  if (item.kind === "system_event") {
    return <SystemEventView item={item} />;
  }
  if (item.kind === "rate_limit") {
    return <RateLimitEventRow item={item} />;
  }
  if (item.kind === "choice_card") {
    return <ChoiceCardView cardId={item.cardId} />;
  }
  if (item.kind === "api_retry") {
    return <ApiRetryEventRow item={item} />;
  }
  if (item.kind === "result") {
    if (item.isError) {
      return (
        <div className="flex items-start gap-2 rounded-lg border border-red-300 bg-red-50 px-3 py-2.5 text-xs text-red-800">
          <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-red-500" />
          <div className="min-w-0 flex-1">
            <div className="font-semibold">{resultErrorTitle(item.terminalReason)}</div>
            {item.result && (
              <pre className="mt-1 whitespace-pre-wrap break-words font-sans">{item.result}</pre>
            )}
            {!item.result && item.errors && item.errors.length > 0 && (
              <pre className="mt-1 whitespace-pre-wrap break-words font-sans">{item.errors.join("\n")}</pre>
            )}
            {resultErrorFooter(item.subtype, item.terminalReason) && (
              <div className="mt-1 text-[11px] text-red-600/80">
                {resultErrorFooter(item.subtype, item.terminalReason)}
              </div>
            )}
          </div>
        </div>
      );
    }
    return (
      <div className="flex items-center gap-1.5 text-xs text-gray-400">
        <CheckCircle className="h-3 w-3 text-green-400" />
        <span>完了</span>
        {item.numTurns != null && <span>({item.numTurns}ターン)</span>}
        {item.durationMs != null && (
          <span>
            {item.durationMs >= 60000
              ? `${(item.durationMs / 60000).toFixed(1)}分`
              : `${(item.durationMs / 1000).toFixed(1)}秒`}
          </span>
        )}
        {item.costUsd != null && <span>${item.costUsd.toFixed(4)}</span>}
      </div>
    );
  }
  return null;
}

function resultErrorTitle(terminalReason?: string): string {
  if (terminalReason?.startsWith("aborted")) return "中断されました";
  return "エラーが発生しました";
}

type StreamDisplayItemViewProps = Omit<Parameters<typeof StreamDisplayItemView>[0], "item">;

// Renders a group's items, collapsing runs of consecutive tool calls into a
// single expandable summary row (ToolCallGroupView).
export function StreamDisplayItemsView({ items, ...props }: StreamDisplayItemViewProps & { items: StreamDisplayItem[] }) {
  return (
    <>
      {chunkToolCallRuns(items).map((chunk) =>
        chunk.kind === "tool_group" ? (
          <ToolCallGroupView
            key={chunk.key}
            items={chunk.items}
            toolCalls={chunk.toolCalls}
            sessionActive={props.sessionActive}
            toolProgress={props.toolProgress}
            renderItem={(item, i) => <StreamDisplayItemView key={i} item={item} {...props} />}
          />
        ) : (
          <StreamDisplayItemView key={chunk.key} item={chunk.item} {...props} />
        ),
      )}
    </>
  );
}
