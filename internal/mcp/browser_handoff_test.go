package mcp

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRequestBrowserHandoffOutcomes(t *testing.T) {
	cases := []struct {
		name, resp, want, notWant string
	}{
		{"completed", `{"response":"handoff_completed","timed_out":false}`, "[COMPLETED]", "TIMED OUT"},
		{"cancelled", `{"response":"handoff_cancelled","timed_out":false}`, "[CANCELLED]", "[COMPLETED]"},
		{"cancelled with message", `{"response":"handoff_cancelled:このアカウントでいい？","timed_out":false}`, "[CANCELLED] ユーザーが引き継ぎをキャンセルし、次のメッセージを残しました: このアカウントでいい？", "[RESPONDED]"},
		{"timeout", `{"response":"auto","timed_out":true}`, "[TIMED OUT]", "[COMPLETED]"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var body string
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				body = string(b)
				w.Write([]byte(c.resp))
			}))
			defer ts.Close()
			s := NewServerForHTTP("sess-1", ts.URL)
			res, rpcErr := s.handleRequestBrowserHandoff([]byte(`{"message":"送信だけお願いします"}`))
			if rpcErr != nil {
				t.Fatal(rpcErr)
			}
			text := toolText(t, res)
			if !strings.Contains(text, c.want) || strings.Contains(text, c.notWant) {
				t.Fatalf("text = %s", text)
			}
			if c.name == "completed" && !strings.Contains(text, "snapshot") {
				t.Fatalf("completed must ask for a fresh snapshot: %s", text)
			}
			if !strings.Contains(body, `"handoff":true`) || !strings.Contains(body, `"timeout_seconds":600`) {
				t.Fatalf("body = %s", body)
			}
			// The agent never chooses the tab.
			if strings.Contains(body, "target") {
				t.Fatalf("body carries a target: %s", body)
			}
		})
	}
}

func TestRequestBrowserHandoffWithoutTab(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		w.Write([]byte(`{"error":"this session has no browser tab to hand over: call get_logged_in_browser first"}`))
	}))
	defer ts.Close()
	s := NewServerForHTTP("sess-1", ts.URL)
	res, rpcErr := s.handleRequestBrowserHandoff([]byte(`{"message":"m"}`))
	if rpcErr != nil {
		t.Fatal(rpcErr)
	}
	m := res.(map[string]interface{})
	text := m["content"].([]interface{})[0].(map[string]interface{})["text"].(string)
	if m["isError"] != true || !strings.Contains(text, "get_logged_in_browser") {
		t.Fatalf("text = %s", text)
	}
}

func TestRequestBrowserHandoffRequiresMessage(t *testing.T) {
	called := false
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer ts.Close()
	s := NewServerForHTTP("sess-1", ts.URL)
	for _, args := range []string{`{"message":""}`, `{"message":"   "}`, `{}`} {
		if _, rpcErr := s.handleRequestBrowserHandoff([]byte(args)); rpcErr == nil {
			t.Errorf("accepted %s", args)
		}
	}
	if called {
		t.Fatal("backend was called for rejected input")
	}
}
