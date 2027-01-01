import { rateLimitAllowedLines } from "./rateLimitAllowed";
import { rateLimitRejectedLines } from "./rateLimitRejected";
import { escalationLines } from "./escalation";
import { agentSubtaskLines } from "./agentSubtask";
import { normalConversationLines } from "./normalConversation";
import { compactionLines } from "./compaction";
import { idleCompactLines } from "./idleCompact";
import { compactionFailedLines } from "./compactionFailed";
import { multipleRunningTasksLines } from "./multipleRunningTasks";
import { apiRetryLines, apiRetryResolvedLines, apiRetryNoResponseLines } from "./apiRetry";
import { resultEventSuccessLines, resultEventErrorLines } from "./resultEvent";
import { abortedResultLines } from "./abortedResult";
import { toolUseErrorLines } from "./toolUseError";
import { fileToolErrorLines } from "./fileToolError";
import { toolRejectedLines } from "./toolRejected";
import { classifierInterruptedLines } from "./classifierInterrupted";
import { worktreeIsolationLines } from "./worktreeIsolation";
import { nonUtf8ReadLines } from "./nonUtf8Read";
import { webFetchSplitNoteLines } from "./webFetchSplitNote";
import { readSizeLimitLines } from "./readSizeLimit";
import { oversizedResultLines } from "./oversizedResult";
import { toolResultTextBlocksLines } from "./toolResultTextBlocks";
import { modifiedOnDiskNoteLines } from "./modifiedOnDiskNote";
import { webFetchNoticeLines } from "./webFetchNotice";
import { taskSummaryHarnessNoteLines } from "./taskSummaryHarnessNote";
import { agentTerminatedEarlyLines } from "./agentTerminatedEarly";
import { monitorLines } from "./monitor";
import { scheduleWakeupLines } from "./scheduleWakeup";
import { taskStopLines } from "./taskStop";
import { writeAliasLines } from "./writeAlias";
import { webFetchNoteLines } from "./webFetchNote";
import { staleReadHintLines } from "./staleReadHint";
import { mediaRemovedApiErrorLines } from "./mediaRemovedApiError";
import { continuePromptLines } from "./continuePrompt";
import { fileStateNoteLines } from "./fileStateNote";
import { bashNoOutputLines } from "./bashNoOutput";
import { webSearchReminderLines } from "./webSearchReminder";
import { fetchedWebContentLines } from "./fetchedWebContent";
import { systemReminderLines } from "./systemReminder";
import { peerMessageLines } from "./peerMessage";
import { sendMessageFailureLines } from "./sendMessageFailure";
import { sendMessageResultsLines } from "./sendMessageResults";
import { persistedOutputLines } from "./persistedOutput";
import { modelRefusalFallbackLines } from "./modelRefusalFallback";
import { mockSessions } from "./sessionListScenarios";
import type { Session } from "../../types/session";

export interface SimulatedPermission {
  id: string;
  toolName: string;
  input: unknown;
  timedOut?: boolean;
  timeoutSeconds?: number;
}

export interface SimulatedEscalation {
  id: string;
  message: string;
  timedOut?: boolean;
  timeoutSeconds?: number;
}

export type ScenarioPresetType = "stream" | "session-list";

export interface ScenarioPreset {
  id: string;
  type: ScenarioPresetType;
  label: string;
  description: string;
  lines?: unknown[];
  mockSessions?: Session[];
  simulatedPermission?: SimulatedPermission;
  simulatedEscalation?: SimulatedEscalation;
  simulateSendError?: boolean;
}

export const scenarioPresets: ScenarioPreset[] = [
  {
    id: "rate-limit-allowed",
    type: "stream",
    label: "Rate Limit (Allowed Warning)",
    description: "seven_day utilization 90% の allowed_warning",
    lines: rateLimitAllowedLines,
  },
  {
    id: "rate-limit-rejected",
    type: "stream",
    label: "Rate Limit (Rejected)",
    description: "five_hour の rejected + allowed_warning",
    lines: rateLimitRejectedLines,
  },
  {
    id: "escalation",
    type: "stream",
    label: "Escalation",
    description: "escalateツールでユーザーに質問（バナー付き）",
    lines: escalationLines,
    simulatedEscalation: {
      id: "esc-001",
      message: "プレビュー環境の動作確認が完了しました。\n\n- セッション一覧: 正常表示\n- セッション詳細: ストリーム出力正常\n- エスカレーション: 応答可能\n\nこのままマージしてよいですか？",
      timeoutSeconds: 300,
    },
  },
  {
    id: "escalation-timed-out",
    type: "stream",
    label: "Escalation: Timed Out",
    description: "エスカレーションがタイムアウトした状態",
    lines: escalationLines,
    simulatedEscalation: {
      id: "esc-002",
      message: "設計方針について確認したいことがあります。Fork機能の実装で、ファイルシステムは共有でよいですか？",
      timedOut: true,
      timeoutSeconds: 60,
    },
  },
  {
    id: "agent-subtask",
    type: "stream",
    label: "Agent Subtask",
    description: "Agentツール呼び出しとtask_progress進行",
    lines: agentSubtaskLines,
  },
  {
    id: "compaction",
    type: "stream",
    label: "Compaction",
    description: "コンテキストウィンドウ圧縮(compact_boundary)前後の会話",
    lines: compactionLines,
  },
  {
    id: "idle-compact",
    type: "stream",
    label: "Idle Compact",
    description: "agmux が自動で送った /compact と、ユーザーが入力した /compact",
    lines: idleCompactLines,
  },
  {
    id: "compaction-failed",
    type: "stream",
    label: "Compaction (Failed)",
    description: "アイドル中の自動コンパクトが利用上限で失敗した状態",
    lines: compactionFailedLines,
  },
  {
    id: "normal-conversation",
    type: "stream",
    label: "Normal Conversation",
    description: "ツール呼び出しを含む通常の調査会話",
    lines: normalConversationLines,
  },
  {
    id: "permission-exit-plan",
    type: "stream",
    label: "Permission: Exit Plan Mode",
    description: "プランモード終了時のpermission_promptバナー",
    lines: normalConversationLines,
    simulatedPermission: {
      id: "perm-001",
      toolName: "ExitPlanMode",
      input: {
        plan: "## 実装計画\n\n1. DBスキーマにparent_session_idカラムを追加\n2. ForkSession()メソッドをManagerに実装\n3. APIエンドポイント POST /api/sessions/{id}/fork を追加\n4. ストリーム履歴(.jsonl)のコピー処理\n5. フロントエンドにForkボタンを追加\n6. CLIに agmux session fork <id> コマンドを追加",
      },
      timeoutSeconds: 300,
    },
  },
  {
    id: "permission-timed-out",
    type: "stream",
    label: "Permission: Timed Out",
    description: "permission_promptがタイムアウトした状態",
    lines: normalConversationLines,
    simulatedPermission: {
      id: "perm-002",
      toolName: "Bash",
      input: { command: "rm -rf /tmp/old-cache" },
      timedOut: true,
      timeoutSeconds: 30,
    },
  },
  {
    id: "api-retry",
    type: "stream",
    label: "API Retry (リトライ中)",
    description: "最後のイベントがリトライ — 末尾にインジケーター表示",
    lines: apiRetryLines,
  },
  {
    id: "api-retry-resolved",
    type: "stream",
    label: "API Retry (解消済み)",
    description: "リトライ後にassistantが再開 — インジケーター非表示",
    lines: apiRetryResolvedLines,
  },
  {
    id: "api-retry-no-response",
    type: "stream",
    label: "API Retry (無応答後)",
    description: "no_response 付きのリトライ — 応答がなかった時間を表示",
    lines: apiRetryNoResponseLines,
  },
  {
    id: "multiple-running-tasks",
    type: "stream",
    label: "Multiple Running Tasks",
    description: "7つの並列タスクが同時実行（ActiveTasksPanel collapse検証用）",
    lines: multipleRunningTasksLines,
  },
  {
    id: "result-event-success",
    type: "stream",
    label: "Result Event: Success",
    description: "assistantメッセージの後にresult（成功）が来るシナリオ",
    lines: resultEventSuccessLines,
  },
  {
    id: "result-event-error",
    type: "stream",
    label: "Result Event: Error",
    description: "assistantメッセージの後にresult（エラー）が来るシナリオ",
    lines: resultEventErrorLines,
  },
  {
    id: "persisted-output",
    type: "stream",
    label: "Persisted Output",
    description: "<persisted-output> で包まれた大きなツール出力（タグを除き、見出しを短くして表示、古いメモの注記は「（N日前のメモ）」に置き換え）",
    lines: persistedOutputLines,
  },
  {
    id: "model-refusal-fallback",
    type: "stream",
    label: "Model Refusal Fallback",
    description: "モデルに拒否され、別のモデルに切り替わった場合",
    lines: modelRefusalFallbackLines,
  },
  {
    id: "peer-message",
    type: "stream",
    label: "Peer Message",
    description: "他のセッションから届いた依頼（result.origin.kind=peer）で始まったターン",
    lines: peerMessageLines,
  },
  {
    id: "sendmessage-failure",
    type: "stream",
    label: "SendMessage Failure",
    description: "SendMessage の送信失敗（success:false、is_error なし）をエラーとして表示",
    lines: sendMessageFailureLines,
  },
  {
    id: "send-message-results",
    type: "stream",
    label: "SendMessage Results",
    description: "停止済みエージェントの再開・uds 送信失敗・別セッション宛て・宛先不明・再開不可の SendMessage 結果（モデル向けの案内を除いて表示）",
    lines: sendMessageResultsLines,
  },
  {
    id: "aborted-result",
    type: "stream",
    label: "Aborted Result",
    description: "中断・エラーで終わった result（中断時は CLI の内部診断 [ede_diagnostic] の行を除いて表示）",
    lines: abortedResultLines,
  },
  {
    id: "tool-use-error",
    type: "stream",
    label: "Tool Use Error",
    description: "<tool_use_error> で包まれたツールエラー結果（タグを除いて表示、古いメモの注記は「（N日前のメモ）」に置き換え）",
    lines: toolUseErrorLines,
  },
  {
    id: "file-tool-error",
    type: "stream",
    label: "File Tool Error",
    description: "Edit / Read のエラー結果（モデル向けの指示を除いて表示）",
    lines: fileToolErrorLines,
  },
  {
    id: "tool-rejected",
    type: "stream",
    label: "Tool Rejected",
    description: "ユーザーによるツール実行の拒否（モデル向けの指示を除いて表示）",
    lines: toolRejectedLines,
  },
  {
    id: "classifier-interrupted",
    type: "stream",
    label: "Classifier Interrupted",
    description: "安全性分類器の打ち切りで中断したツール結果（短い日本語で表示）",
    lines: classifierInterruptedLines,
  },
  {
    id: "system-reminder",
    type: "stream",
    label: "System Reminder",
    description: "<system-reminder> の注記付きツール結果とシステム挿入メッセージ（タグを除いて表示、古いメモの注記は「（N日前のメモ）」に置き換え）",
    lines: systemReminderLines,
  },
  {
    id: "non-utf8-read",
    type: "stream",
    label: "Non UTF-8 Read",
    description: "UTF-8 でないファイルの Read 結果（モデル向けの注記を短い表示に置き換え）",
    lines: nonUtf8ReadLines,
  },
  {
    id: "fetched-web-content",
    type: "stream",
    label: "WebFetch Result",
    description: "<fetched-web-content> で包まれた WebFetch の結果（前置き文とタグを除いて表示）",
    lines: fetchedWebContentLines,
  },
  {
    id: "web-search-reminder",
    type: "stream",
    label: "WebSearch Reminder",
    description: "末尾に REMINDER 文が付いた WebSearch 結果（REMINDER 文を除き、Links の JSON をタイトルと URL の一覧で表示）",
    lines: webSearchReminderLines,
  },
  {
    id: "file-state-note",
    type: "stream",
    label: "File State Note",
    description: "Write/Edit 結果末尾のモデル向け注記（file state is current…）を除いて表示",
    lines: fileStateNoteLines,
  },
  {
    id: "bash-no-output",
    type: "stream",
    label: "Bash No Output",
    description: "出力のない Bash の結果（Bash completed with no output）を「（出力なし）」と表示",
    lines: bashNoOutputLines,
  },
  {
    id: "stale-read-hint",
    type: "stream",
    label: "Stale Read Hint",
    description: "Bash 結果末尾の「This command modified N file(s) you've previously read」注記（表示しない）",
    lines: staleReadHintLines,
  },
  {
    id: "media-removed-api-error",
    type: "stream",
    label: "Media Removed API Error",
    description: "画像を処理できず取り除いた API Error（末尾のモデル向け指示を除いて表示）",
    lines: mediaRemovedApiErrorLines,
  },
  {
    id: "web-fetch-note",
    type: "stream",
    label: "WebFetch Truncation Note",
    description: "末尾に [WebFetch note: …] が付いた途中までの WebFetch 結果（呼び直しの指示を除いて表示）",
    lines: webFetchNoteLines,
  },
  {
    id: "write-alias",
    type: "stream",
    label: "Write (path/file_text)",
    description: "Write が path / file_text エイリアスで呼ばれてもファイル名と本文を表示し、結果末尾のモデル向け注記を隠す",
    lines: writeAliasLines,
  },
  {
    id: "schedule-wakeup",
    type: "stream",
    label: "ScheduleWakeup",
    description: "ScheduleWakeup の結果（モデル向けの指示を除いて要約表示）",
    lines: scheduleWakeupLines,
  },
  {
    id: "task-stop",
    type: "stream",
    label: "TaskStop",
    description: "TaskStop の結果（JSON ではなくタスク ID とコマンドを表示）",
    lines: taskStopLines,
  },
  {
    id: "monitor",
    type: "stream",
    label: "Monitor",
    description: "Monitor 起動の結果（モデル向けの指示を除いて要約表示）",
    lines: monitorLines,
  },
  {
    id: "webfetch-notice",
    type: "stream",
    label: "WebFetch Notice",
    description: "WebFetch の本文未取得（HTTP 404）とリダイレクト検出の結果（モデル向け指示を除いて表示）",
    lines: webFetchNoticeLines,
  },
  {
    id: "task-summary-harness-note",
    type: "stream",
    label: "Task Summary Harness Note",
    description: "サブエージェントの完了通知の末尾に付くモデル向け注記を除いて表示",
    lines: taskSummaryHarnessNoteLines,
  },
  {
    id: "agent-terminated-early",
    type: "stream",
    label: "Agent Terminated Early",
    description: "API エラーで打ち切られたサブエージェントの hand-back からフレームを外し、エラーと途中までの出力である旨を残す",
    lines: agentTerminatedEarlyLines,
  },
  {
    id: "modified-on-disk-note",
    type: "stream",
    label: "Modified On Disk Note",
    description: "Edit 結果末尾の「modified on disk」注記からモデル向けの指示を除いて表示",
    lines: modifiedOnDiskNoteLines,
  },
  {
    id: "tool-result-text-blocks",
    type: "stream",
    label: "Tool Result Text Blocks",
    description: "複数の text ブロックからなる tool_result（ブロックの境目で改行する）",
    lines: toolResultTextBlocksLines,
  },
  {
    id: "read-size-limit",
    type: "stream",
    label: "Read size limit",
    description: "Read のサイズ超過エラー（モデル向けの指示を除いて表示）",
    lines: readSizeLimitLines,
  },
  {
    id: "oversized-result",
    type: "stream",
    label: "Oversized tool result",
    description: "MCP の結果が大きすぎてファイルに保存されたときの通知（モデル向けの指示を除いて表示）",
    lines: oversizedResultLines,
  },
  {
    id: "worktree-isolation",
    type: "stream",
    label: "Worktree isolation refusal",
    description: "worktree 隔離による Bash の拒否エラー（モデル向けの指示を除いて表示）",
    lines: worktreeIsolationLines,
  },
  {
    id: "web-fetch-split-note",
    type: "stream",
    label: "WebFetch Split Note",
    description: "WebFetch 結果途中の「原文はここまで」注記を短い表示に置き換える",
    lines: webFetchSplitNoteLines,
  },
  {
    id: "continue-prompt",
    type: "stream",
    label: "CLI Continue Prompt",
    description: "CLI が挿入する継続・再試行指示（出力なし・出力トークン上限・不正なツール呼び出し）を短い日本語で表示",
    lines: continuePromptLines,
  },
  {
    id: "send-error",
    type: "stream",
    label: "Send Error Simulation",
    description: "送信エラー時にメッセージが保持されることを確認",
    lines: normalConversationLines,
    simulateSendError: true,
  },
  {
    id: "session-list-all-states",
    type: "session-list",
    label: "Session List: All States",
    description: "各種ステータス・サブセッション・ロール等を含む一覧表示",
    mockSessions: mockSessions,
  },
];
