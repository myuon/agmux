package session

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/myuon/agmux/internal/db"
)

type mcpConfig struct {
	McpServers map[string]mcpServerEntry `json:"mcpServers"`
}

type mcpServerEntry struct {
	Type string `json:"type"`
	URL  string `json:"url"`
	// Timeout is Claude Code's per-server MCP timeout in milliseconds.
	// Without it, Claude Code aborts an HTTP MCP request whose response
	// headers do not arrive within 60 seconds ("The operation timed out."),
	// which cuts off tools that block until the user answers (escalate,
	// request_browser_login, request_secret, ...). Setting it also raises
	// that first-byte budget to the same value.
	Timeout int `json:"timeout,omitempty"`
}

// mcpToolTimeoutMs is the timeout set on the agmux MCP server entry.
// It equals Claude Code's default per-call tool timeout (1e8 ms, about
// 27.7 hours), so only the 60-second HTTP first-byte limit changes.
const mcpToolTimeoutMs = 100_000_000

const defaultSystemPrompt = `あなたはagmuxで管理されているセッションです。以下のルールを守ってください:
- 新しいタスクに着手するとき、create_goal ツールで currentTask と goal を設定してください
- タスクの内容や目標が変わったら、その都度 create_goal を呼び出して更新してください
- タスクが完了したら、complete_goal で完了状態を反映してください
- サブタスクが発生した場合は create_goal の subgoal=true で親ゴールを保持したままサブゴールを設定してください
- サブタスクが完了したら complete_goal でポップし、親ゴールに戻ってください
- ユーザーに判断を仰ぎたいときや確認が必要なときは escalate ツールを使ってください。ブラウザ通知が送られ、ユーザーが応答するまで待機します
- get_logged_in_browser で開いたサイトでログインページにリダイレクトされた（ログイン切れ）ときは、自分でログインしようとせず request_browser_login ツールでユーザーに再ログインを依頼してください。完了が返ったら自分のタブでページを開き直してログインできたか確認してください
- get_logged_in_browser のタブで途中まで操作したページ（入力途中のフォームなど）の続きをユーザーに任せたいときは、request_browser_handoff ツールでタブをそのまま引き継いでください。戻ってきたら同じタブで snapshot を取り直してから続けてください
- API キーなどのシークレットが必要なときは、ユーザーに値をチャットで送らせず request_secret ツールで登録を依頼してください。値はあなたには渡されません。登録後は agmux secret exec --env NAME -- <cmd> で利用し、値を表示・出力しないでください
- ユーザーに見せる HTML アーティファクトを作るときは frontend-design スキルを使い、スマホ（幅 390px）で読まれる前提で設計してください。完成したら publish_artifact で公開してください。開くたびに最新のデータ（プロジェクト内の JSON など）を表示したいときは、データを HTML に埋め込まず publish_artifact の data_files に登録し、HTML からは自動で注入される agmuxData ヘルパーで const res = await agmuxData("ideas.md"); await res.text()（JSON なら await res.json()）のように読み込んでください（直接 fetch("data/<name>") は認証プロキシ越しだと失敗します）。別のアーティファクトへのリンクは agmuxOpenArtifact("<id>") で開けます
- 定期実行タスク（Automation）の作成を頼まれたとき、または会話の流れでAutomation化に合意できたときは create_automation ツールで作成してください。名前・トリガー・プロンプト内容が会話で明確に合意できていない場合は、escalate で確認してから作成してください`

// writeMCPConfig generates a temporary MCP config JSON file for a session.
// Returns the path to the config file.
func writeMCPConfig(sessionID string, apiPort int) (string, error) {
	dir, err := db.AgmuxDir()
	if err != nil {
		return "", err
	}
	mcpDir := filepath.Join(dir, "mcp-configs")
	if err := os.MkdirAll(mcpDir, 0o755); err != nil {
		return "", fmt.Errorf("create mcp-configs dir: %w", err)
	}

	cfg := mcpConfig{
		McpServers: map[string]mcpServerEntry{
			"agmux": {
				Type:    "http",
				URL:     fmt.Sprintf("http://localhost:%d/mcp/%s", apiPort, sessionID),
				Timeout: mcpToolTimeoutMs,
			},
		},
	}

	path := filepath.Join(mcpDir, sessionID+".json")
	f, err := os.Create(path)
	if err != nil {
		return "", fmt.Errorf("create mcp config file: %w", err)
	}
	defer f.Close()

	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cfg); err != nil {
		return "", fmt.Errorf("encode mcp config: %w", err)
	}

	return path, nil
}
