package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Msg is one chat message. Content is a string, or []Part for text + images (vision).
type Msg struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
	Cache   bool   `json:"cache,omitempty"` // SkyrimNet [ cache ] breakpoint: end of a stable prefix
}

type Part struct {
	Type         string            `json:"type"`
	Text         string            `json:"text,omitempty"`
	ImageURL     *ImageURL         `json:"image_url,omitempty"`
	InputAudio   *InputAudio       `json:"input_audio,omitempty"` // 2.0.21: a clip for a model that listens
	CacheControl map[string]string `json:"cache_control,omitempty"`
}

// explicitCache: models that only cache with cache_control breakpoints (Anthropic, Gemini via OpenRouter).
// OpenAI, DeepSeek, Grok, Groq, Moonshot and local servers cache a repeated prefix on their own.
func explicitCache(model string) bool {
	m := strings.ToLower(model)
	return strings.Contains(m, "anthropic/") || strings.Contains(m, "claude") || strings.Contains(m, "google/gemini")
}

// wireMessages: the messages as sent; cache breakpoints become cache_control parts when the model needs them.
func wireMessages(msgs []Msg, model string) []map[string]any {
	useCC := C().PromptCaching && explicitCache(model)
	out := make([]map[string]any, len(msgs))
	for i, m := range msgs {
		var content any = m.Content
		if s, ok := m.Content.(string); ok && m.Cache && useCC {
			content = []Part{{Type: "text", Text: s, CacheControl: map[string]string{"type": "ephemeral"}}}
		}
		out[i] = map[string]any{"role": m.Role, "content": content}
	}
	return out
}

type InputAudio struct {
	Data   string `json:"data"` // base64
	Format string `json:"format"`
}

type ImageURL struct {
	URL string `json:"url"`
}

// forLog: the messages without image data (the log keeps "[image: N KB]").
func forLog(msgs []Msg) []Msg {
	out := make([]Msg, len(msgs))
	for i, m := range msgs {
		out[i] = m
		if parts, ok := m.Content.([]Part); ok {
			var b strings.Builder
			for _, p := range parts {
				if p.ImageURL != nil {
					fmt.Fprintf(&b, "[image: %d KB]\n", len(p.ImageURL.URL)*3/4/1024)
				} else if p.InputAudio != nil {
					fmt.Fprintf(&b, "[audio: %d KB]\n", len(p.InputAudio.Data)*3/4/1024)
				} else {
					b.WriteString(p.Text + "\n")
				}
			}
			out[i].Content = strings.TrimSpace(b.String())
		}
	}
	return out
}

// AICall is one logged request to an AI service (chat, speech-to-text or text-to-speech).
type AICall struct {
	ID        int64        `json:"id"`
	Time      time.Time    `json:"time"`
	Kind      string       `json:"kind"` // chat, decision, stt, tts
	Role      string       `json:"role"` // dialogue, actions, gamemaster, narration, reaction, test, stt, tts
	Provider  string       `json:"provider"`
	Model     string       `json:"model"`
	URL       string       `json:"url"`
	Request   []Msg        `json:"request,omitempty"`
	Input     string       `json:"input,omitempty"` // tts text / stt audio size
	Response  string       `json:"response"`
	Error     string       `json:"error,omitempty"`
	Status    int          `json:"status"`
	LatencyMS int64        `json:"latency_ms"`
	PromptTok int          `json:"prompt_tokens"`
	OutTok    int          `json:"completion_tokens"`
	CachedTok int          `json:"cached_tokens"`
	Cost      float64      `json:"cost,omitempty"`
	Who       string       `json:"who,omitempty"`     // the NPC(s) it was for
	Context   *ctxCallInfo `json:"context,omitempty"` // (2.2.37) how the dialogue context was compiled
}

var (
	callMu   sync.Mutex
	calls    []*AICall
	callID   int64
	callFile *os.File
	stats    = map[string]*ProviderStats{}
)

type ProviderStats struct {
	Calls     int            `json:"calls"`
	Errors    int            `json:"errors"`
	LastUsed  string         `json:"last_used"`
	TotalMS   int64          `json:"total_ms"`
	PromptTok int            `json:"prompt_tokens"`
	OutTok    int            `json:"completion_tokens"`
	CachedTok int            `json:"cached_tokens"`
	Cost      float64        `json:"cost"`
	Models    map[string]int `json:"models"`
}

func initCallLog() {
	name := filepath.Join(baseDir, "logs", "ai_calls-"+time.Now().Format("2006-01-02")+".jsonl")
	f, err := os.OpenFile(name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err == nil {
		callFile = f
	}
	// Today's earlier calls (after a restart) come back into the list.
	if b, err := os.ReadFile(name); err == nil {
		sc := bufio.NewScanner(bytes.NewReader(b))
		sc.Buffer(make([]byte, 1<<20), 8<<20)
		for sc.Scan() {
			var c AICall
			if json.Unmarshal(sc.Bytes(), &c) == nil {
				calls = append(calls, &c)
				if c.ID > callID {
					callID = c.ID
				}
			}
		}
		if len(calls) > 1000 {
			calls = calls[len(calls)-1000:]
		}
	}
}

// (1.31) the last AI call made on behalf of each speaker, so the Live feed can link
// a spoken line back to the request that produced it
var lastCallBy = map[string]int64{}

func lastCallFor(who string) int64 {
	callMu.Lock()
	defer callMu.Unlock()
	return lastCallBy[who]
}

func recordCall(c *AICall) {
	callMu.Lock()
	callID++
	c.ID = callID
	if c.Who != "" {
		lastCallBy[c.Who] = c.ID
		if v, ok := pendingCtx.LoadAndDelete(c.Who); ok && c.Kind == "chat" { // (2.2.37) the breakdown, with the real usage
			r := v.(*ctxReport)
			r.ActualTokens, r.CachedTokens, r.TotalMS = c.PromptTok, c.CachedTok, c.LatencyMS
			c.Context = &ctxCallInfo{Profile: string(r.Profile), Budget: r.Budget, Estimated: r.Estimated, Sections: r.Sections,
				Eligible: r.Eligible, Selected: len(r.Selected), Excluded: r.Excluded, Memories: r.Memories, Events: r.Events, CompileMS: r.CompileMS, Evicted: r.Evicted, Retrieval: r.Retrieval}
		}
	}
	calls = append(calls, c)
	if len(calls) > maxCallsKept { // (2.0.51) 4000 kept (was 1000); the dashboard shows them 1000 at a time
		calls = calls[len(calls)-maxCallsKept:]
	}
	s := stats[c.Provider]
	if s == nil {
		s = &ProviderStats{Models: map[string]int{}}
		stats[c.Provider] = s
	}
	s.Calls++
	if c.Error != "" {
		s.Errors++
	}
	s.LastUsed = c.Time.Format("15:04:05")
	s.TotalMS += c.LatencyMS
	s.PromptTok += c.PromptTok
	s.OutTok += c.OutTok
	s.CachedTok += c.CachedTok
	s.Cost += c.Cost
	s.Models[c.Model]++
	if callFile != nil {
		b, _ := json.Marshal(c)
		_, _ = callFile.Write(append(b, '\n'))
	}
	callMu.Unlock()
	docJSON(c)
	res := c.Response
	if c.Error != "" {
		res = "ERROR " + c.Error
	}
	docWrite("ai:"+c.Role, fmt.Sprintf("%s %s %dms -> %s", c.Provider, c.Model, c.LatencyMS, truncate(res, 300)))
	broadcast("call", c)
}

const maxCallsKept = 4000

func listCalls() []*AICall {
	callMu.Lock()
	defer callMu.Unlock()
	out := make([]*AICall, len(calls))
	copy(out, calls)
	return out
}

func providerStats() map[string]ProviderStats {
	callMu.Lock()
	defer callMu.Unlock()
	out := map[string]ProviderStats{}
	for k, v := range stats {
		c := *v
		c.Models = map[string]int{}
		for m, n := range v.Models {
			c.Models[m] = n
		}
		out[k] = c
	}
	return out
}

var httpClient = &http.Client{Timeout: 90 * time.Second}

// chat sends one chat completion for a SkyrimNet-style role (default, combat, meta, ...), using the role's
// next model in rotation.
func chat(role string, msgs []Msg, who string) (string, error) { return chatMin(role, msgs, who, 0) }

// chatMin (1.28): the same, with at least minTokens of room for the reply. The meta role is set to 100 tokens
// (SkyrimNet's value for its one-word picks), but quick bios, traits, schedules and names are JSON that needs
// far more: cut off at 100 tokens they came back as nothing, and were asked for again and again.
func chatMin(role string, msgs []Msg, who string, minTokens int) (string, error) {
	r, ok := C().Roles[role]
	if !ok {
		r = C().Roles["default"]
	}
	mt := r.MaxTokens
	if minTokens > 0 && mt > 0 && mt < minTokens {
		mt = minTokens
	}
	m := modelFor(role, r, who) // (2.0.71) one model per character: their prompt stays cached
	if r.Retries <= 0 && !r.JSONOutput {
		return chatWith(role, r.Provider, m, mt, r.TimeoutS, msgs, who)
	}
	// (2.2.38) a role with retries / structured output (IntelEngine): a failed call is tried again (not a
	// rejected key or a dead speaker), and a reply that should be JSON but isn't is asked for once more, saying
	// so; each failure is kept (with the provider and model) for the dashboard
	wantJSON := r.JSONOutput && msgsAskJSON(msgs)
	var out string
	var err error
	for try := 0; try <= max(r.Retries, 0); try++ {
		out, err = chatWith(role, r.Provider, m, mt, r.TimeoutS, msgs, who)
		if err != nil {
			noteRoleFailure(role, r.Provider, m.Name, who, err.Error())
			if strings.Contains(err.Error(), "API key") || strings.Contains(err.Error(), "no AI call") || strings.Contains(err.Error(), "AI is off") {
				return "", err
			}
			continue
		}
		if wantJSON && !json.Valid([]byte(looseJSON(out))) {
			noteRoleFailure(role, r.Provider, m.Name, who, "the reply wasn't valid JSON: "+truncate(out, 160))
			if try < max(r.Retries, 0) {
				msgs = append(append([]Msg(nil), msgs...), Msg{Role: "assistant", Content: out}, Msg{Role: "user", Content: "That wasn't valid JSON. Answer again with only the JSON object, nothing before or after it."})
				continue
			}
		}
		return out, nil
	}
	return out, err
}

// msgsAskJSON: the prompt asks for a JSON answer (structured output is only requested for those).
func msgsAskJSON(msgs []Msg) bool {
	for _, m := range msgs {
		if strings.Contains(fmt.Sprint(m.Content), "JSON") {
			return true
		}
	}
	return false
}

// roleFailure (2.2.38): a failed call of a role with retries / structured output, for the dashboard.
type roleFailure struct {
	Time     time.Time `json:"time"`
	Role     string    `json:"role"`
	Provider string    `json:"provider"`
	Model    string    `json:"model"`
	Who      string    `json:"who"`
	Why      string    `json:"why"`
}

var (
	roleFailMu sync.Mutex
	roleFails  []roleFailure
	// noJSONMode: provider|model pairs that rejected the structured-output parameter (asked without it after)
	noJSONMode = map[string]bool{}
)

func noteRoleFailure(role, provider, model, who, why string) {
	roleFailMu.Lock()
	defer roleFailMu.Unlock()
	roleFails = append(roleFails, roleFailure{time.Now(), role, provider, model, who, truncate(why, 300)})
	if len(roleFails) > 50 {
		roleFails = roleFails[len(roleFails)-50:]
	}
	if strings.Contains(why, "response_format") || strings.Contains(why, "json_object") {
		noJSONMode[provider+"|"+model] = true
	}
}

func roleFailures() []roleFailure {
	roleFailMu.Lock()
	defer roleFailMu.Unlock()
	return append([]roleFailure(nil), roleFails...)
}

func chatWith(role, provider string, m ModelParam, maxTokens, timeoutS int, msgs []Msg, who string) (string, error) {
	return chatWithS(role, provider, m, maxTokens, timeoutS, msgs, who, nil)
}

// chatStream (2.2.17): chat, with the reply streamed: onDelta gets the text so far as it arrives (so a line can be
// spoken the moment it's written). A provider that doesn't stream answers as usual and onDelta gets it whole.
func chatStream(role string, msgs []Msg, who string, onDelta func(sofar string)) (string, error) {
	r, ok := C().Roles[role]
	if !ok {
		r = C().Roles["default"]
	}
	m := modelFor(role, r, who)
	return chatWithS(role, r.Provider, m, r.MaxTokens, r.TimeoutS, msgs, who, onDelta)
}

func chatWithS(role, provider string, m ModelParam, maxTokens, timeoutS int, msgs []Msg, who string, onDelta func(string)) (string, error) {
	if err := aiGate(who); err != nil {
		return "", err
	}
	// (2.1.5) every AI call made for one person: someone who hasn't met or heard of the player gets "the
	// stranger" instead of the player's name (before, only their spoken replies were masked: their thoughts,
	// texts, decisions and memories still had the name)
	if id, ok := npcForWho(who); ok {
		// (2.1.9) no AI call at all for someone dead or unconscious
		if dead, out := speakerState(id); dead || out {
			return "", fmt.Errorf("%s is dead or unconscious: no AI call", who)
		}
		msgs = maskPlayerName(id, msgs)
	}
	p, ok := providerByID(provider)
	rec := &AICall{Time: time.Now(), Kind: "chat", Role: role, Provider: provider, Model: m.Name, Request: forLog(msgs), Who: who}
	if !ok {
		rec.Error = "unknown provider " + provider
		recordCall(rec)
		return "", errors.New(rec.Error)
	}
	key := providerKey(p)
	if p.NeedKey && key == "" {
		rec.Error = "no API key for " + p.Name + " (add it on the dashboard's API Keys page)"
		recordCall(rec)
		return "", errors.New(rec.Error)
	}
	body := map[string]any{"model": m.Name, "messages": wireMessages(msgs, m.Name)}
	if strings.HasPrefix(p.ID, "openrouter") {
		body["usage"] = map[string]any{"include": true} // returns cached tokens and cost
	}
	isOpenAI := p.ID == "openai" || strings.Contains(strings.ToLower(p.BaseURL), "api.openai.com")
	reasoning, effort := false, ""
	if isOpenAI {
		reasoning, effort = openAIReasoning(m.Name)
	}
	if m.Temperature > 0 && !reasoning {
		body["temperature"] = m.Temperature
	}
	switch {
	case isOpenAI && reasoning:
		// (2.0.51) GPT-5 / GPT-6: max_completion_tokens (reasoning counts toward it: some headroom), no
		// temperature, and the least thinking the model allows so NPCs answer quickly
		body["reasoning_effort"] = effort
		if maxTokens > 0 {
			body["max_completion_tokens"] = maxTokens + 1024
		}
	case isOpenAI:
		if maxTokens > 0 {
			body["max_completion_tokens"] = maxTokens
		}
	default:
		if maxTokens > 0 {
			body["max_tokens"] = maxTokens
		}
	}
	if onDelta != nil {
		body["stream"] = true
		if strings.HasPrefix(p.ID, "openrouter") || isOpenAI {
			body["stream_options"] = map[string]any{"include_usage": true}
		}
	}
	// (2.2.38) per-role options (IntelEngine): reasoning effort, and JSON output where the provider takes it
	if rc, ok := C().Roles[role]; ok {
		if rc.ReasoningEffort != "" {
			if strings.HasPrefix(p.ID, "openrouter") {
				body["reasoning"] = map[string]any{"effort": rc.ReasoningEffort}
			} else if isOpenAI && reasoning {
				body["reasoning_effort"] = rc.ReasoningEffort
			}
		}
		if rc.JSONOutput && onDelta == nil && (strings.HasPrefix(p.ID, "openrouter") || isOpenAI) && msgsAskJSON(msgs) {
			roleFailMu.Lock()
			off := noJSONMode[provider+"|"+m.Name]
			roleFailMu.Unlock()
			if !off {
				body["response_format"] = map[string]any{"type": "json_object"}
			}
		}
	}
	if p.ID == "deepseek" || strings.Contains(strings.ToLower(p.BaseURL), "api.deepseek.com") {
		// (2.0.51) DeepSeek's models think first by default (slow, and the thinking eats max_tokens): off
		body["thinking"] = map[string]any{"type": "disabled"}
	}
	url := strings.TrimRight(p.BaseURL, "/") + "/chat/completions"
	rec.URL = url
	bb, _ := json.Marshal(body)
	if timeoutS <= 0 {
		timeoutS = 75
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutS)*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(bb))
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if strings.HasPrefix(p.ID, "openrouter") {
		req.Header.Set("HTTP-Referer", "https://github.com/vicenet")
		req.Header.Set("X-Title", "ViceNet (GTA VI)")
	}
	t0 := time.Now()
	resp, err := httpClient.Do(req)
	rec.LatencyMS = time.Since(t0).Milliseconds()
	if err != nil {
		rec.Error = err.Error()
		recordCall(rec)
		return "", err
	}
	defer resp.Body.Close()
	rec.Status = resp.StatusCode
	if onDelta != nil && resp.StatusCode/100 == 2 && strings.Contains(resp.Header.Get("Content-Type"), "event-stream") {
		text, pt, ot, ct, cost, serr := readSSE(resp.Body, onDelta)
		rec.LatencyMS = time.Since(t0).Milliseconds()
		rec.PromptTok, rec.OutTok, rec.CachedTok, rec.Cost = pt, ot, ct, cost
		if serr != nil && strings.TrimSpace(text) == "" {
			rec.Error = "stream: " + serr.Error()
			recordCall(rec)
			return "", errors.New(rec.Error)
		}
		text = stripThinking(text)
		rec.Response = text
		recordCall(rec)
		return text, nil
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int     `json:"prompt_tokens"`
			CompletionTokens int     `json:"completion_tokens"`
			Cost             float64 `json:"cost"`
			Details          struct {
				CachedTokens int `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
			CacheHit int `json:"prompt_cache_hit_tokens"` // DeepSeek
		} `json:"usage"`
	}
	_ = json.Unmarshal(raw, &out)
	rec.PromptTok, rec.OutTok = out.Usage.PromptTokens, out.Usage.CompletionTokens
	rec.CachedTok = max(out.Usage.Details.CachedTokens, out.Usage.CacheHit)
	rec.Cost = out.Usage.Cost
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		why := "the API key was rejected"
		if key == "" {
			why = "no API key was sent"
		}
		rec.Error = fmt.Sprintf("%s: %s (HTTP %d: %s). Paste a valid %s key on the dashboard's API Keys page and press Test.", p.Name, why, resp.StatusCode, truncate(strings.TrimSpace(string(raw)), 200), p.Name)
		recordCall(rec)
		return "", errors.New(rec.Error)
	}
	if resp.StatusCode/100 != 2 || len(out.Choices) == 0 {
		rec.Error = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncate(string(raw), 600))
		recordCall(rec)
		return "", errors.New(rec.Error)
	}
	text := stripThinking(out.Choices[0].Message.Content)
	rec.Response = text
	recordCall(rec)
	if onDelta != nil {
		onDelta(text) // didn't stream: the whole reply at once
	}
	return text, nil
}

// readSSE (2.2.17): an OpenAI-style streamed reply ("data: {...}" lines, "data: [DONE]" at the end).
func readSSE(r io.Reader, onDelta func(string)) (text string, promptTok, outTok, cachedTok int, cost float64, err error) {
	var b strings.Builder
	sc := bufio.NewScanner(io.LimitReader(r, 4<<20))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		var ch struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int     `json:"prompt_tokens"`
				CompletionTokens int     `json:"completion_tokens"`
				Cost             float64 `json:"cost"`
				Details          struct {
					CachedTokens int `json:"cached_tokens"`
				} `json:"prompt_tokens_details"`
				CacheHit int `json:"prompt_cache_hit_tokens"`
			} `json:"usage"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(data), &ch) != nil {
			continue
		}
		if ch.Error != nil && ch.Error.Message != "" {
			err = errors.New(ch.Error.Message)
			break
		}
		if ch.Usage != nil {
			promptTok, outTok, cost = ch.Usage.PromptTokens, ch.Usage.CompletionTokens, ch.Usage.Cost
			cachedTok = max(ch.Usage.Details.CachedTokens, ch.Usage.CacheHit)
		}
		if len(ch.Choices) > 0 && ch.Choices[0].Delta.Content != "" {
			b.WriteString(ch.Choices[0].Delta.Content)
			onDelta(b.String())
		}
	}
	if e := sc.Err(); e != nil && err == nil {
		err = e
	}
	return b.String(), promptTok, outTok, cachedTok, cost, err
}

// ---------------------------------------------------------------- Decisions API (SkyrimNet's "decisions" role)
// POST {base}/decisions with a state object and typed questions; the answer is a choice with probabilities.
// Used for: who the player is talking to, who speaks next. On any failure the caller falls back.

type DecisionQuestion struct {
	Type         string            `json:"type"` // choice
	Criteria     map[string]string `json:"criteria"`
	Instructions string            `json:"instructions,omitempty"`
}

func decide(name string, state map[string]any, q DecisionQuestion, who string) (string, map[string]float64, error) {
	if err := aiGate(who); err != nil {
		return "", nil, err
	}
	r := C().Roles["decisions"]
	m := nextModel("decisions", r)
	p, ok := providerByID(r.Provider)
	stateText, _ := json.MarshalIndent(state, "", "  ")
	critText, _ := json.MarshalIndent(q.Criteria, "", "  ")
	if ok && !p.Decisions {
		// (2.0.54) any chat provider (OpenRouter, NVIDIA, Groq, OpenAI, a local server...): the decision is asked
		// as a chat completion that answers with the option key
		return decideViaChat(name, state, q, who, r, m, p)
	}
	rec := &AICall{Time: time.Now(), Kind: "decision", Role: "decisions", Provider: r.Provider, Model: m.Name, Who: who,
		Request: []Msg{{Role: "state", Content: string(stateText)}, {Role: "question " + name, Content: q.Instructions + "\n\ncriteria:\n" + string(critText)}}}
	if !ok {
		rec.Error = "unknown provider " + r.Provider
		recordCall(rec)
		return "", nil, errors.New(rec.Error)
	}
	key := providerKey(p)
	if p.NeedKey && key == "" {
		rec.Error = "no OpenRouter key for the Decisions API"
		recordCall(rec)
		return "", nil, errors.New(rec.Error)
	}
	body, _ := json.Marshal(map[string]any{"model": m.Name, "state": state, "questions": map[string]any{name: q}, "session_id": "vicenet"})
	url := strings.TrimRight(p.BaseURL, "/") + "/decisions"
	rec.URL = url
	t := r.TimeoutS
	if t <= 0 {
		t = 10
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(t)*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	t0 := time.Now()
	resp, err := httpClient.Do(req)
	rec.LatencyMS = time.Since(t0).Milliseconds()
	if err != nil {
		rec.Error = err.Error()
		recordCall(rec)
		return "", nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	rec.Status = resp.StatusCode
	var out struct {
		Answers map[string]struct {
			Type          string             `json:"type"`
			Choice        string             `json:"choice"`
			Confidence    float64            `json:"confidence"`
			Probabilities map[string]float64 `json:"probabilities"`
		} `json:"answers"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	_ = json.Unmarshal(raw, &out)
	rec.PromptTok, rec.OutTok = out.Usage.InputTokens, out.Usage.OutputTokens
	a, ok := out.Answers[name]
	if resp.StatusCode/100 != 2 || !ok || a.Choice == "" {
		rec.Error = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncate(string(raw), 400))
		recordCall(rec)
		return "", nil, errors.New(rec.Error)
	}
	rec.Response = fmt.Sprintf("choice: %s (confidence %.2f)", a.Choice, a.Confidence)
	recordCall(rec)
	return a.Choice, a.Probabilities, nil
}

// Reasoning models sometimes return their thinking inline.
func stripThinking(s string) string {
	for {
		i := strings.Index(s, "<think>")
		if i < 0 {
			break
		}
		j := strings.Index(s[i:], "</think>")
		if j < 0 {
			s = s[:i]
			break
		}
		s = s[:i] + s[i+j+len("</think>"):]
	}
	return strings.TrimSpace(s)
}

// listModels asks a provider for its model list (GET /models).
func listModels(pid string) ([]string, error) {
	p, ok := providerByID(pid)
	if !ok {
		return nil, errors.New("unknown provider")
	}
	base := p.BaseURL
	if p.Decisions {
		base = "https://openrouter.ai/api/v1"
	}
	req, _ := http.NewRequest("GET", strings.TrimRight(base, "/")+"/models", nil)
	if k := providerKey(p); k != "" {
		req.Header.Set("Authorization", "Bearer "+k)
	}
	cl := &http.Client{Timeout: 20 * time.Second}
	resp, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(out.Data))
	for _, d := range out.Data {
		ids = append(ids, d.ID)
	}
	return ids, nil
}
