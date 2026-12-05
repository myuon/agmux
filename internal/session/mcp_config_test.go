package session

import (
	"encoding/json"
	"os"
	"testing"
)

func TestWriteMCPConfigSetsTimeout(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	path, err := writeMCPConfig("sess1", 4321)
	if err != nil {
		t.Fatalf("writeMCPConfig: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}

	var cfg struct {
		McpServers map[string]map[string]interface{} `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	entry, ok := cfg.McpServers["agmux"]
	if !ok {
		t.Fatalf("agmux entry missing: %s", data)
	}
	if entry["url"] != "http://localhost:4321/mcp/sess1" {
		t.Errorf("url = %v", entry["url"])
	}
	// Claude Code aborts HTTP MCP requests after 60s unless timeout is set,
	// so blocking tools such as escalate need a timeout well above that.
	timeout, ok := entry["timeout"].(float64)
	if !ok || timeout <= 60_000 {
		t.Errorf("timeout = %v, want > 60000", entry["timeout"])
	}
}
