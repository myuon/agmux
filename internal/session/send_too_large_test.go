package session

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/myuon/agmux/internal/db"
	"github.com/myuon/agmux/internal/linereader"
)

// A message whose serialized line the holder would drop must fail without
// being recorded or sent; one exactly at the limit still goes through.
func TestSendWithImagesRejectsOversizedMessage(t *testing.T) {
	const id = "send-too-large"
	writeStreamFixture(t, id, "")
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()

	notified := 0
	sp := &HolderStreamProcess{
		conn:       client,
		provider:   NewClaudeProvider("claude", ""),
		streamOpts: StreamOpts{SessionID: id},
		onNewLines: func(string, []string, int) { notified++ },
	}
	received := make(chan int, 1)
	go func() {
		l, _ := bufio.NewReader(server).ReadString('\n')
		received <- len(strings.TrimSuffix(l, "\n"))
	}()

	image := func(n int) []ImageData {
		return []ImageData{{MediaType: "image/png", Data: strings.Repeat("A", n)}}
	}
	overhead := len(`{"type":"user","message":{"role":"user","content":[{"type":"text","text":"hi"},` +
		`{"type":"image","source":{"type":"base64","media_type":"image/png","data":""}}]}}`)
	fit := linereader.DefaultMaxLine - overhead

	err := sp.SendWithImages("hi", image(fit+1))
	require.ErrorIs(t, err, ErrMessageTooLarge)
	assert.Empty(t, sp.lines)
	assert.Zero(t, notified)
	streamsDir, err := db.StreamsDir()
	require.NoError(t, err)
	path := filepath.Join(streamsDir, id+".jsonl")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Empty(t, data)

	// Also proves that nothing was written to the socket above.
	require.NoError(t, sp.SendWithImages("hi", image(fit)))
	assert.Equal(t, linereader.DefaultMaxLine, <-received)
	assert.Len(t, sp.lines, 1)
	assert.Equal(t, 1, notified)
}
