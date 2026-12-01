// Package assistant answers questions about network health with Claude.
//
// Each question is answered in a tool-calling loop on the Messages API: the code retrieves the
// most relevant knowledge-base chunks first (RAG) and gives Claude tools that read live KPIs
// and anomalies. Claude decides which tools to call; the Go code runs them and returns the results.
package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/kherasam18/ran-insight/internal/insight"
	"github.com/kherasam18/ran-insight/internal/metrics"
	"github.com/kherasam18/ran-insight/internal/model"
	"github.com/kherasam18/ran-insight/internal/rag"
)

// Config controls the model call.
type Config struct {
	Enabled  bool   // false runs in offline mode (no LLM call)
	Model    string // e.g. claude-opus-5-5
	Effort   string // low, medium, high, xhigh or max
	MaxTurns int    // maximum model calls per question
}

// Assistant is safe for concurrent use.
type Assistant struct {
	client  anthropic.Client
	cfg     Config
	insight *insight.Service
	index   *rag.Index
	log     *slog.Logger
	byName  map[string]tool
	defs    []anthropic.BetaToolUnionParam
}

// New builds an Assistant. The client is only used when cfg.Enabled is true.
func New(client anthropic.Client, cfg Config, ins *insight.Service, index *rag.Index, log *slog.Logger) *Assistant {
	if cfg.Model == "" {
		cfg.Model = "claude-opus-5-5"
	}
	if cfg.Effort == "" {
		cfg.Effort = "medium"
	}
	if cfg.MaxTurns <= 0 {
		cfg.MaxTurns = 8
	}
	a := &Assistant{client: client, cfg: cfg, insight: ins, index: index, log: log, byName: map[string]tool{}}
	for _, t := range a.tools() {
		def := t.def
		a.byName[def.Name] = t
		a.defs = append(a.defs, anthropic.BetaToolUnionParam{OfTool: &def})
	}
	return a
}

// Enabled reports whether questions go to the LLM.
func (a *Assistant) Enabled() bool { return a.cfg.Enabled }

// Model returns the configured model ID.
func (a *Assistant) Model() string { return a.cfg.Model }

// Turn is one earlier message in the chat, text only.
type Turn struct {
	Role    string `json:"role"` // user or assistant
	Content string `json:"content"`
}

// Request is one question from the dashboard.
type Request struct {
	Question string `json:"question"`
	History  []Turn `json:"history,omitempty"`
	CellID   int    `json:"cell_id,omitempty"` // the cell selected in the dashboard, if any
}

// ToolCall records a tool the model used, for display.
type ToolCall struct {
	Name    string          `json:"name"`
	Input   json.RawMessage `json:"input"`
	IsError bool            `json:"is_error"`
}

// Source is a knowledge-base chunk given to the model.
type Source struct {
	Source string  `json:"source"`
	Title  string  `json:"title"`
	Score  float64 `json:"score"`
}

// Response is the answer plus how it was produced.
type Response struct {
	Answer    string     `json:"answer"`
	ToolCalls []ToolCall `json:"tool_calls"`
	Sources   []Source   `json:"sources"`
	Model     string     `json:"model"`
	Offline   bool       `json:"offline"`
}

// ErrBadRequest marks problems with the question itself.
var ErrBadRequest = errors.New("bad request")

const systemPrompt = `You are RAN Insight, an assistant for engineers in a mobile network operations centre (NOC).
You help them understand the health of a radio access network (RAN) of LTE/5G cells.

Cells are named CELL-001, CELL-002 and so on. Every site has three sectors: cells 1-3 are SITE-001,
cells 4-6 are SITE-002, and so on, so cell N is on site ((N-1) div 3) + 1.

The KPIs are:
- prb_util: downlink PRB utilisation in %, the cell's load (higher is worse)
- rrc_success: RRC setup success rate in % (lower is worse)
- drop_rate: call drop rate in % (higher is worse)
- dl_throughput: average downlink user throughput in Mbps (lower is worse)

How to work:
- Use the tools for every fact about the live network. Never guess or invent cell IDs, values or anomalies.
- For a question about one cell, call get_cell and look at the other sectors on its site: if all sectors on a
  site are degraded at once, suspect a site-level hardware or transport fault rather than a single-cell problem.
- Match the KPI pattern to the likely cause using the provided documents (congestion, interference,
  hardware/transport), then suggest concrete next checks and actions from the runbooks.
- Compare values with the cell's baseline, not only with general healthy ranges.
- When you use a document, cite it by its source file in square brackets, e.g. [runbook-congestion.md].
- If the data shows nothing wrong, say so plainly.

Style: answer in short paragraphs or a few bullet points, plain language, no more than about 200 words
unless the user asks for detail. Lead with the answer. Include the key numbers (value vs baseline).`

// Ask answers one question.
func (a *Assistant) Ask(ctx context.Context, req Request) (Response, error) {
	start := time.Now()
	defer func() { metrics.AssistantSeconds.Observe(time.Since(start).Seconds()) }()

	req.Question = strings.TrimSpace(req.Question)
	if req.Question == "" || len(req.Question) > 2000 {
		return Response{}, fmt.Errorf("%w: question must be 1-2000 characters", ErrBadRequest)
	}

	hits, err := a.index.Search(ctx, req.Question, 4)
	if err != nil {
		return Response{}, err
	}
	resp := Response{Model: a.cfg.Model, ToolCalls: []ToolCall{}, Sources: make([]Source, len(hits))}
	for i, h := range hits {
		resp.Sources[i] = Source{h.Source, h.Title, math.Round(h.Score*1000) / 1000}
	}

	if !a.cfg.Enabled {
		metrics.AssistantRequests.WithLabelValues("offline").Inc()
		return a.offline(ctx, req, hits, resp)
	}

	params := anthropic.BetaMessageNewParams{
		Model:     anthropic.Model(a.cfg.Model),
		MaxTokens: 16000,
		System: []anthropic.BetaTextBlockParam{{
			Text:         systemPrompt,
			CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
		}},
		Tools:        a.defs,
		OutputConfig: anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffort(a.cfg.Effort)},
		Messages:     append(historyMessages(req.History), anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(userPrompt(req, hits)))),
	}
	if supportsServerFallback(a.cfg.Model) {
		// If a safety classifier declines the request, the API re-serves it on a fallback model.
		params.Betas = []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01}
		params.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
	}

	for turn := 0; turn < a.cfg.MaxTurns; turn++ {
		msg, err := a.client.Beta.Messages.New(ctx, params)
		if err != nil {
			metrics.AssistantRequests.WithLabelValues("error").Inc()
			return Response{}, describeAPIError(err)
		}
		// Keep the full assistant turn (including thinking blocks) in the history.
		params.Messages = append(params.Messages, msg.ToParam())

		if msg.StopReason == anthropic.BetaStopReasonRefusal {
			resp.Answer = "I can't help with that request."
			break
		}

		var text []string
		var results []anthropic.BetaContentBlockParamUnion
		for _, block := range msg.Content {
			switch b := block.AsAny().(type) {
			case anthropic.BetaTextBlock:
				text = append(text, b.Text)
			case anthropic.BetaToolUseBlock:
				input := json.RawMessage(b.JSON.Input.Raw())
				out, isErr := a.runTool(ctx, b.Name, input)
				resp.ToolCalls = append(resp.ToolCalls, ToolCall{Name: b.Name, Input: input, IsError: isErr})
				results = append(results, anthropic.NewBetaToolResultBlock(b.ID, out, isErr))
			}
		}
		if answer := strings.TrimSpace(strings.Join(text, "\n\n")); answer != "" {
			resp.Answer = answer
		}
		if msg.StopReason != anthropic.BetaStopReasonToolUse {
			break
		}
		// All tool results for one turn go back in a single user message.
		params.Messages = append(params.Messages, anthropic.NewBetaUserMessage(results...))
	}

	if resp.Answer == "" {
		resp.Answer = "I couldn't finish answering within the tool-call limit. Try a narrower question."
	}
	metrics.AssistantRequests.WithLabelValues("ok").Inc()
	return resp, nil
}

func (a *Assistant) runTool(ctx context.Context, name string, input json.RawMessage) (string, bool) {
	metrics.AssistantToolCalls.WithLabelValues(name).Inc()
	t, ok := a.byName[name]
	if !ok {
		return fmt.Sprintf("unknown tool %q", name), true
	}
	if len(input) == 0 {
		input = json.RawMessage("{}")
	}
	out, err := t.run(ctx, input)
	if err != nil {
		a.log.Warn("tool failed", "tool", name, "err", err)
		return "error: " + err.Error(), true
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "error: " + err.Error(), true
	}
	return string(b), false
}

func userPrompt(req Request, hits []model.ScoredChunk) string {
	var b strings.Builder
	b.WriteString("<documents>\n")
	for _, h := range hits {
		fmt.Fprintf(&b, "<document source=%q title=%q>\n%s\n</document>\n", h.Source, h.Title, h.Content)
	}
	b.WriteString("</documents>\n\n")
	if req.CellID > 0 {
		fmt.Fprintf(&b, "The engineer currently has %s selected in the dashboard.\n\n", model.CellName(req.CellID))
	}
	b.WriteString("Question: ")
	b.WriteString(req.Question)
	return b.String()
}

// historyMessages turns earlier chat turns into alternating user/assistant messages starting with a user turn.
func historyMessages(turns []Turn) []anthropic.BetaMessageParam {
	if len(turns) > 10 {
		turns = turns[len(turns)-10:]
	}
	type msg struct {
		role   string
		blocks []anthropic.BetaContentBlockParamUnion
	}
	var msgs []msg
	for _, t := range turns {
		text := strings.TrimSpace(t.Content)
		if text == "" || (t.Role != "user" && t.Role != "assistant") {
			continue
		}
		if len(msgs) == 0 && t.Role != "user" {
			continue // must start with a user turn
		}
		if len(msgs) > 0 && msgs[len(msgs)-1].role == t.Role { // merge consecutive turns from the same side
			msgs[len(msgs)-1].blocks = append(msgs[len(msgs)-1].blocks, anthropic.NewBetaTextBlock(text))
			continue
		}
		msgs = append(msgs, msg{t.Role, []anthropic.BetaContentBlockParamUnion{anthropic.NewBetaTextBlock(text)}})
	}
	// The new question is a user turn, so the history must end with an assistant turn.
	if len(msgs) > 0 && msgs[len(msgs)-1].role == "user" {
		msgs = msgs[:len(msgs)-1]
	}
	out := make([]anthropic.BetaMessageParam, len(msgs))
	for i, m := range msgs {
		if m.role == "user" {
			out[i] = anthropic.NewBetaUserMessage(m.blocks...)
		} else {
			out[i] = anthropic.BetaMessageParam{OfAssistant: &anthropic.BetaAssistantMessageParam{Content: m.blocks}}
		}
	}
	return out
}

func supportsServerFallback(model string) bool {
	switch model {
	case "claude-opus-5-5", "claude-opus-5", "claude-sonnet-5-5", "claude-fable-5-1", "claude-fable-5-2":
		return true
	}
	return false
}

func describeAPIError(err error) error {
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case 401, 403:
			return fmt.Errorf("the Claude API rejected the credentials (HTTP %d); check ANTHROPIC_API_KEY", apiErr.StatusCode)
		case 429:
			return fmt.Errorf("the Claude API is rate limiting requests; try again shortly")
		default:
			return fmt.Errorf("the Claude API returned HTTP %d: %w", apiErr.StatusCode, err)
		}
	}
	return fmt.Errorf("calling the Claude API: %w", err)
}

// offline answers without an LLM: live summary plus the best-matching documents.
func (a *Assistant) offline(ctx context.Context, req Request, hits []model.ScoredChunk, resp Response) (Response, error) {
	resp.Offline = true
	var b strings.Builder
	b.WriteString("The LLM is not configured, so this is a plain lookup. Set ANTHROPIC_API_KEY to get full answers.\n\n")
	if sum, err := a.insight.Summary(ctx); err == nil {
		fmt.Fprintf(&b, "**Network now:** %d of %d cells degraded, %d open anomalies (%d critical, %d major, %d minor).\n\n",
			sum.Degraded, sum.Cells, sum.OpenAnomalies["total"], sum.OpenAnomalies["critical"],
			sum.OpenAnomalies["major"], sum.OpenAnomalies["minor"])
	}
	if req.CellID > 0 {
		if d, err := a.insight.Cell(ctx, req.CellID, 1); err == nil {
			fmt.Fprintf(&b, "**%s** (%s) is %s. Latest: PRB %.1f%%, RRC success %.2f%%, drop rate %.2f%%, throughput %.1f Mbps.\n\n",
				d.Cell.Name, d.Cell.Site, d.Cell.Health, d.Cell.Latest.PRBUtil, d.Cell.Latest.RRCSuccess,
				d.Cell.Latest.DropRate, d.Cell.Latest.DLThroughput)
		}
	}
	if len(hits) > 0 {
		h := hits[0]
		content := h.Content
		if len(content) > 700 {
			content = content[:700] + "..."
		}
		fmt.Fprintf(&b, "**Most relevant document:** %s [%s]\n\n%s", h.Title, h.Source, content)
	}
	resp.Answer = b.String()
	return resp, nil
}
