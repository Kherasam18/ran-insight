package assistant

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/kherasam18/ran-insight/internal/insight"
	"github.com/kherasam18/ran-insight/internal/model"
	"github.com/kherasam18/ran-insight/internal/rag"
	"github.com/kherasam18/ran-insight/internal/store"
)

func testDeps(t *testing.T) (*insight.Service, *rag.Index) {
	t.Helper()
	ctx := context.Background()
	st := store.NewMemory(0)
	now := time.Now()
	for id := 1; id <= 6; id++ {
		s := model.Sample{CellID: id, Time: now, PRBUtil: 40, RRCSuccess: 99.5, DropRate: 0.3, DLThroughput: 150}
		if id == 5 {
			s.RRCSuccess, s.DropRate = 94.1, 2.4
		}
		if err := st.SaveSamples(ctx, []model.Sample{s}); err != nil {
			t.Fatal(err)
		}
	}
	_ = st.UpsertAnomaly(ctx, model.Anomaly{ID: "a1", CellID: 5, CellName: "CELL-005", KPI: model.DropRate,
		Severity: model.SeverityCritical, Status: model.StatusOpen, StartedAt: now, LastSeen: now, Baseline: 0.3, Worst: 2.4, Score: 21})
	ix := &rag.Index{Store: st, Embedder: rag.Hashing{}}
	if _, err := ix.BuildFromDir(ctx, "../../docs/kb"); err != nil {
		t.Fatal(err)
	}
	return &insight.Service{Store: st}, ix
}

func message(stop string, content string) string {
	return `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5",` +
		`"content":` + content + `,"stop_reason":"` + stop + `","stop_sequence":null,` +
		`"usage":{"input_tokens":100,"output_tokens":20}}`
}

// The fake Claude asks for get_cell, then answers. This checks the whole loop: request shape,
// tool execution against live data, tool_result round trip and the final answer.
func TestToolLoopAgainstFakeClaude(t *testing.T) {
	ins, ix := testDeps(t)

	var mu sync.Mutex
	var requests []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("bad request body: %v", err)
		}
		mu.Lock()
		requests = append(requests, req)
		n := len(requests)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_, _ = io.WriteString(w, message("tool_use",
				`[{"type":"tool_use","id":"toolu_1","name":"get_cell","input":{"cell_id":5}}]`))
			return
		}
		_, _ = io.WriteString(w, message("end_turn",
			`[{"type":"text","text":"CELL-005 has a critical drop rate of 2.4% against a 0.3% baseline [runbook-interference.md]."}]`))
	}))
	defer srv.Close()

	client := anthropic.NewClient(option.WithAPIKey("test"), option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
	a := New(client, Config{Enabled: true}, ins, ix, slog.New(slog.NewTextHandler(io.Discard, nil)))

	resp, err := a.Ask(context.Background(), Request{Question: "Why is cell 5 dropping calls?", CellID: 5})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp.Answer, "CELL-005") || resp.Offline {
		t.Errorf("unexpected answer: %+v", resp)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "get_cell" || resp.ToolCalls[0].IsError {
		t.Errorf("unexpected tool calls: %+v", resp.ToolCalls)
	}
	if len(resp.Sources) == 0 {
		t.Error("expected retrieved sources")
	}

	if len(requests) != 2 {
		t.Fatalf("want 2 API calls, got %d", len(requests))
	}
	first := requests[0]
	if first["model"] != "claude-opus-5-5" {
		t.Errorf("model = %v", first["model"])
	}
	if tools, _ := first["tools"].([]any); len(tools) != 5 {
		t.Errorf("want 5 tools, got %d", len(tools))
	}
	firstMsgs := first["messages"].([]any)
	userText := firstMsgs[0].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(userText, "<documents>") || !strings.Contains(userText, "CELL-005 selected") {
		t.Errorf("user prompt is missing retrieved documents or the selected cell:\n%s", userText)
	}

	// Second call must carry the assistant tool_use turn and a user turn with the tool_result.
	msgs := requests[1]["messages"].([]any)
	last := msgs[len(msgs)-1].(map[string]any)
	block := last["content"].([]any)[0].(map[string]any)
	if last["role"] != "user" || block["type"] != "tool_result" || block["tool_use_id"] != "toolu_1" {
		t.Fatalf("expected a tool_result for toolu_1, got %v", last)
	}
	content, _ := json.Marshal(block["content"])
	if !strings.Contains(string(content), "SITE-002") || !strings.Contains(string(content), "critical") {
		t.Errorf("tool result should contain live cell data, got %s", content)
	}
}

func TestOfflineMode(t *testing.T) {
	ins, ix := testDeps(t)
	a := New(anthropic.NewClient(option.WithAPIKey("unused")), Config{Enabled: false}, ins, ix,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	resp, err := a.Ask(context.Background(), Request{Question: "What does RRC setup success rate measure?", CellID: 5})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Offline || !strings.Contains(resp.Answer, "CELL-005") || !strings.Contains(resp.Answer, "kpi-definitions.md") {
		t.Errorf("unexpected offline answer: %s", resp.Answer)
	}
}

func TestHistoryAlternates(t *testing.T) {
	msgs := historyMessages([]Turn{
		{Role: "assistant", Content: "dropped: history must start with the user"},
		{Role: "user", Content: "a"},
		{Role: "user", Content: "b"},
		{Role: "assistant", Content: "c"},
		{Role: "user", Content: "dangling user turn is dropped"},
	})
	if len(msgs) != 2 || msgs[0].OfUser == nil || len(msgs[0].OfUser.Content) != 2 || msgs[1].OfAssistant == nil {
		t.Fatalf("unexpected history: %+v", msgs)
	}
}

func TestRejectsEmptyQuestion(t *testing.T) {
	ins, ix := testDeps(t)
	a := New(anthropic.NewClient(), Config{}, ins, ix, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := a.Ask(context.Background(), Request{Question: "  "}); err == nil {
		t.Fatal("expected an error")
	}
}
