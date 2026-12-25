package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// The ViceNet API: what SkyrimNet's Papyrus API is to Skyrim mods, as local HTTP + JSON, so any program
// on this PC (a ViceHook .asi, a script, a tool in any language) can build on ViceNet.
// Base URL: http://localhost:<dashboard port>/api/v1   (only this PC can reach it)
// Reference: the dashboard's API page, and API.md next to ViceNet.exe.

type ModInfo struct {
	Name        string    `json:"name"`
	Version     string    `json:"version"`
	Author      string    `json:"author"`
	Description string    `json:"description"`
	Registered  time.Time `json:"registered"`
	LastSeen    time.Time `json:"last_seen"`
}

var (
	modMu      sync.Mutex
	mods       = map[string]*ModInfo{}
	subCats    = map[string]string{} // RegisterSubCategory: name -> description
	actionTags = map[string]string{} // RegisterTag
)

func modLoaded(name string) bool {
	modMu.Lock()
	defer modMu.Unlock()
	_, ok := mods[strings.ToLower(name)]
	return ok
}

func modName(r *http.Request, body string) string {
	if body != "" {
		return body
	}
	if h := r.Header.Get("X-ViceNet-Mod"); h != "" {
		return h
	}
	return "api"
}

func touchMod(name string) {
	modMu.Lock()
	if m := mods[strings.ToLower(name)]; m != nil {
		m.LastSeen = time.Now()
	}
	modMu.Unlock()
}

func ok(w http.ResponseWriter, v any) {
	if v == nil {
		v = map[string]bool{"ok": true}
	}
	writeJSON(w, v)
}

// apiV1 registers /api/v1/...
func apiV1(mux *http.ServeMux) {
	h := func(pattern string, f func(w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Access-Control-Allow-Origin", "http://localhost")
			if m := r.Header.Get("X-ViceNet-Mod"); m != "" {
				touchMod(m)
			}
			f(w, r)
		})
	}

	h("GET /api/v1", func(w http.ResponseWriter, r *http.Request) {
		ok(w, map[string]any{"name": "ViceNet API", "version": version, "api": 1, "game_connected": isConnected(),
			"docs": "the dashboard's API page, or API.md next to ViceNet.exe"})
	})

	apiPaired(h)     // (pairedapi.go) two-person animations for mods
	apiWorn(h)       // (2.1.28 outfitwear.go) a mod's list of the clothing pieces someone has on
	apiActorMeta(h)  // (2.1.28 apimeta.go) a mod's own fields on a person, shown with where they came from
	apiStatusTags(h) // (statustags.go) a mod's few words on a person, shown with them in prompts
	apiLife(h)       // (2.2.2 apilife.go) schedules, homes, work, tourists, households, and 2.1.47-2.2.1's features
	apiQuests(h)     // (2.2.5 quest_api.go) quests
	apiGoto(h)       // (2.2.6 actor_goto.go) send someone somewhere, hear back how it went

	// ---- mods
	h("POST /api/v1/mods/register", func(w http.ResponseWriter, r *http.Request) {
		var in ModInfo
		if readJSON(r, &in) != nil || in.Name == "" {
			fail(w, 400, "name is required")
			return
		}
		in.Registered, in.LastSeen = time.Now(), time.Now()
		modMu.Lock()
		mods[strings.ToLower(in.Name)] = &in
		delete(knownMods, strings.ToLower(in.Name))
		modMu.Unlock()
		saveKnownMods() // (2.1.22) on the Plugin Hub, also after a restart
		logf("API: mod %s %s registered", in.Name, in.Version)
		publish("system", "", "Mod connected: "+in.Name+" "+in.Version, nil)
		ok(w, nil)
	})
	h("GET /api/v1/mods", func(w http.ResponseWriter, r *http.Request) {
		modMu.Lock()
		out := []ModInfo{}
		for _, m := range mods {
			out = append(out, *m)
		}
		modMu.Unlock()
		ok(w, out)
	})

	// ---- decorators (RegisterDecorator)
	h("GET /api/v1/decorators", func(w http.ResponseWriter, r *http.Request) { ok(w, decoratorList()) })
	h("POST /api/v1/decorators", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Decorator
			Mod string `json:"mod"`
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad JSON")
			return
		}
		in.Decorator.Source = modName(r, in.Mod)
		noteMod(in.Decorator.Source) // (2.1.22) Plugin Hub
		if err := registerExternalDecorator(in.Decorator); err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, nil)
	})
	h("POST /api/v1/decorators/{name}/value", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Value any `json:"value"`
		}
		if readJSON(r, &in) != nil || !setDecoratorValue(r.PathValue("name"), in.Value) {
			fail(w, 400, "no value-mode decorator with that name")
			return
		}
		ok(w, nil)
	})
	h("POST /api/v1/decorators/{name}/call", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Args []any `json:"args"`
		}
		_ = readJSON(r, &in)
		v, err := callDecorator(r.PathValue("name"), in.Args)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, map[string]any{"value": v})
	})

	// ---- templates (RenderTemplate, ParseString)
	h("POST /api/v1/templates/render", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Template   string         `json:"template"`
			PromptName string         `json:"promptName"`
			Vars       map[string]any `json:"vars"`
			Actor      string         `json:"actor"`
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad JSON")
			return
		}
		if in.Vars == nil {
			in.Vars = map[string]any{}
		}
		if in.Actor != "" {
			in.Vars["npc"] = actorInfo(in.Actor)
			in.Vars["npc_id"] = in.Actor
		}
		var out string
		var err error
		if in.PromptName != "" {
			out, err = renderPromptErr(in.PromptName, in.Vars)
		} else {
			out, err = renderString("api", in.Template, promptVars(in.Vars))
		}
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, map[string]string{"text": out})
	})
	h("POST /api/v1/templates/parse", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Template string }
		_ = readJSON(r, &in)
		if _, err := parseTemplate("check", in.Template); err != nil {
			ok(w, map[string]any{"valid": false, "error": err.Error()})
			return
		}
		ok(w, map[string]any{"valid": true})
	})

	// ---- actions (RegisterAction, IsActionRegistered, RegisterSubCategory, RegisterTag)
	h("GET /api/v1/actions", func(w http.ResponseWriter, r *http.Request) {
		type av struct {
			Name     string     `json:"name"`
			Enabled  bool       `json:"enabled"`
			Source   string     `json:"source"`
			Category string     `json:"category"`
			File     ActionFile `json:"definition"`
		}
		out := []av{}
		for _, a := range registeredActions() {
			out = append(out, av{a.Name, actionEnabled(a.Name), a.Source, a.Category, a.File})
		}
		ok(w, out)
	})
	h("POST /api/v1/actions", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ActionFile
			Mod string `json:"mod"`
			// SkyrimNet RegisterAction names
			EligibilityScriptName   string `json:"eligibilityScriptName"`
			ExecutionScriptName     string `json:"executionScriptName"`
			TriggeringEventTypesCsv string `json:"triggeringEventTypesCsv"`
			CategoryStr             string `json:"categoryStr"`
			CustomCategory          string `json:"customCategory"`
			CallbackURL             string `json:"callbackUrl"`
			// (2.2.37) optional retrieval metadata: a mod's actions only reach a line when they're relevant
			apiActionMeta
			ContextReqs []string `json:"contextRequirements"` // older name for requiredContext
		}
		if readJSON(r, &in) != nil || in.Name == "" {
			fail(w, 400, "name is required")
			return
		}
		af := in.ActionFile
		if af.Category == "" {
			af.Category = firstNonEmpty(in.CustomCategory, in.CategoryStr, "Mods")
		}
		if in.CallbackURL != "" && af.Executor.URL == "" {
			af.Executor = Executor{Type: "http", URL: in.CallbackURL}
		}
		if in.TriggeringEventTypesCsv != "" {
			for _, t := range strings.Split(in.TriggeringEventTypesCsv, ",") {
				af.TriggeringEvents = append(af.TriggeringEvents, strings.TrimSpace(t))
			}
		}
		if af.DefaultPriority == 0 {
			af.DefaultPriority = 5
		}
		if len(af.ParameterMapping) == 0 {
			af.ParameterMapping = []ParamMap{{Type: "speaker"}}
		}
		af.Enabled = true
		af.IsShortLived = true
		if err := registerAPIAction(af, modName(r, in.Mod)); err != nil {
			fail(w, 400, err.Error())
			return
		}
		meta := in.apiActionMeta
		meta.RequiredContext = append(meta.RequiredContext, in.ContextReqs...)
		setActionMetaFull(in.Name, meta)
		ok(w, nil)
	})
	h("GET /api/v1/actions/{name}", func(w http.ResponseWriter, r *http.Request) {
		a := actionByName(r.PathValue("name"))
		ok(w, map[string]any{"registered": a != nil, "enabled": a != nil && actionEnabled(a.Name)})
	})
	h("DELETE /api/v1/actions/{name}", func(w http.ResponseWriter, r *http.Request) {
		if !unregisterAPIAction(r.PathValue("name")) {
			fail(w, 404, "no API-registered action with that name (file actions are removed by deleting their YAML)")
			return
		}
		dropActionMetaFromMod(r.PathValue("name")) // (2.2.37) out of the action index too
		ok(w, nil)
	})
	h("POST /api/v1/actions/{name}/check", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Actor string }
		_ = readJSON(r, &in)
		a := actionByName(r.PathValue("name"))
		if a == nil {
			fail(w, 404, "no such action")
			return
		}
		pass, detail := evalRules(a.File.EligibilityRules, in.Actor)
		ok(w, map[string]any{"eligible": pass && actionEnabled(a.Name), "rules_pass": pass, "enabled": actionEnabled(a.Name), "conditions": detail})
	})
	h("POST /api/v1/actions/{name}/execute", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Actor  string            `json:"actor"`
			Params map[string]string `json:"params"`
		}
		if readJSON(r, &in) != nil || in.Actor == "" {
			fail(w, 400, "actor is required")
			return
		}
		s := currentWorld()
		if s == nil {
			fail(w, 409, "the game isn't connected")
			return
		}
		runAction(s, npcSnapshot(in.Actor), r.PathValue("name"), in.Params)
		ok(w, nil)
	})
	h("GET /api/v1/actors/{id}/eligible-actions", func(w http.ResponseWriter, r *http.Request) {
		out := []string{}
		for _, a := range eligibleFor(r.PathValue("id")) {
			out = append(out, a.Name)
		}
		ok(w, out)
	})
	h("POST /api/v1/actions/categories", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Name, Description string }
		_ = readJSON(r, &in)
		modMu.Lock()
		subCats[in.Name] = in.Description
		modMu.Unlock()
		ok(w, nil)
	})
	h("POST /api/v1/actions/tags", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Name, Description string }
		_ = readJSON(r, &in)
		modMu.Lock()
		actionTags[in.Name] = in.Description
		modMu.Unlock()
		ok(w, nil)
	})

	// ---- events (RegisterEvent, RegisterShortLivedEvent, mod events, the live stream)
	h("POST /api/v1/events", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			EventType  string         `json:"eventType"`
			Data       map[string]any `json:"data"`
			Originator string         `json:"originator"`
			Target     string         `json:"target"`
			Text       string         `json:"text"`
			ShortLived bool           `json:"shortLived"`
			Importance int            `json:"importance"`
			TTLMs      int64          `json:"ttlMs"`
			Mod        string         `json:"mod"`
		}
		if readJSON(r, &in) != nil || in.EventType == "" {
			fail(w, 400, "eventType is required")
			return
		}
		if getSchema(in.EventType) == nil {
			fail(w, 400, "unknown eventType (register its schema first: POST /api/v1/schemas)")
			return
		}
		if errs := validateEventData(in.EventType, in.Data); len(errs) > 0 {
			fail(w, 400, strings.Join(errs, "; "))
			return
		}
		e := emitEvent(in.EventType, in.Data, in.Originator, in.Target, EmitOpts{Text: in.Text, ShortLived: in.ShortLived,
			Importance: in.Importance, TTL: time.Duration(in.TTLMs) * time.Millisecond, Source: modName(r, in.Mod)})
		ok(w, map[string]any{"id": e.ID, "text": e.Text})
	})
	h("POST /api/v1/events/short-lived", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			EventID     string         `json:"eventId"`
			EventType   string         `json:"eventType"`
			Description string         `json:"description"`
			Data        map[string]any `json:"data"`
			TTLMs       int64          `json:"ttlMs"`
			SourceActor string         `json:"sourceActor"`
			TargetActor string         `json:"targetActor"`
			Importance  int            `json:"importance"`
			Mod         string         `json:"mod"`
		}
		if readJSON(r, &in) != nil || in.Description == "" {
			fail(w, 400, "description is required")
			return
		}
		typ := in.EventType
		if typ == "" || getSchema(typ) == nil {
			typ = "short_lived_event"
		}
		if in.Data == nil {
			in.Data = map[string]any{}
		}
		in.Data["event_id"] = in.EventID
		in.Data["custom_type"] = in.EventType
		e := emitEvent(typ, in.Data, in.SourceActor, in.TargetActor, EmitOpts{Text: in.Description, ShortLived: true,
			Importance: max(in.Importance, 2), TTL: time.Duration(in.TTLMs) * time.Millisecond, Source: modName(r, in.Mod)})
		ok(w, map[string]any{"id": e.ID})
	})
	h("POST /api/v1/events/mod", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			EventName  string  `json:"event_name"`
			StrArg     string  `json:"str_arg"`
			NumArg     float64 `json:"num_arg"`
			SenderName string  `json:"sender_name"`
			Actor      string  `json:"actor"`
			Text       string  `json:"text"`
		}
		if readJSON(r, &in) != nil || in.EventName == "" {
			fail(w, 400, "event_name is required")
			return
		}
		sender := modName(r, in.SenderName)
		e := emitEvent("mod_event", map[string]any{"event_name": in.EventName, "str_arg": in.StrArg, "num_arg": in.NumArg, "sender_name": sender},
			in.Actor, "", EmitOpts{Text: firstNonEmpty(in.Text, in.EventName+" "+in.StrArg), ShortLived: in.Text != "", Source: sender})
		ok(w, map[string]any{"id": e.ID})
	})
	h("GET /api/v1/events", func(w http.ResponseWriter, r *http.Request) {
		var out []map[string]any
		for _, e := range recentEvents(r.URL.Query().Get("actor"), 100) {
			out = append(out, e.public())
		}
		ok(w, out)
	})
	// Server-sent events: every event on the bus, as JSON, as it happens (?types=dialogue,death).
	h("GET /api/v1/events/stream", func(w http.ResponseWriter, r *http.Request) {
		fl, okf := w.(http.Flusher)
		if !okf {
			fail(w, 500, "streaming unsupported")
			return
		}
		want := map[string]bool{}
		for _, t := range strings.Split(r.URL.Query().Get("types"), ",") {
			if t = strings.TrimSpace(t); t != "" {
				want[t] = true
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		ch := subscribeEvents()
		defer unsubscribeEvents(ch)
		fmt.Fprintf(w, ": ViceNet %s event stream\n\n", version)
		fl.Flush()
		ping := time.NewTicker(15 * time.Second)
		defer ping.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ping.C:
				fmt.Fprint(w, ": ping\n\n")
				fl.Flush()
			case e := <-ch:
				if len(want) > 0 && !want[e.Type] {
					continue
				}
				b, _ := json.Marshal(e.public())
				fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.Type, b)
				fl.Flush()
			}
		}
	})

	// ---- event schema registry
	h("GET /api/v1/schemas", func(w http.ResponseWriter, r *http.Request) { ok(w, schemaList()) })
	h("GET /api/v1/schemas/{type}", func(w http.ResponseWriter, r *http.Request) {
		sc := getSchema(r.PathValue("type"))
		ok(w, map[string]any{"registered": sc != nil, "schema": sc})
	})
	h("POST /api/v1/schemas", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			EventSchema
			EventType  string `json:"eventType"`
			FieldsJSON string `json:"fieldsJson"`
			FormatJSON string `json:"formatTemplatesJson"`
			Mod        string `json:"mod"`
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad JSON")
			return
		}
		sc := in.EventSchema
		if sc.Type == "" {
			sc.Type = in.EventType
		}
		if in.FieldsJSON != "" {
			_ = json.Unmarshal([]byte(in.FieldsJSON), &sc.Fields)
		}
		if in.FormatJSON != "" {
			_ = json.Unmarshal([]byte(in.FormatJSON), &sc.FormatTemplates)
		}
		sc.Source = modName(r, in.Mod)
		noteMod(sc.Source) // (2.1.22) Plugin Hub
		if err := registerEventSchema(sc); err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, nil)
	})
	h("POST /api/v1/schemas/{type}/validate", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Data map[string]any `json:"data"`
		}
		_ = readJSON(r, &in)
		errs := validateEventData(r.PathValue("type"), in.Data)
		ok(w, map[string]any{"valid": len(errs) == 0, "errors": errs})
	})
	h("POST /api/v1/schemas/{type}/format", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Data       map[string]any `json:"data"`
			Format     string         `json:"format"`
			Originator string         `json:"originator"`
			Target     string         `json:"target"`
		}
		_ = readJSON(r, &in)
		e := Event{Type: r.PathValue("type"), Data: in.Data, Originator: in.Originator, Target: in.Target, Time: time.Now()}
		if t, ok := in.Data["text"].(string); ok {
			e.Text = t
		}
		ok(w, map[string]string{"text": formatEvent(e, firstNonEmpty(in.Format, "compact"))})
	})

	// ---- dialogue (RegisterDialogue, RegisterDialogueToListener), narration (DirectNarration)
	h("POST /api/v1/dialogue", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Speaker  string `json:"speaker"`
			Listener string `json:"listener"`
			Text     string `json:"text"`
			Voiced   *bool  `json:"voiced"`
			Remember *bool  `json:"remember"` // false: said and shown, but kept out of the dialogue log and histories (moans, sounds)
		}
		if readJSON(r, &in) != nil || in.Speaker == "" || in.Text == "" {
			fail(w, 400, "speaker and text are required")
			return
		}
		if id, found := resolveActorID(in.Speaker); found { // (2.2.39) any of the person's IDs
			in.Speaker = id
		}
		if in.Listener != "" {
			id, found := resolveActorID(in.Listener)
			if !found {
				fail(w, 404, "no such listener around: "+in.Listener)
				return
			}
			in.Listener = id
		}
		n := npcSnapshot(in.Speaker)
		if in.Remember == nil || *in.Remember {
			addDialogue(in.Speaker, in.Listener, in.Text, "api", false, "")
			addHistory(in.Speaker, n.Name, in.Text)
			if in.Listener != "" && in.Listener != "player" {
				addHistory(in.Listener, n.Name, in.Text)
			}
		}
		if in.Voiced == nil || *in.Voiced {
			say(in.Speaker, n.Name, in.Text, n)
		} else {
			showSubtitleFor(in.Speaker, n.Name, in.Text, 0)
		}
		ok(w, nil)
	})
	h("POST /api/v1/dialogue/respond", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			NPC     string `json:"npc"`
			Target  string `json:"target"`
			Trigger string `json:"trigger"`
		}
		if readJSON(r, &in) != nil || in.NPC == "" || in.Trigger == "" {
			fail(w, 400, "npc and trigger are required")
			return
		}
		npc, tgt, trig := in.NPC, firstNonEmpty(in.Target, "player"), in.Trigger
		// (2.2.39) actors by any ID (ped id, ViceNet ID, key, UUID), name knowledge irrelevant; "auto": the
		// recipient is chosen like an unsolicited line's; a target that isn't around is an error, never the player
		if id, found := resolveActorID(npc); found {
			npc = id
		} else {
			fail(w, 404, "no such speaker around: "+in.NPC)
			return
		}
		switch strings.ToLower(tgt) {
		case "auto":
			tgt = autoRecipient("", "")
		default:
			id, found := resolveActorID(tgt)
			if !found {
				fail(w, 404, "no such target around: "+in.Target+" (it isn't sent to the player instead)")
				return
			}
			tgt = id
		}
		requestSpeak(P1Directed, "", trig, 0, func(t *SpeechTurn) { npcRespondT(npc, tgt, trig, 0, t) })
		ok(w, map[string]any{"npc": npc, "target": tgt})
	})
	h("POST /api/v1/dialogue/purge", func(w http.ResponseWriter, r *http.Request) {
		// PurgeDialogue: clears audio, the line being written and every waiting request to speak
		purgeTurns()
		interruptSpeech()
		ok(w, nil)
	})
	h("GET /api/v1/dialogue/turns", func(w http.ResponseWriter, r *http.Request) { ok(w, turnsStatus()) })
	h("POST /api/v1/dialogue/player", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Text, Target string }
		if readJSON(r, &in) != nil || in.Text == "" {
			fail(w, 400, "text is required")
			return
		}
		playerSays(in.Target, in.Text, "api")
		ok(w, nil)
	})
	h("POST /api/v1/narration", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Content, Originator, Target string }
		if readJSON(r, &in) != nil || in.Content == "" {
			fail(w, 400, "content is required")
			return
		}
		go directNarrationP(in.Content, in.Originator, in.Target, P1Directed, "")
		ok(w, nil)
	})

	// ---- packages
	h("GET /api/v1/packages", func(w http.ResponseWriter, r *http.Request) { ok(w, packageList(r.URL.Query().Get("actor"))) })
	h("GET /api/v1/packages/has", func(w http.ResponseWriter, r *http.Request) {
		ok(w, map[string]bool{"has": hasPackage(r.URL.Query().Get("actor"), r.URL.Query().Get("name"))})
	})
	h("POST /api/v1/packages", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Actor        string  `json:"actor"`
			Name         string  `json:"packageName"`
			Priority     int     `json:"priority"`
			Flags        int     `json:"flags"`
			Persistent   bool    `json:"isPersistent"`
			Behaviour    string  `json:"behaviour"`
			Target       string  `json:"target"`
			RemoveAfterS float64 `json:"removeAfterSeconds"`
			Mod          string  `json:"mod"`
		}
		if readJSON(r, &in) != nil || in.Actor == "" || in.Name == "" {
			fail(w, 400, "actor and packageName are required")
			return
		}
		if in.Behaviour == "" {
			in.Behaviour = "none"
		}
		if bizRefuseJob(in.Actor, in.Name) { // (2.2.6) business visitors don't work here
			fail(w, 409, "this person is a visitor on a business visit, not staff")
			return
		}
		p := registerPackage(in.Actor, in.Name, in.Priority, in.Flags, in.Persistent, in.Behaviour, in.Target, modName(r, in.Mod))
		if p == nil {
			fail(w, 400, "packages are for NPCs")
			return
		}
		if in.RemoveAfterS > 0 {
			scheduleRemoval(in.Actor, in.Name, time.Duration(in.RemoveAfterS*float64(time.Second)))
		}
		ok(w, nil)
	})
	h("POST /api/v1/packages/remove", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Actor string `json:"actor"`
			Name  string `json:"packageName"`
		}
		_ = readJSON(r, &in)
		ok(w, map[string]bool{"removed": unregisterPackage(in.Actor, in.Name)})
	})
	h("POST /api/v1/packages/schedule-removal", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Actor string  `json:"actor"`
			Name  string  `json:"packageName"`
			Delay float64 `json:"delaySeconds"`
		}
		_ = readJSON(r, &in)
		ok(w, map[string]bool{"scheduled": scheduleRemoval(in.Actor, in.Name, time.Duration(in.Delay*float64(time.Second)))})
	})
	h("POST /api/v1/packages/clear", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Actor string }
		_ = readJSON(r, &in)
		ok(w, map[string]int{"removed": clearAllPackages(in.Actor)})
	})
	h("POST /api/v1/packages/clear-all", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			IncludePersistent bool `json:"includePersistent"`
		}
		_ = readJSON(r, &in)
		ok(w, map[string]int{"removed": clearAllPackagesGlobally(in.IncludePersistent)})
	})
	h("POST /api/v1/packages/cancel-pending", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Actor string }
		_ = readJSON(r, &in)
		ok(w, map[string]int{"cancelled": cancelPendingTasks(in.Actor)})
	})

	// ---- LLM (SendCustomPromptToLLM)
	h("POST /api/v1/llm/custom-prompt", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			PromptName  string         `json:"promptName"`
			Template    string         `json:"template"`
			Vars        map[string]any `json:"vars"`
			Actor       string         `json:"actor"`
			Role        string         `json:"role"`
			Temperature float64        `json:"temperature"`
			MaxTokens   int            `json:"maxTokens"`
			CallbackURL string         `json:"callbackUrl"`
			Mod         string         `json:"mod"`
		}
		if readJSON(r, &in) != nil || (in.PromptName == "" && in.Template == "") {
			fail(w, 400, "promptName or template is required")
			return
		}
		if in.Vars == nil {
			in.Vars = map[string]any{}
		}
		if in.Actor != "" {
			in.Vars["npc_id"] = in.Actor
		}
		var prompt string
		var err error
		if in.PromptName != "" {
			prompt, err = renderPromptErr(in.PromptName, in.Vars)
		} else {
			prompt, err = renderString("custom", in.Template, promptVars(in.Vars))
		}
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		role := firstNonEmpty(in.Role, "default")
		run := func() (string, error) {
			rr, okr := C().Roles[role]
			if !okr {
				rr = C().Roles["default"]
			}
			m := nextModel(role, rr)
			if in.Temperature > 0 {
				m.Temperature = in.Temperature
			}
			mt := rr.MaxTokens
			if in.MaxTokens > 0 {
				mt = in.MaxTokens
			}
			return chatWith(role, rr.Provider, m, mt, rr.TimeoutS, []Msg{{Role: "user", Content: prompt}}, "mod:"+modName(r, in.Mod))
		}
		if in.CallbackURL != "" {
			if !strings.HasPrefix(in.CallbackURL, "http://127.0.0.1") && !strings.HasPrefix(in.CallbackURL, "http://localhost") {
				fail(w, 400, "callbackUrl must be on this PC")
				return
			}
			go func() {
				out, err := run()
				res := map[string]any{"promptName": in.PromptName, "response": out, "success": err == nil}
				if err != nil {
					res["error"] = err.Error()
				}
				b, _ := json.Marshal(res)
				cl := &http.Client{Timeout: 10 * time.Second}
				if resp, err := cl.Post(in.CallbackURL, "application/json", bytes.NewReader(b)); err == nil {
					resp.Body.Close()
				}
			}()
			ok(w, map[string]bool{"queued": true})
			return
		}
		out, err := run()
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		ok(w, map[string]string{"response": out})
	})

	// ---- actors, bios, memories
	h("GET /api/v1/actors", func(w http.ResponseWriter, r *http.Request) {
		s := currentWorld()
		out := []map[string]any{}
		if s != nil {
			for _, p := range s.Peds {
				if p.Human {
					out = append(out, actorInfo(p.ID))
				}
			}
		}
		sort.Slice(out, func(i, j int) bool { return jFloat(out[i]["distance"]) < jFloat(out[j]["distance"]) })
		ok(w, out)
	})
	h("GET /api/v1/actors/{id}", func(w http.ResponseWriter, r *http.Request) { ok(w, actorInfo(r.PathValue("id"))) })
	h("POST /api/v1/actors/{id}/bio", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Update string `json:"update"` // UpdateActorDynamicBio: what changed; the profile is rewritten with it
			Bio    *Bio   `json:"bio"`    // or the whole bio
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad JSON")
			return
		}
		id := r.PathValue("id")
		if in.Bio != nil {
			in.Bio.Source, in.Bio.Generated = "api", time.Now()
			withNPC(id, func(n *NPC) { n.Bio = in.Bio })
			ok(w, nil)
			return
		}
		b, err := generateBio(id, in.Update)
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		withNPC(id, func(n *NPC) { n.Bio = b })
		ok(w, b)
	})
	// 1.14: the character bio (SkyrimNet: generated once; regenerate on request), with date of birth and home
	h("GET /api/v1/actors/{id}/bio", func(w http.ResponseWriter, r *http.Request) {
		n := npcSnapshot(r.PathValue("id"))
		if n.Key == "" {
			fail(w, 404, "no such actor")
			return
		}
		ok(w, map[string]any{"uuid": n.UUID, "name": n.Name, "bio": n.Bio, "ped_type": n.PedType, "model_name": n.ModelName, "quick_bio": n.Quick})
	})
	h("POST /api/v1/actors/{id}/bio/regenerate", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Extra      string `json:"extra"`       // extra input for the writer (optional)
			NewAddress bool   `json:"new_address"` // pick a new home too (else the known one stays)
		}
		_ = readJSON(r, &in)
		id := r.PathValue("id")
		if n := npcSnapshot(id); n.Key == "" {
			fail(w, 404, "no such actor")
			return
		}
		var b *Bio
		err := manually(func() error { var e error; b, e = generateBioOpts(id, in.Extra, in.NewAddress); return e })
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		ok(w, b)
	})
	// (1.16.2) a persistent NPC comes to see the player: {urgent: bool, target, by: "car"|"foot"|""}
	h("POST /api/v1/actors/{id}/visit", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Urgent bool   `json:"urgent"`
			Target string `json:"target"`
			By     string `json:"by"`
		}
		_ = readJSON(r, &in)
		n := npcSnapshot(r.PathValue("id"))
		if n.Key == "" {
			fail(w, 404, "no such actor")
			return
		}
		msg, err := startVisitHow(n, in.Target, in.Urgent, "dashboard", "", strings.ToLower(in.By))
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok(w, map[string]any{"message": msg})
	})
	mux.HandleFunc("GET /api/v1/rides", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, rideStatus()) })
	// (1.23) the persistent NPCs: who they are and where they're usually found (home, work, usual spots, last seen)
	h("GET /api/v1/persistent-places", func(w http.ResponseWriter, r *http.Request) {
		var out []map[string]any
		s := currentWorld()
		for _, n := range personas() {
			row := map[string]any{"vn_id": n.VNID, "key": n.Key, "uuid": n.UUID, "name": n.Name, "model": n.ModelName, "model_key": n.ModelKey,
				"occupation": n.Occupation, "contact": getRelation(n.Key, "player").Contact, "relationship": relationLevel(getRelation(n.Key, "player")),
				"last_pos": n.LastPos, "anchors": anchorsOf(n), "following": n.Following, "bodyguard": n.Guard}
			if s != nil && n.ID != "" {
				if p, ok := s.ped(n.ID); ok {
					row["in_world"], row["entity"], row["distance"] = true, n.ID, s.distToPlayer(p)
				}
			}
			out = append(out, row)
		}
		ok(w, out)
	})
	h("GET /api/v1/persistent-near", func(w http.ResponseWriter, r *http.Request) {
		s := currentWorld()
		if s == nil {
			ok(w, []any{})
			return
		}
		var out []map[string]any
		for _, n := range persistentNear(s, s.Player.X, s.Player.Y, 300) {
			out = append(out, map[string]any{"vn_id": n.VNID, "key": n.Key, "name": n.Name})
		}
		ok(w, out)
	})
	h("GET /api/v1/visits", func(w http.ResponseWriter, r *http.Request) { ok(w, visitStatus()) })
	// the in-game map waypoint: {x,y,z}, {actor: id, to: "home"|"position"}, or {off: true}
	h("POST /api/v1/waypoint", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			X, Y, Z float64
			Actor   string `json:"actor"`
			To      string `json:"to"`
			Off     bool   `json:"off"`
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad JSON")
			return
		}
		if in.Off {
			req, ch := newReq()
			sendCmd("WAYPOINT", req, "off")
			_, err := awaitReply(req, ch, 3*time.Second)
			if err != nil {
				fail(w, 504, err.Error())
				return
			}
			ok(w, nil)
			return
		}
		label := fmt.Sprintf("%.0f, %.0f", in.X, in.Y)
		if in.Actor != "" {
			n := npcSnapshot(in.Actor)
			if n.Key == "" {
				fail(w, 404, "no such actor")
				return
			}
			if in.To == "position" {
				p, _, okp := resolveActor(in.Actor)
				if !okp {
					fail(w, 409, n.Name+" isn't in the world right now")
					return
				}
				in.X, in.Y, in.Z, label = p.X, p.Y, p.Z, n.Name
			} else {
				if n.Bio == nil || n.Bio.Address == nil {
					fail(w, 409, n.Name+" has no address yet (it comes with their bio)")
					return
				}
				a := n.Bio.Address
				in.X, in.Y, in.Z, label = a.X, a.Y, a.Z, a.Text
			}
		}
		if in.X == 0 && in.Y == 0 {
			fail(w, 400, "no position")
			return
		}
		if err := setWaypoint(in.X, in.Y, in.Z); err != nil {
			fail(w, 502, err.Error())
			return
		}
		uiToast("Destination set: " + label)
		ok(w, map[string]any{"x": in.X, "y": in.Y, "label": label})
	})
	h("GET /api/v1/actors/{id}/memories", func(w http.ResponseWriter, r *http.Request) { ok(w, memoriesOf(r.PathValue("id"))) })
	h("POST /api/v1/actors/{id}/memories", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Content    string   `json:"content"`
			Importance float64  `json:"importance"`
			Emotion    string   `json:"emotion"`
			Tags       []string `json:"tags"`
		}
		if readJSON(r, &in) != nil || in.Content == "" {
			fail(w, 400, "content is required")
			return
		}
		if bizRefuseJob(r.PathValue("id"), in.Content) { // (2.2.6) business visitors don't work here
			fail(w, 409, "this person is a visitor on a business visit, not staff")
			return
		}
		m := storeMemory(r.PathValue("id"), in.Content, MemoryOpts{Importance: in.Importance, Emotion: in.Emotion, Tags: in.Tags, Source: "api"})
		if m == nil {
			fail(w, 404, "no such actor")
			return
		}
		ok(w, map[string]int64{"id": m.ID})
	})
	h("POST /api/v1/actors/{id}/memories/search", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Query string `json:"query"`
			Max   int    `json:"max"`
		}
		_ = readJSON(r, &in)
		ok(w, recallExplain(r.PathValue("id"), in.Query, max(in.Max, 1), true))
	})

	// ---- hotkeys (SkyrimNet's Trigger* functions)
	h("POST /api/v1/hotkeys/{name}", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Text, Target string }
		_ = readJSON(r, &in)
		name := r.PathValue("name")
		switch name {
		case "record-speech-pressed":
			pttDown()
		case "record-speech-released":
			pttUp()
		case "text-input":
			if in.Text == "" {
				fail(w, 400, "text is required")
				return
			}
			playerSays(in.Target, in.Text, "api")
		case "toggle-game-master":
			updateConfig(func(c *Config) { c.GameMaster = !c.GameMaster })
		case "continue-narration", "game-master-scene":
			triggerGameMaster()
		case "omnisight":
			omnisightNow()
		default:
			fail(w, 404, "hotkeys: record-speech-pressed, record-speech-released, text-input, toggle-game-master, continue-narration, game-master-scene, omnisight")
			return
		}
		emitEvent("hotkey", map[string]any{"name": name}, "player", "", EmitOpts{})
		ok(w, nil)
	})

	// ---- triggers
	h("GET /api/v1/triggers", func(w http.ResponseWriter, r *http.Request) { ok(w, triggerList()) })
	h("POST /api/v1/triggers", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ YAML, Mod string }
		if readJSON(r, &in) != nil || in.YAML == "" {
			fail(w, 400, "yaml is required (the trigger in SkyrimNet trigger format)")
			return
		}
		t, err := registerAPITrigger(in.YAML, modName(r, in.Mod))
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, map[string]string{"name": t.Name})
	})

	// ---- config, game, notifications
	h("GET /api/v1/config", func(w http.ResponseWriter, r *http.Request) {
		c := C()
		c.Providers, c.ElevenLabsKey, c.HFToken = nil, "", ""
		b, _ := json.Marshal(c)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		if k := r.URL.Query().Get("key"); k != "" {
			v, _ := fieldAt(m, k)
			ok(w, map[string]any{"key": k, "value": v})
			return
		}
		ok(w, m)
	})
	h("GET /api/v1/game/state", func(w http.ResponseWriter, r *http.Request) {
		s := currentWorld()
		if s == nil {
			fail(w, 409, "the game isn't connected")
			return
		}
		ok(w, map[string]any{"player": playerInfo(), "world": worldContext(s), "snapshot": s})
	})
	h("POST /api/v1/game/command", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad JSON")
			return
		}
		switch in.Command {
		case "ACT", "PKG", "NOTIFY":
		default:
			fail(w, 400, "commands: ACT <name> <ped> <target> <arg>, PKG <ped> <talk|hold|follow|clear> <target>, NOTIFY <text>")
			return
		}
		sendCmd(append([]string{in.Command}, in.Args...)...)
		ok(w, nil)
	})
	h("POST /api/v1/notify", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Text string }
		_ = readJSON(r, &in)
		notify(in.Text)
		ok(w, nil)
	})
}

// directNarration (SkyrimNet DirectNarration): a narrated moment that NPCs react to.
func directNarration(content, originator, target string) {
	directNarrationP(content, originator, target, P1Directed, "")
}

// directNarrationP: the same, with the reply's speech-turn priority (a trigger's narration is P2, merged by trigger).
func directNarrationP(content, originator, target string, prio int, key string) {
	content = strings.TrimSpace(content)
	if content == "" {
		return
	}
	publish("narration", "Narration", content, nil)
	docDialogue("[direct narration] " + content)
	if C().NarrationSpoken {
		sayNarrator(content)
	} else {
		showSubtitle("", content, 0x9FD8FFFF)
	}
	emitEvent("direct_narration", map[string]any{"narration": content}, originator, target, EmitOpts{Text: content, ShortLived: true, Importance: 3})
	isNPC := func(id string) bool {
		if id == "" || id == "player" || id == noID {
			return false
		}
		p, _, ok := resolveActor(id)
		return ok && !p.Dead
	}
	responder, partner := "", "player"
	switch {
	case isNPC(originator):
		responder = originator
		if isNPC(target) {
			partner = target
		}
	case isNPC(target):
		responder = target
		if isNPC(originator) {
			partner = originator
		}
	default:
		if s := currentWorld(); s != nil {
			if l := earshot(s, 1, ""); len(l) > 0 {
				responder = l[0].ID
			}
		}
	}
	if responder != "" {
		requestSpeak(prio, key, content, 0, func(t *SpeechTurn) { npcRespondT(responder, partner, "*"+content+"*", 0, t) })
	}
	// (1.23) narration is something everyone close saw or heard: up to two more people nearby react to it
	if s := currentWorld(); s != nil {
		n := 0
		for _, p := range earshot(s, 6, responder) {
			if n >= 2 || p.ID == responder || !p.Human || p.Dead || s.distToPlayer(p) > 18 || p.Prot {
				continue
			}
			id, d := p.ID, time.Duration(2+n*3)*time.Second
			trig := "(This just happened right where you are: " + content + " React to it out loud, short.)"
			go func() {
				time.Sleep(d)
				requestSpeak(P3Reaction, "", trig, 1, func(t *SpeechTurn) { npcRespondT(id, reactTarget(s, mustPed(s, id), ""), trig, 1, t) })
			}()
			n++
		}
	}
}

func mustPed(s *Snapshot, id string) Ped { p, _ := s.ped(id); return p }
