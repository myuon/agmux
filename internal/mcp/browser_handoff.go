package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Responses the remote browser page sends when answering a browser-handoff
// request (see frontend RemoteBrowserPage).
const (
	handoffResponseCompleted = "handoff_completed"
	handoffResponseCancelled = "handoff_cancelled"
)

const defaultHandoffTimeoutSeconds = 600

// handleRequestBrowserHandoff hands the session's own browser tab (from
// get_logged_in_browser) over to the user, as is, and blocks until the user
// finishes, cancels, or the request times out. The tab handed over is
// resolved by the server from the session; the agent cannot name one.
func (s *Server) handleRequestBrowserHandoff(args json.RawMessage) (interface{}, *jsonRPCError) {
	sessionID, rpcErr := s.resolveSessionID(args)
	if rpcErr != nil {
		return nil, rpcErr
	}
	var input struct {
		Message        string `json:"message"`
		TimeoutSeconds *int   `json:"timeout_seconds,omitempty"`
	}
	if err := json.Unmarshal(args, &input); err != nil {
		return nil, &jsonRPCError{Code: -32602, Message: "invalid arguments"}
	}
	input.Message = strings.TrimSpace(input.Message)
	if input.Message == "" {
		return nil, &jsonRPCError{Code: -32602, Message: "message is required"}
	}
	timeoutSeconds := defaultHandoffTimeoutSeconds
	if input.TimeoutSeconds != nil && *input.TimeoutSeconds > 0 {
		timeoutSeconds = *input.TimeoutSeconds
	}

	response, timedOut, err := s.apiEscalateWith(sessionID, input.Message, timeoutSeconds, map[string]any{"handoff": true})
	if err != nil {
		if strings.Contains(err.Error(), "get_logged_in_browser") {
			return toolResult("Error: このセッションには引き継げるブラウザタブがありません。先に get_logged_in_browser でタブを割り当て、そのタブでページを操作してから request_browser_handoff を呼んでください。", true), nil
		}
		return toolResult(fmt.Sprintf("Error: %v", err), true), nil
	}
	return toolResult(formatHandoffOutcome(response, timedOut), false), nil
}

func formatHandoffOutcome(response string, timedOut bool) string {
	if msg, ok := cancelMessage(response, handoffResponseCancelled); ok && msg != "" {
		return "[CANCELLED] ユーザーが引き継ぎをキャンセルし、次のメッセージを残しました: " + msg + "\n\nユーザーに任せた操作は完了していません。ユーザーのメッセージに従って対応を決めてください。作業を続ける場合は、同じタブで snapshot を取り直して状態を確認してから操作してください。"
	}
	switch {
	case timedOut:
		return "[TIMED OUT] ユーザーは時間内に応答しませんでした。ユーザーが途中まで操作した可能性があるので、同じタブで snapshot を取り直して現在の状態を確認してから判断してください。必要なら再度 request_browser_handoff を呼ぶか escalate で相談してください。"
	case response == handoffResponseCompleted:
		return "[COMPLETED] ユーザーが「完了」を押しました。同じタブ（同じ agent-browser の --session と --cdp）で作業を続けてください。ユーザーの操作でページの状態（入力値、表示中のページ、URL）が変わっている可能性があるので、操作を再開する前に必ず snapshot を取り直してください（以前の要素参照は無効になっている可能性があります）。"
	case response == handoffResponseCancelled, strings.HasPrefix(response, handoffResponseCancelled+":"):
		return "[CANCELLED] ユーザーが引き継ぎをキャンセルしました。ユーザーに任せた操作は完了していません。同じタブで snapshot を取り直して状態を確認し、必要なら escalate でユーザーに今後の方針を確認してください。"
	default:
		return fmt.Sprintf("[RESPONDED] ユーザーから次の応答がありました（完了とは限りません）: %s", response)
	}
}
