package main

import (
	"net/http"
	"strings"
)

// (2.1.37) Recommended models per ROLE (the dashboard's AI Roles page): for each job, ViceNet's default
// (SkyrimNet's Balanced preset), the cheapest alternative that still does the job (low-end), and the best one
// to use (high-end). On OpenRouter (ViceNet's default provider) each role has its own picks; a role on another
// provider gets that provider's low-end and high-end models. Only model names already in ViceNet's lists
// (checked on Dec 11, 2026) are used. Vision and listening need models that take pictures / audio, so their
// low-end stays the default; Decisions runs on TypeSafe's own API and has no alternatives.

type roleRec struct{ Low, LowNote, High, HighNote string }

var openRouterRoleRecs = map[string]roleRec{
	"default":                    {"deepseek/deepseek-v4.1-flash", "Cheap and quick; plainer lines than the default rotation.", "openai/gpt-6.2-sol", "The strongest writing; may tone down the grittiest lines."},
	"combat":                     {"meta-llama/llama-3.1-8b-instruct", "Tiny and very fast: fine for short combat barks.", "google/gemini-3-flash-preview", "Fast and sharp for short urgent lines."},
	"meta":                       {"meta-llama/llama-3.1-8b-instruct", "Tiny and very fast: enough for picking an emote or a mood.", "google/gemini-3-flash-preview", "More reliable picks."},
	"action_evaluation":          {"deepseek/deepseek-v4.1-flash", "Cheap; good at picking from a list.", "openai/gpt-6.2-sol", "The most careful action choices."},
	"gamemaster_evaluation":      {"meta-llama/llama-3.1-8b-instruct", "Tiny and fast: simpler scene ideas.", "deepseek/deepseek-v3.2", "Richer, better-judged scenes."},
	"memory":                     {"deepseek/deepseek-v4.1-flash", "Cheap; shorter memories.", "openai/gpt-6.2-sol", "The most faithful memories."},
	"CharacterProfileGeneration": {"deepseek/deepseek-v4.1-flash", "Cheap; plainer bios.", "openai/gpt-6.2-sol", "The richest, most consistent bios."},
	"vision":                     {"", "Stays on the default: it needs a model that sees pictures, and the default is already the cheap one.", "google/gemini-3-flash-preview", "Sharper descriptions of the screenshot."},
	"listening":                  {"", "Stays on the default: it needs a model that hears audio.", "", "Stays on the default: Gemini is the model on OpenRouter that takes audio."},
	"DiaryGeneration":            {"deepseek/deepseek-v4.1-flash", "Cheap; shorter entries.", "openai/gpt-6.2-sol", "The most lifelike diaries."},
	"IntelEngine":                {"deepseek/deepseek-v4.1-flash", "Cheap; plainer jobs and visits.", "openai/gpt-6.2-sol", "The most inventive, best-judged jobs."},
	"UniversalTranslator":        {"deepseek/deepseek-v4.1-flash", "Cheap; fewer languages handled well.", "openai/gpt-6.2-sol", "The most faithful accents and languages; slower."},
}

func roleRecFor(name, provider string) roleRec {
	if provider == "openrouter" {
		if r, ok := openRouterRoleRecs[name]; ok {
			return r
		}
	}
	var r roleRec
	if pt, ok := tiersFor(provider, "chat"); ok {
		for _, t := range pt.Tiers {
			switch t.Tier {
			case "low":
				r.Low, r.LowNote = t.Model, t.Note
			case "high":
				r.High, r.HighNote = t.Model, t.Note
			}
		}
	}
	if name == "vision" || name == "listening" {
		r.Low, r.LowNote = "", "Stays on the default: it needs a model that takes pictures / audio."
		if name == "listening" {
			r.High, r.HighNote = "", r.LowNote
		}
	}
	return r
}

func roleModelNames(ms []ModelParam) string {
	var n []string
	for _, m := range ms {
		n = append(n, m.Name)
	}
	return strings.Join(n, ", ")
}

func roleTierRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/models/roles-rec", func(w http.ResponseWriter, r *http.Request) {
		c := C()
		var out []map[string]any
		for _, d := range roleDefs {
			if d.Name == "decisions" {
				continue
			}
			cur := c.Roles[d.Name]
			rec := roleRecFor(d.Name, cur.Provider)
			out = append(out, map[string]any{"role": d.Name, "label": d.Label, "used_for": d.UsedFor,
				"provider": cur.Provider, "current": roleModelNames(cur.Models),
				"default_provider": d.Default.Provider, "default": roleModelNames(d.Default.Models),
				"low": rec.Low, "low_note": rec.LowNote, "high": rec.High, "high_note": rec.HighNote})
		}
		writeJSON(w, out)
	})
	// {role: name or "all", tier: default | low | high}
	mux.HandleFunc("POST /api/models/roles-rec/apply", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Role, Tier string }
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		n := 0
		updateConfig(func(c *Config) {
			for _, d := range roleDefs {
				if d.Name == "decisions" || (in.Role != "all" && in.Role != d.Name) {
					continue
				}
				cur := c.Roles[d.Name]
				switch in.Tier {
				case "default":
					cur = d.Default
					cur.Models = append([]ModelParam(nil), d.Default.Models...)
				case "low", "high":
					rec := roleRecFor(d.Name, cur.Provider)
					m := rec.Low
					if in.Tier == "high" {
						m = rec.High
					}
					if m == "" {
						continue // stays as it is
					}
					temp := 0.8
					if len(cur.Models) > 0 {
						temp = cur.Models[0].Temperature
					}
					cur.Models = []ModelParam{{m, temp}}
				default:
					return
				}
				c.Roles[d.Name] = cur
				n++
			}
		})
		ok(w, map[string]any{"changed": n})
	})
}
