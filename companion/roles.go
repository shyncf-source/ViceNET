package main

import (
	"hash/fnv"
	"strings"
	"sync"
)

// SkyrimNet's LLM roles ("variants") and its OpenRouter "Balanced" preset (model-presets/presets/
// openrouter-default.yaml in FatelessAI/SkyrimNet-GamePlugin) as the defaults: same role names, same models,
// same temperatures and token caps, the same rotation (each call uses the next model of the list).

type RoleDef struct {
	Name    string
	Label   string
	UsedFor string
	Default Role
	Used    bool // does ViceNet call it yet
}

var roleDefs = []RoleDef{
	{"default", "Dialogue (default)", "What NPCs say to you and to each other, Game Master scenes, narration, witness reactions.",
		Role{Provider: "openrouter", Models: []ModelParam{{"google/gemma-4-31b-it", 1.0}, {"deepseek/deepseek-v3.2", 0.7}}, MaxTokens: 4096}, true},
	{"combat", "Combat", "Dialogue while the speaker or the player is fighting, shooting or wanted: short and urgent.",
		Role{Provider: "openrouter", Models: []ModelParam{{"google/gemma-4-26b-a4b-it", 1.0}, {"google/gemma-4-31b-it", 1.0}, {"deepseek/deepseek-v4.1-flash", 1.0}}, MaxTokens: 2000}, true},
	{"meta", "Meta", "Small helper calls: picking the best emote from the search results, mood.",
		Role{Provider: "openrouter", Models: []ModelParam{{"deepseek/deepseek-v4.1-flash", 0.8}, {"deepseek/deepseek-v4-flash", 0.7}}, MaxTokens: 100}, true},
	{"action_evaluation", "Action evaluation", "Picks an NPC's action after its line when Embedded actions is off.",
		Role{Provider: "openrouter", Models: []ModelParam{{"google/gemma-4-31b-it", 1.0}, {"deepseek/deepseek-v3.2", 0.7}}, MaxTokens: 500}, true},
	{"gamemaster_evaluation", "Game Master", "Decides whether a scene starts between people nearby and what it's about.",
		Role{Provider: "openrouter", Models: []ModelParam{{"meta-llama/llama-3.3-70b-instruct", 0.8}}, MaxTokens: 256, TimeoutS: 30}, true},
	{"memory", "Memory", "Turns finished conversations into lasting first-person memories.",
		Role{Provider: "openrouter", Models: []ModelParam{{"qwen/qwen3-235b-a22b-2507", 0.7}}, MaxTokens: 4000, TimeoutS: 60}, true},
	{"CharacterProfileGeneration", "Character profiles", "Writes each NPC's bio (summary, personality, background, speech style...).",
		Role{Provider: "openrouter", Models: []ModelParam{{"qwen/qwen3-235b-a22b-2507", 0.7}}, MaxTokens: 10000, TimeoutS: 300}, true},
	{"vision", "Vision (Omnisight)", "Describes the game screenshot so NPCs know what the place looks like.",
		Role{Provider: "openrouter", Models: []ModelParam{{"google/gemma-4-26b-a4b-it", 0.7}}, MaxTokens: 4000}, true},
	{"listening", "Listening (voice import)", "Listens to a voice from your Inworld / ElevenLabs account when you import it and says what it sounds like (sex, age, accent, character). Needs a model that takes audio: Gemini on OpenRouter does.",
		Role{Provider: "openrouter", Models: []ModelParam{{"google/gemini-3-flash-preview", 0.3}}, MaxTokens: 400, TimeoutS: 45}, true},
	{"decisions", "Decisions", "Who you're talking to and who speaks next (TypeSafe Jev on the Decisions API: fast, returns a choice, not text).",
		Role{Provider: "openrouter_decisions", Models: []ModelParam{{"typesafe/jev-1.13", 0}}, TimeoutS: 10}, true},
	{"DiaryGeneration", "Diaries", "Writes NPCs' diary entries (like SkyrimNet): what their day was, in their own words, from what they lived through.",
		Role{Provider: "openrouter", Models: []ModelParam{{"qwen/qwen3-235b-a22b-2507", 0.8}}, MaxTokens: 12000, TimeoutS: 120}, true},
	{"IntelEngine", "IntelEngine (quests & business)", "Plans jobs, business visits and business events, and the structured data behind them. A precise model that answers in clean JSON; it doesn't write NPC speech.",
		Role{Provider: "openrouter", Models: []ModelParam{{"openai/gpt-oss-120b", 0.3}}, MaxTokens: 4096, TimeoutS: 60, ReasoningEffort: "low", JSONOutput: true, Retries: 1}, true},
	{"UniversalTranslator", "Universal translator", "The speech-style translator: every line is re-said in the speaker's own speech style (accent, slang, languages). A precise, fast model keeps latency low; Gemini handles many languages well and is cheap.",
		Role{Provider: "openrouter", Models: []ModelParam{{"google/gemini-3-flash-preview", 0.7}}, MaxTokens: 512}, true},
}

func defaultRoles() map[string]Role {
	m := map[string]Role{}
	for _, r := range roleDefs {
		d := r.Default
		d.Models = append([]ModelParam(nil), r.Default.Models...)
		m[r.Name] = d
	}
	return m
}

func roleDef(name string) (RoleDef, bool) {
	for _, r := range roleDefs {
		if r.Name == name {
			return r, true
		}
	}
	return RoleDef{}, false
}

// migrateRoles: v1.0 had dialogue/actions/gamemaster/narration with one model each. Their provider and
// model carry over to the matching SkyrimNet role when they aren't the 1.0 defaults; everything else gets
// SkyrimNet's defaults.
func migrateRoles(c *Config) {
	old := map[string]string{"dialogue": "default", "actions": "action_evaluation", "gamemaster": "gamemaster_evaluation", "narration": ""}
	def := defaultRoles()
	for o, n := range old {
		r, ok := c.Roles[o]
		delete(c.Roles, o)
		if !ok || n == "" || r.Model == "" || r.Model == "openai/gpt-4o-mini" {
			continue
		}
		d := def[n]
		d.Provider = r.Provider
		d.Models = []ModelParam{{r.Model, r.Temperature}}
		c.Roles[n] = d
	}
	for k, v := range def {
		r, ok := c.Roles[k]
		if !ok || len(r.Models) == 0 || r.Provider == "" {
			c.Roles[k] = v
		}
	}
	for k := range c.Roles {
		if _, ok := roleDef(k); !ok {
			delete(c.Roles, k)
		}
	}
}

var (
	rotMu sync.Mutex
	rot   = map[string]int{}
)

// nextModel returns the role's next model in its rotation.
func nextModel(role string, r Role) ModelParam {
	if len(r.Models) == 0 {
		return ModelParam{}
	}
	rotMu.Lock()
	i := rot[role] % len(r.Models)
	rot[role]++
	rotMu.Unlock()
	return r.Models[i]
}

// modelFor (2.0.71): with "One model per character" on (the default), each character keeps one model of the
// role's list (picked from their name), so their prompt and history stay in that model's prefix cache line after
// line. The list still spreads the cast over its models. Off, or no character: the rotation, as before.
func modelFor(role string, r Role, who string) ModelParam {
	if len(r.Models) == 0 {
		return ModelParam{}
	}
	if who == "" || len(r.Models) == 1 || !C().ModelPerSpeaker {
		return nextModel(role, r)
	}
	h := fnv.New32a()
	h.Write([]byte(strings.ToLower(strings.TrimSpace(who))))
	return r.Models[h.Sum32()%uint32(len(r.Models))]
}

func roleSummary(r Role) string {
	var n []string
	for _, m := range r.Models {
		n = append(n, m.Name)
	}
	return strings.Join(n, ", ")
}

// roleUsable: provider known and has its key.
func roleUsable(role string) bool {
	r, ok := C().Roles[role]
	if !ok || len(r.Models) == 0 {
		return false
	}
	p, ok := providerByID(r.Provider)
	if !ok {
		return false
	}
	return !p.NeedKey || providerKey(p) != ""
}

func providerKey(p Provider) string {
	if p.KeyFrom != "" && cleanKey(p.APIKey) == "" {
		if q, ok := providerByID(p.KeyFrom); ok {
			return cleanKey(q.APIKey)
		}
	}
	return cleanKey(p.APIKey)
}

// cleanKey: what people paste around a key (spaces, line breaks, quotes, "Bearer ", invisible characters)
// would make the service answer HTTP 401.
func cleanKey(k string) string {
	k = strings.Map(func(r rune) rune {
		switch {
		case r == '\u200b' || r == '\u200c' || r == '\u200d' || r == '\ufeff' || r == '\u00a0':
			return -1
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			return -1
		}
		return r
	}, k)
	k = strings.Trim(k, `"'`)
	for _, p := range []string{"Bearer", "bearer", "Authorization:", "authorization:"} {
		k = strings.TrimPrefix(k, p)
	}
	return strings.Trim(k, `"'`)
}
