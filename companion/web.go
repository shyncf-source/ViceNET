package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

//go:embed web
var webFS embed.FS

var apiDoc = func() string {
	b, _ := webFS.ReadFile("web/API.md")
	return string(b)
}()

var portInUse atomic.Int64

func activePort(c Config) int {
	if p := portInUse.Load(); p != 0 {
		return int(p)
	}
	return c.Port
}

func runWeb() {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(webFS, "web")
	fsrv := http.FileServer(http.FS(sub))
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store") // (2.0.17) a new ViceNet always shows its new dashboard
		fsrv.ServeHTTP(w, r)
	}))
	api(mux)
	apiV1(mux)
	webV2(mux)
	webV3(mux)
	webTodo(mux)
	webTTS(mux)
	webPocket(mux)        // (2.1.14)
	webVoiceDelete(mux)   // (2.1.15)
	webPairedCatalog(mux) // (2.1.16)
	webLocomotion(mux)    // (2.2.26)
	webSocial(mux)        // (2.2.28)
	webDialogueTraces(mux)
	webMemFilter(mux)     // (2.2.40) memory eligibility and the opt-in cleanup
	webPlayerReplies(mux) // (2.2.40) every line you said to someone, answered or why not
	webWorkingMemory(mux)
	webVehSpawn(mux) // (2.2.29)
	webRelProgress(mux)
	webSituations(mux)
	webOffers(mux)
	webWorkplace(mux)
	webStealth(mux) // (2.2.31)
	webCarFollow(mux)
	webLivingWorld(mux)  // (2.1.21)
	webAPIMods(mux)      // (2.1.22) every mod using the API, on the Plugin Hub
	webAPIModPage(mux)   // (2.1.28) one page per mod: what it added, with YAML and tests
	webIntelStories(mux) // (2.1.31) the IntelEngine page: stories, live state, controls
	webDebugSpawn(mux)   // (2.1.33) the Debug page: status, spawn peds and vehicles
	webClothing(mux)     // (2.1.23) Game Assets > Clothing
	loadKnownMods()
	phoneAPI(mux)
	registerI18n(mux) // (2.0.76) languages
	voiceAccountAPI(mux)
	voiceCatalogAPI(mux) // (2.0.15)
	callStatsAPI(mux)    // (2.0.17)
	playerBioAPI(mux)
	npcClearAPI(mux) // (2.1.12)
	translatorAPI(mux)
	traitsAPI(mux)
	homeWorkAPI(mux) // (2.1.59)
	staffAPI(mux)    // (2.1.60)
	setupAPI(mux)
	base := C().Port
	for p := base; p < base+10; p++ {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
		if err != nil {
			continue
		}
		portInUse.Store(int64(p))
		logf("dashboard: http://localhost:%d", p)
		publish("system", "", fmt.Sprintf("Dashboard running at http://localhost:%d", p), nil)
		uiDirty()
		srv := &http.Server{Handler: dashboardManual(mux), ReadHeaderTimeout: 10 * time.Second}
		if err := srv.Serve(ln); err != nil {
			logf("dashboard stopped: %v", err)
		}
		return
	}
	logf("dashboard: ports %d-%d are all taken", base, base+9)
}

// dashboardManual (2.0.15): anything you click on the dashboard (a POST from the dashboard page in your browser)
// runs its AI calls even while the game is paused or closed; only the game's own background calls wait.
func dashboardManual(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// (2.0.17) any POST/PUT/DELETE to the dashboard's own API (everything but the mod API, /api/v1) counts as
		// you clicking something, whatever headers the browser sends
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !strings.HasPrefix(r.URL.Path, "/api/v1/") {
			manualAI.Add(1)
			defer manualAI.Add(-1)
		}
		h.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if rv := reflect.ValueOf(v); v == nil || (rv.Kind() == reflect.Slice && rv.IsNil()) {
		_, _ = w.Write([]byte("[]\n")) // an empty list, never null (the 1.3.0 Events page broke on null)
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

func readJSON(r *http.Request, v any) error {
	defer r.Body.Close()
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<20)).Decode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	w.WriteHeader(code)
	writeJSON(w, map[string]string{"error": msg})
}

func mask(k string) string {
	k = strings.TrimSpace(k)
	if k == "" {
		return ""
	}
	if len(k) <= 8 {
		return "••••"
	}
	return "••••" + k[len(k)-4:]
}

func isMasked(s string) bool { return strings.Contains(s, "••••") }

type pedView struct {
	Ped
	Name           string   `json:"name"`
	Persona        string   `json:"persona"`
	Dist           float64  `json:"dist"`
	State          string   `json:"state"`
	Voice          string   `json:"voice"`
	GameVoice      string   `json:"game_voice"`
	Following      bool     `json:"following"`
	Guard          bool     `json:"guard"`
	Lines          int      `json:"lines"`
	Key            string   `json:"key"`
	Group          string   `json:"group"`
	Police         bool     `json:"police"`
	HasBio         bool     `json:"has_bio"`
	Items          []string `json:"items"`
	PersistentChar bool     `json:"persistent_char"`
}

func nearbyView() []pedView {
	s := currentWorld()
	if s == nil {
		return []pedView{}
	}
	out := []pedView{}
	for _, p := range s.Peds {
		if !p.Human {
			continue
		}
		getNPC(p.ID)
		n := npcSnapshot(p.ID)
		gv := voiceHex(n) // 1.14: ViceNet's stable voice id, not the game's changing value
		out = append(out, pedView{Ped: p, Name: n.Name, Persona: describePersona(n), Dist: s.distToPlayer(p), State: pedState(p),
			Voice: func() string { v, _ := effectiveVoice(n); return v }(), GameVoice: gv, Following: n.Following, Guard: n.Guard, Lines: len(n.History), Key: n.Key, Group: n.Group,
			Police: n.Police, HasBio: n.Bio != nil, Items: n.Items, PersistentChar: n.Persistent})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Dist < out[j].Dist })
	return out
}

func stateView() map[string]any {
	c := C()
	s := currentWorld()
	m := map[string]any{
		"version": version, "connected": isConnected(), "game_state": gameState(), "ai_on": c.AIOn, "story": storyStatus(), "native_hud": nativeHUDStatus(), "viper": viperStatus(), "game_mem": mapMem(), "vanilla_text": vanillaTextStatus(), "speech_curve": speechCurveText(), "phone_unread": unreadTotal(), "port": activePort(c),
		"game_build": gameInfo.Version, "hook_version": gameInfo.Hook,
	}
	if s != nil {
		w, _ := weatherNow(s) // (2.0.88)
		m["world"] = map[string]any{
			"time": clockText(s), "weather": w, "weather_next": weatherName(s.Weather.Next),
			"temperature": temperatureText(s, w), "location": describeLocation(s.Player.X, s.Player.Y, s.Player.Interior),
			"player": playerText(s), "x": s.Player.X, "y": s.Player.Y, "z": s.Player.Z, "age_ms": time.Since(s.At).Milliseconds(),
		}
		m["context"] = worldContext(s)
	}
	r := c.Roles["default"]
	p, _ := providerByID(r.Provider)
	m["dialogue_provider"] = p.Name
	m["dialogue_model"] = roleSummary(r)
	m["needs_key"] = !roleUsable("default")
	m["tts"] = ttsLabel(c.TTSEngine)
	m["log_dir"] = docDir
	m["session"] = docSession
	m["player_name"] = playerName()
	m["player_items"] = c.PlayerItems
	m["omnisight"], _ = sceneDescription()
	m["nearby"] = len(nearbyView())
	m["calls"] = len(listCalls())
	return m
}

func api(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, stateView()) })
	mux.HandleFunc("GET /api/feed", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, feedSnapshot()) })
	mux.HandleFunc("GET /api/log", func(w http.ResponseWriter, r *http.Request) {
		logMu.Lock()
		defer logMu.Unlock()
		writeJSON(w, logTail)
	})
	mux.HandleFunc("GET /api/stream", func(w http.ResponseWriter, r *http.Request) {
		fl, ok := w.(http.Flusher)
		if !ok {
			fail(w, 500, "no streaming")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		ch := subscribe()
		defer unsubscribe(ch)
		ping := time.NewTicker(15 * time.Second)
		defer ping.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case b := <-ch:
				fmt.Fprintf(w, "data: %s\n\n", b)
				fl.Flush()
			case <-ping.C:
				fmt.Fprint(w, ": ping\n\n")
				fl.Flush()
			}
		}
	})

	mux.HandleFunc("GET /api/meetups", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, npcMeetups()) })

	// AI calls
	mux.HandleFunc("GET /api/calls", func(w http.ResponseWriter, r *http.Request) {
		list := listCalls()
		type row struct {
			ID        int64     `json:"id"`
			Time      time.Time `json:"time"`
			Kind      string    `json:"kind"`
			Role      string    `json:"role"`
			Provider  string    `json:"provider"`
			Model     string    `json:"model"`
			Who       string    `json:"who"`
			LatencyMS int64     `json:"latency_ms"`
			Status    int       `json:"status"`
			Error     string    `json:"error"`
			Tokens    int       `json:"tokens"`
			Preview   string    `json:"preview"`
			Cost      float64   `json:"cost"`
		}
		// (2.0.51) newest first, 1000 at a time: ?offset=1000 for the next page
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 || limit > 1000 {
			limit = 1000
		}
		if offset < 0 {
			offset = 0
		}
		w.Header().Set("X-Total-Count", strconv.Itoa(len(list)))
		out := make([]row, 0, limit)
		for i := len(list) - 1 - offset; i >= 0 && len(out) < limit; i-- {
			c := list[i]
			prev := c.Response
			if c.Error != "" {
				prev = c.Error
			}
			out = append(out, row{c.ID, c.Time, c.Kind, c.Role, c.Provider, c.Model, c.Who, c.LatencyMS, c.Status, c.Error, c.PromptTok + c.OutTok, truncate(prev, 140), c.Cost})
		}
		writeJSON(w, out)
	})
	modelTierRoutes(mux)
	roleTierRoutes(mux) // (2.1.37) recommended models per role
	mux.HandleFunc("GET /api/calls/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		for _, c := range listCalls() {
			if c.ID == id {
				writeJSON(w, c)
				return
			}
		}
		fail(w, 404, "not found")
	})

	// Providers, keys, roles
	mux.HandleFunc("GET /api/providers", func(w http.ResponseWriter, r *http.Request) {
		c := C()
		cfgMu.RLock()
		ps := make([]Provider, len(cfg.Providers))
		copy(ps, cfg.Providers)
		cfgMu.RUnlock()
		used := map[string][]string{}
		for role, rr := range c.Roles {
			used[rr.Provider] = append(used[rr.Provider], role)
		}
		if c.STTProvider != "" {
			used[c.STTProvider] = append(used[c.STTProvider], "speech-to-text")
		}
		if c.TTSEngine == "openai" {
			used[c.TTSProvider] = append(used[c.TTSProvider], "text-to-speech")
		}
		for k := range used {
			sort.Strings(used[k])
		}
		for i := range ps {
			ps[i].APIKey = mask(ps[i].APIKey)
		}
		type roleView struct {
			Name    string `json:"name"`
			Label   string `json:"label"`
			UsedFor string `json:"used_for"`
			InUse   bool   `json:"in_use"`
			Role
			Default Role `json:"default"`
			Usable  bool `json:"usable"`
		}
		var roles []roleView
		for _, d := range roleDefs {
			roles = append(roles, roleView{d.Name, d.Label, d.UsedFor, d.Used, c.Roles[d.Name], d.Default, roleUsable(d.Name)})
		}
		writeJSON(w, map[string]any{"providers": ps, "used": used, "stats": providerStats(), "roles": roles,
			"stt": map[string]string{"provider": c.STTProvider, "model": c.STTModel, "language": c.STTLanguage},
			"tts": map[string]any{"engine": c.TTSEngine, "provider": c.TTSProvider, "model": c.TTSModel,
				"inworld_model": c.InworldModel, "elevenlabs_model": c.ElevenLabsModel, "gemini_model": geminiModel(c), "cloning": c.VoiceCloning, "prefer_bank": c.PreferBankVoice, "qwen3tts_language": c.Qwen3TTSLanguage, "qwen3tts_model": c.Qwen3TTSModel,
				"has_key": map[string]bool{"inworld": ttsKey("inworld") != "", "elevenlabs": ttsKey("elevenlabs") != "", "openai": ttsKey("openai") != "", "gemini": geminiKey() != ""}},
			"elevenlabs_key": mask(c.ElevenLabsKey)})
	})
	mux.HandleFunc("POST /api/providers/{id}", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			BaseURL *string `json:"base_url"`
			APIKey  *string `json:"api_key"`
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		id := r.PathValue("id")
		found := false
		updateConfig(func(c *Config) {
			for i := range c.Providers {
				if c.Providers[i].ID == id {
					found = true
					if in.BaseURL != nil && strings.TrimSpace(*in.BaseURL) != "" {
						c.Providers[i].BaseURL = strings.TrimSpace(*in.BaseURL)
					}
					if in.APIKey != nil && !isMasked(*in.APIKey) {
						c.Providers[i].APIKey = cleanKey(*in.APIKey)
					}
				}
			}
		})
		if !found {
			fail(w, 404, "unknown provider")
			return
		}
		publish("system", "", "Provider settings saved: "+id, nil)
		writeJSON(w, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/providers/{id}/test", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Model string `json:"model"`
		}
		_ = readJSON(r, &in)
		id := r.PathValue("id")
		model := in.Model
		if model == "" {
			for _, rr := range C().Roles {
				if rr.Provider == id && len(rr.Models) > 0 {
					model = rr.Models[0].Name
				}
			}
		}
		if model == "" { // (2.0.51) no role uses it yet: its budget model
			if t, ok := tiersFor(id, "chat"); ok && len(t.Tiers) > 0 && t.Tiers[0].Model != openRouterBudget {
				model = t.Tiers[0].Model
			}
		}
		if model == "" {
			fail(w, 400, "pick a model first")
			return
		}
		if p, ok := providerByID(id); ok && p.Decisions && !p.Chat {
			// the Decisions API has no chat endpoint: ask it a decision
			ch, _, err := decide("test", map[string]any{"line": "Officer, I swear I didn't see the red light."}, DecisionQuestion{Type: "choice",
				Criteria: map[string]string{"cop": "the speaker is talking to a police officer", "friend": "the speaker is talking to a friend"}}, "test")
			if err != nil {
				fail(w, 502, err.Error())
				return
			}
			writeJSON(w, map[string]string{"reply": "Decisions API OK (choice: " + ch + ")"})
			return
		}
		// "test" passes the game-state gate: a test from the dashboard runs with the game paused or closed
		out, err := chatWith("test", id, ModelParam{Name: model}, 20, 30, []Msg{{Role: "user", Content: "Reply with exactly: ViceNet OK"}}, "test")
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		writeJSON(w, map[string]string{"reply": out})
	})
	mux.HandleFunc("GET /api/providers/{id}/models", func(w http.ResponseWriter, r *http.Request) {
		m, err := listModels(r.PathValue("id"))
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		sort.Strings(m)
		writeJSON(w, m)
	})
	mux.HandleFunc("POST /api/roles/reset", func(w http.ResponseWriter, r *http.Request) {
		updateConfig(func(c *Config) { c.Roles = defaultRoles() })
		writeJSON(w, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/roles/{role}/test", func(w http.ResponseWriter, r *http.Request) {
		role := r.PathValue("role")
		if role == "decisions" {
			ch, _, err := decide("test", map[string]any{"line": "Officer, I swear I didn't see the red light."}, DecisionQuestion{Type: "choice",
				Criteria: map[string]string{"cop": "the speaker is talking to a police officer", "friend": "the speaker is talking to a friend"}}, "test")
			if err != nil {
				fail(w, 502, err.Error())
				return
			}
			writeJSON(w, map[string]string{"reply": "choice: " + ch})
			return
		}
		out, err := chat(role, []Msg{{Role: "user", Content: "Reply with exactly: ViceNet OK"}}, "test") // "test" passes the game-state gate
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		writeJSON(w, map[string]string{"reply": out})
	})
	mux.HandleFunc("POST /api/roles", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Roles         map[string]Role   `json:"roles"`
			STT           map[string]string `json:"stt"`
			TTS           map[string]string `json:"tts"`
			ElevenLabsKey *string           `json:"elevenlabs_key"`
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		updateConfig(func(c *Config) {
			for k, v := range in.Roles {
				if _, ok := c.Roles[k]; ok && v.Provider != "" && len(v.Models) > 0 {
					v.Model, v.Temperature = "", 0
					c.Roles[k] = v
				}
			}
			if in.STT != nil {
				c.STTProvider, c.STTModel, c.STTLanguage = in.STT["provider"], in.STT["model"], in.STT["language"]
			}
			if in.TTS != nil {
				if e := in.TTS["engine"]; e != "" {
					c.TTSEngine = e
				}
				c.TTSProvider, c.TTSModel = in.TTS["provider"], in.TTS["model"]
			}
			if in.ElevenLabsKey != nil && !isMasked(*in.ElevenLabsKey) {
				c.ElevenLabsKey = strings.TrimSpace(*in.ElevenLabsKey)
			}
		})
		writeJSON(w, map[string]bool{"ok": true})
	})

	// Settings (everything except providers / roles)
	mux.HandleFunc("GET /api/settings", func(w http.ResponseWriter, r *http.Request) {
		c := C()
		c.Providers = nil
		c.ElevenLabsKey = mask(c.ElevenLabsKey)
		c.HFToken = mask(c.HFToken)
		writeJSON(w, c)
	})
	mux.HandleFunc("POST /api/settings", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]json.RawMessage
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		// Only plain settings; providers, roles, keys and maps have their own endpoints.
		for _, k := range []string{"providers", "roles", "actions", "script_labels", "voice_overrides", "elevenlabs_key", "hf_token", "disabled_natives", "plugins"} {
			delete(in, k)
		}
		b, _ := json.Marshal(in)
		var err error
		updateConfig(func(c *Config) {
			if _, ok := in["retr_bias"]; ok {
				c.RetrBias = nil // (2.2.39) replaced, not merged: a lean taken out is gone
			}
			err = json.Unmarshal(b, c)
		})
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		if _, ok := in["formation"]; ok || in["formation_spacing"] != nil || in["companion_pace"] != nil || in["companions_fight"] != nil || in["keep_passenger_seat"] != nil || in["companion_catch_up_m"] != nil || in["companions_draw_guns"] != nil || in["back_guns"] != nil || in["outside_seats"] != nil || in["companions_car_shoot"] != nil || in["companion_combat_nav"] != nil || in["combat_leash_m"] != nil || in["combat_back_m"] != nil || in["cops_target_companions"] != nil {
			sendFormation() // (2.0.19)
		}
		writeJSON(w, map[string]bool{"ok": true})
	})

	// People, events, scripts
	mux.HandleFunc("GET /api/npcs", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"nearby": nearbyView(), "known": allNPCs()})
	})
	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		type ev struct {
			Event
			Ago    string `json:"ago"`
			Active bool   `json:"active"`
		}
		out := []ev{}
		for _, e := range allEvents() {
			out = append(out, ev{e, ago(e.Time), time.Now().Before(e.Expires)})
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("GET /api/scripts", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, scriptList()) })
	mux.HandleFunc("POST /api/scripts/label", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Hash, Label string }
		if readJSON(r, &in) != nil || in.Hash == "" {
			fail(w, 400, "bad request")
			return
		}
		updateConfig(func(c *Config) {
			if strings.TrimSpace(in.Label) == "" {
				delete(c.ScriptLabels, strings.ToUpper(in.Hash))
			} else {
				c.ScriptLabels[strings.ToUpper(in.Hash)] = strings.TrimSpace(in.Label)
			}
		})
		writeJSON(w, map[string]bool{"ok": true})
	})

	// Voices
	// 1.15.1: voices designed from speech styles, and who shares each one
	mux.HandleFunc("GET /api/nativeui", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, nativeUIStatus()) })
	mux.HandleFunc("GET /api/apps", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, appStatus()) }) // (2.0.28)
	mux.HandleFunc("GET /api/voices/designed", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"voices": designedTable(), "engine": C().TTSEngine})
	})
	mux.HandleFunc("POST /api/character/schedule", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Key string }
		if json.NewDecoder(r.Body).Decode(&in) != nil || in.Key == "" {
			http.Error(w, "need key", 400)
			return
		}
		withNPC(in.Key, func(x *NPC) {
			if x.Bio != nil {
				x.Bio.Schedule = nil
			}
			if x.Quick != nil {
				x.Quick.Schedule = nil
			}
		})
		if err := writeSchedule(in.Key); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /api/voices/library/preview", func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		dvMu.Lock()
		path := ""
		for _, v := range dvVoices {
			if v.VoiceID == id {
				path = v.Preview
			}
		}
		dvMu.Unlock()
		if path == "" || !strings.HasPrefix(filepath.Clean(path), filepath.Clean(voicesDir())) {
			http.Error(w, "no preview", 404)
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		http.ServeFile(w, r, path)
	})
	mux.HandleFunc("POST /api/voices/designed/forget", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Provider, Key string }
		if json.NewDecoder(r.Body).Decode(&in) != nil || in.Key == "" {
			http.Error(w, "need provider and key", 400)
			return
		}
		forgetDesigned(firstNonEmpty(in.Provider, C().TTSEngine), in.Key)
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /api/voices", func(w http.ResponseWriter, r *http.Request) {
		c := C()
		writeJSON(w, map[string]any{"engine": c.TTSEngine, "installed": sapiInstalled(),
			"male": c.MaleVoices, "female": c.FemaleVoices, "default_male": defaultVoicePool(true), "default_female": defaultVoicePool(false),
			"narrator": c.NarratorVoice, "table": voiceTable(), "volume": c.Volume})
	})
	mux.HandleFunc("POST /api/voices", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Male      []string          `json:"male"`
			Female    []string          `json:"female"`
			Narrator  *string           `json:"narrator"`
			Overrides map[string]string `json:"overrides"`
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		clean := func(l []string) []string {
			var o []string
			for _, s := range l {
				if s = strings.TrimSpace(s); s != "" {
					o = append(o, s)
				}
			}
			return o
		}
		updateConfig(func(c *Config) {
			if in.Male != nil {
				c.MaleVoices = clean(in.Male)
			}
			if in.Female != nil {
				c.FemaleVoices = clean(in.Female)
			}
			if in.Narrator != nil {
				c.NarratorVoice = strings.TrimSpace(*in.Narrator)
			}
			for k, v := range in.Overrides {
				if v == "" {
					delete(c.VoiceOverrides, k)
				} else {
					c.VoiceOverrides[k] = v
				}
			}
		})
		writeJSON(w, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/voices/test", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Voice, Text string }
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		if in.Text == "" {
			in.Text = "Yo, welcome to Vice City. You lost or something?"
		}
		if in.Voice == "" && C().TTSEngine == "qwen3tts" { // (2.0.71) a clone of a reference you have
			if sk := qwenFirstReference(); sk != "" {
				in.Voice = "qref:" + sk
			} else {
				fail(w, 409, "Qwen3-TTS clones from reference recordings, and there are none yet: talk to someone in game (ViceNet records a sample), or add a WAV on the Voices & Cloning page")
				return
			}
		}
		var pcm *PCM
		err := manually(func() error { var e error; pcm, e = synthesize(in.Text, in.Voice); return e })
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		go playTest(pcm, C().Volume)
		writeJSON(w, map[string]any{"seconds": pcm.Duration().Seconds()})
	})

	// Emotes
	mux.HandleFunc("GET /api/emotes/log", func(w http.ResponseWriter, r *http.Request) {
		l := emoteSearches()
		for i, j := 0, len(l)-1; i < j; i, j = i+1, j-1 {
			l[i], l[j] = l[j], l[i]
		}
		writeJSON(w, l)
	})
	mux.HandleFunc("GET /api/emotes/search", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, searchEmotes(r.URL.Query().Get("q"), r.URL.Query().Get("female") == "", 25))
	})
	mux.HandleFunc("GET /api/emotes/list", func(w http.ResponseWriter, r *http.Request) {
		type row struct {
			Hash  string `json:"hash"`
			Group string `json:"group"`
			Name  string `json:"name"`
		}
		out := make([]row, 0, len(emoteRows))
		for _, e := range emoteRows {
			out = append(out, row{fmt.Sprintf("0x%08X", e.Hash), emoteGroups[e.Group], e.Name})
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("POST /api/emotes/play", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ ID, Query string }
		if readJSON(r, &in) != nil || in.ID == "" {
			fail(w, 400, "bad request")
			return
		}
		n := npcSnapshot(in.ID)
		go playEmote(in.ID, n.Name, "(dashboard test)", in.Query, n.Male, 10*time.Second)
		writeJSON(w, map[string]bool{"ok": true})
	})

	// Conversations (AI + vanilla lines)
	mux.HandleFunc("GET /api/dialogue", func(w http.ResponseWriter, r *http.Request) {
		l := dialogueLog()
		for i, j := 0, len(l)-1; i < j; i, j = i+1, j-1 {
			l[i], l[j] = l[j], l[i]
		}
		writeJSON(w, l)
	})

	// Omnisight
	mux.HandleFunc("GET /api/omnisight", func(w http.ResponseWriter, r *http.Request) {
		omniMu.Lock()
		defer omniMu.Unlock()
		age := -1.0
		if !omniAt.IsZero() {
			age = time.Since(omniAt).Seconds()
		}
		writeJSON(w, map[string]any{"description": omniDesc, "age_s": age, "error": omniErr, "has_image": len(omniJPEG) > 0,
			"interval": C().OmnisightInterval, "usable": roleUsable("vision")})
	})
	mux.HandleFunc("GET /api/omnisight/latest.jpg", func(w http.ResponseWriter, r *http.Request) {
		omniMu.Lock()
		b := omniJPEG
		omniMu.Unlock()
		if len(b) == 0 {
			fail(w, 404, "no screenshot yet")
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(b)
	})
	mux.HandleFunc("POST /api/omnisight/now", func(w http.ResponseWriter, r *http.Request) {
		omnisightNow()
		writeJSON(w, map[string]bool{"ok": true})
	})

	// Character bios
	mux.HandleFunc("GET /api/character", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, npcSnapshot(r.URL.Query().Get("key")))
	})
	mux.HandleFunc("POST /api/character/bio", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Key string
			Bio Bio
		}
		if readJSON(r, &in) != nil || in.Key == "" {
			fail(w, 400, "bad request")
			return
		}
		in.Bio.Generated, in.Bio.Source = time.Now(), "edited"
		withNPC(in.Key, func(n *NPC) {
			b := in.Bio
			if old := n.Bio; old != nil { // fields the editor doesn't show stay
				if b.Address == nil {
					b.Address = old.Address
				}
				b.DateOfBirth = firstNonEmpty(b.DateOfBirth, old.DateOfBirth)
				b.PedType = firstNonEmpty(b.PedType, old.PedType)
				b.FullName = firstNonEmpty(b.FullName, old.FullName)
				b.Looks, b.Tattoos, b.Clothing = firstNonEmpty(b.Looks, old.Looks), firstNonEmpty(b.Tattoos, old.Tattoos), firstNonEmpty(b.Clothing, old.Clothing)
			}
			if b.DateOfBirth != "" {
				n.DOB = b.DateOfBirth
			}
			n.Bio = &b
		})
		saveNPCStore()
		writeJSON(w, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/character/generate", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Key, Extra string
			NewAddress bool `json:"new_address"`
		}
		if readJSON(r, &in) != nil || in.Key == "" {
			fail(w, 400, "bad request")
			return
		}
		var b *Bio
		err := manually(func() error { var e error; b, e = generateBioOpts(in.Key, in.Extra, in.NewAddress); return e })
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		writeJSON(w, b)
	})
	mux.HandleFunc("POST /api/character/memories", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Key      string
			Memories []string
			Items    []string
		}
		if readJSON(r, &in) != nil || in.Key == "" {
			fail(w, 400, "bad request")
			return
		}
		withNPC(in.Key, func(n *NPC) {
			if in.Memories != nil {
				n.Memories = in.Memories
			}
			if in.Items != nil {
				n.Items = in.Items
			}
		})
		saveNPCStore()
		writeJSON(w, map[string]bool{"ok": true})
	})

	// Player items
	mux.HandleFunc("POST /api/player", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Items []string
			Name  *string
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		updateConfig(func(c *Config) {
			if in.Items != nil {
				c.PlayerItems = in.Items
			}
			if in.Name != nil {
				c.PlayerName = *in.Name
			}
		})
		writeJSON(w, map[string]bool{"ok": true})
	})

	// Do things
	mux.HandleFunc("POST /api/gm/trigger", func(w http.ResponseWriter, r *http.Request) {
		triggerGameMaster()
		writeJSON(w, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/talk", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ ID, Text string }
		if readJSON(r, &in) != nil || in.ID == "" || in.Text == "" {
			fail(w, 400, "bad request")
			return
		}
		playerSays(in.ID, in.Text, "dashboard")
		writeJSON(w, map[string]bool{"ok": true})
	})
}
