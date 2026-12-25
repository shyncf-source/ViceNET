package main

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Triggers (SkyrimNet's trigger repository format): YAML files in ViceNet\triggers\ that watch the
// event bus, match an event type plus schema conditions, and respond (narration, thoughts, NPC lines,
// diary entries, bio updates...). Example triggers ship in triggers\; mods add more via the API.

type SchemaCondition struct {
	FieldPath     string `json:"fieldPath"`
	Operator      string `json:"operator"`
	Value         any    `json:"value"`
	CaseSensitive *bool  `json:"caseSensitive,omitempty"`
}

type EventCriteria struct {
	EventType        string            `json:"eventType"`
	SchemaConditions []SchemaCondition `json:"schemaConditions"`
	LogicalOperator  string            `json:"logicalOperator,omitempty"`
}

type TriggerResponse struct {
	Type         string  `json:"type"`
	Content      string  `json:"content"`
	TargetScope  string  `json:"targetScope,omitempty"`
	NearbyRadius float64 `json:"nearbyRadius,omitempty"`
	TargetName   string  `json:"targetName,omitempty"`
	EffectID     string  `json:"effectId,omitempty"`
}

type Trigger struct {
	Name            string          `json:"name"`
	Description     string          `json:"description"`
	EventCriteria   []EventCriteria `json:"-"`
	RawCriteria     any             `json:"eventCriteria"`
	Response        TriggerResponse `json:"response"`
	Audience        string          `json:"audience"`
	Enabled         bool            `json:"enabled"`
	Probability     *float64        `json:"probability,omitempty"`
	CooldownSeconds float64         `json:"cooldownSeconds"`
	Priority        int             `json:"priority"`
	Interrupt       bool            `json:"interrupt,omitempty"`

	Source    string    `json:"source"`
	FileName  string    `json:"file_name,omitempty"`
	Fired     int       `json:"fired"`
	LastFired time.Time `json:"last_fired"`
	LastError string    `json:"last_error,omitempty"`
}

type TriggerFire struct {
	Time     time.Time `json:"time"`
	Trigger  string    `json:"trigger"`
	Event    string    `json:"event"`
	Response string    `json:"response"`
	Output   string    `json:"output"`
	Error    string    `json:"error,omitempty"`
}

var (
	trigMu     sync.Mutex
	triggers   = map[string]*Trigger{}
	trigErrs   = map[string]string{}
	trigFires  []TriggerFire
	trigActive = true
)

func triggersDir() string { return filepath.Join(baseDir, "triggers") }

func pf(f float64) *float64 { return &f }

var exampleTriggers = []Trigger{
	{Name: "vicenet_companion_reacts_to_crash", Description: "Followers in the car say something when the player crashes.",
		RawCriteria: map[string]any{"eventType": "vehicle_crash"},
		Response:    TriggerResponse{Type: "npc_dialogue", Content: "*{{ player.name }} just crashed the car with you in it.*", TargetScope: "followers"},
		Audience:    "followers", Enabled: true, Probability: pf(0.7), CooldownSeconds: 90, Priority: 2},
	{Name: "vicenet_wanted_player_thought", Description: "The player has a thought when the police chase heats up.",
		RawCriteria: map[string]any{"eventType": "wanted_level_changed", "schemaConditions": []any{map[string]any{"fieldPath": "stars", "operator": "greater_equal", "value": 3}}},
		Response:    TriggerResponse{Type: "player_thought", Content: "{{ player.name }} has {{ event_json.stars }} wanted stars and the VCPD is closing in."},
		Audience:    "player", Enabled: false, Probability: pf(0.5), CooldownSeconds: 300, Priority: 1},
	{Name: "vicenet_gift_diary", Description: "An NPC who receives a gift writes about it in their diary (diaries become memories).",
		RawCriteria: map[string]any{"eventType": "item_given", "schemaConditions": []any{map[string]any{"fieldPath": "originator", "operator": "equals", "value": "player"}}},
		Response:    TriggerResponse{Type: "diary_entry", Content: "{{ player.name }} gave {{ target }} {{ event_json.item }}.", TargetScope: "target"},
		Audience:    "target", Enabled: true, Probability: pf(0.5), CooldownSeconds: 60, Priority: 1},
	// (2.2.26) the companion menu and two-person animations: the one it happened with says something
	{Name: "vicenet_hand_hold_reacts", Description: "Someone whose hand the player takes says something about it.",
		RawCriteria: map[string]any{"eventType": "hand_hold", "schemaConditions": []any{map[string]any{"fieldPath": "via_menu", "operator": "equals", "value": true}}},
		Response:    TriggerResponse{Type: "npc_dialogue", Content: "*{{ player.name }} just took your hand; you're walking hand in hand now.* Say something short about it, in your own voice, the way you feel about them.", TargetScope: "target"},
		Audience:    "target", Enabled: true, Probability: pf(0.8), CooldownSeconds: 120, Priority: 2},
	{Name: "vicenet_item_given_reacts", Description: "A companion the player hands something to (companion menu) says something about it.",
		RawCriteria: map[string]any{"eventType": "item_handed"},
		Response:    TriggerResponse{Type: "npc_dialogue", Content: "*{{ player.name }} just handed you {{ event_json.item }}.* React to it, short, in your own voice.", TargetScope: "target"},
		Audience:    "target", Enabled: true, Probability: pf(0.8), CooldownSeconds: 30, Priority: 2},
	{Name: "vicenet_gun_given_reacts", Description: "A companion the player hands a gun to says something about it.",
		RawCriteria: map[string]any{"eventType": "gun_given"},
		Response:    TriggerResponse{Type: "npc_dialogue", Content: "*{{ player.name }} just handed you a gun: {{ event_json.gun }}.* React to it, short, in your own voice (how it feels in your hand, what it means that they gave it to you).", TargetScope: "target"},
		Audience:    "target", Enabled: true, Probability: pf(0.9), CooldownSeconds: 30, Priority: 2},
	{Name: "vicenet_gun_received_reacts", Description: "A companion who hands the player a gun says something as they do.",
		RawCriteria: map[string]any{"eventType": "gun_received"},
		Response:    TriggerResponse{Type: "npc_dialogue", Content: "*You just handed {{ player.name }} your gun: {{ event_json.gun }}.* Say something short as you hand it over, in your own voice.", TargetScope: "originator"},
		Audience:    "originator", Enabled: true, Probability: pf(0.9), CooldownSeconds: 30, Priority: 2},
	{Name: "vicenet_paired_anim_reacts", Description: "After a two-person animation with the player from the companion menu (a hug, a kiss, a handshake...), the other one says something.",
		RawCriteria: map[string]any{"eventType": "paired_anim", "schemaConditions": []any{map[string]any{"fieldPath": "with_player", "operator": "equals", "value": true}, map[string]any{"fieldPath": "via_menu", "operator": "equals", "value": true}}},
		Response:    TriggerResponse{Type: "npc_dialogue", Content: "*You and {{ player.name }} just did this together: {{ event_json.anim }}.* Say something short about it, in your own voice.", TargetScope: "originator_or_target"},
		Audience:    "originator_or_target", Enabled: true, Probability: pf(0.8), CooldownSeconds: 60, Priority: 2},
	{Name: "vicenet_death_thought", Description: "People who see someone die nearby have a dark thought about it (kept as a memory).",
		RawCriteria: map[string]any{"eventType": "death"},
		Response:    TriggerResponse{Type: "npc_thought", Content: "{{ event.text }}. You saw it happen.", TargetScope: "nearby", NearbyRadius: 25},
		Audience:    "nearby_npcs", Enabled: true, Probability: pf(1), CooldownSeconds: 30, Priority: 1},
	{Name: "vicenet_mod_event_narration", Description: "Example for mod authors: POST /api/v1/events/mod with event_name \"ViceNet_Narrate\" and str_arg as the text.",
		RawCriteria: map[string]any{"eventType": "mod_event", "schemaConditions": []any{map[string]any{"fieldPath": "event_name", "operator": "equals", "value": "ViceNet_Narrate"}}},
		Response:    TriggerResponse{Type: "direct_narration", Content: "{{ event_json.str_arg }}"},
		Audience:    "nearby_npcs", Enabled: true, Probability: pf(1), CooldownSeconds: 0, Priority: 1},
}

func loadTriggers() {
	dir := triggersDir()
	_ = os.MkdirAll(dir, 0o755)
	// (2.2.1) 2.1.95's one trigger for every mood is replaced by one per mood (moodtriggers.go)
	if b, err := os.ReadFile(filepath.Join(dir, "vicenet_mood_reacts.yaml")); err == nil && strings.Contains(string(b), "React out loud right now, short, the way a real person in that moment would") {
		_ = os.Remove(filepath.Join(dir, "vicenet_mood_reacts.yaml"))
	}
	for _, t := range exampleTriggers {
		p := filepath.Join(dir, t.Name+".yaml")
		if _, err := os.Stat(p); os.IsNotExist(err) {
			_ = os.WriteFile(p, []byte("# ViceNet trigger (SkyrimNet trigger format). Docs: the dashboard's Triggers page.\n"+yamlEncode(triggerFileOf(t))), 0o644)
		}
	}
	seedLivingWorldTriggers() // (2.1.21) RageMC's Leonida Living World pack, once
	reloadTriggers()
}

func normalizeCriteria(raw any) ([]EventCriteria, error) {
	var list []EventCriteria
	switch raw.(type) {
	case []any:
		b := []EventCriteria{}
		if err := yamlDecode(yamlEncode(raw), &b); err != nil {
			return nil, err
		}
		list = b
	case map[string]any:
		var one EventCriteria
		if err := yamlDecode(yamlEncode(raw), &one); err != nil {
			return nil, err
		}
		list = []EventCriteria{one}
	default:
		return nil, fmt.Errorf("eventCriteria is required")
	}
	for _, c := range list {
		if c.EventType == "" {
			return nil, fmt.Errorf("eventCriteria.eventType is required")
		}
		if c.EventType != "*" && getSchema(c.EventType) == nil {
			return nil, fmt.Errorf("unknown eventType %q (see Game Assets > Event types)", c.EventType)
		}
		for _, sc := range c.SchemaConditions {
			if !validTrigOp(sc.Operator) {
				return nil, fmt.Errorf("unknown operator %q", sc.Operator)
			}
			if sc.Operator == "regex" {
				if _, err := regexp.Compile(jString(sc.Value)); err != nil {
					return nil, fmt.Errorf("bad regex: %v", err)
				}
			}
		}
	}
	return list, nil
}

func parseTrigger(src string) (*Trigger, error) {
	var t Trigger
	if err := yamlDecode(src, &t); err != nil {
		return nil, err
	}
	if t.Name == "" {
		return nil, fmt.Errorf("name is required")
	}
	ec, err := normalizeCriteria(t.RawCriteria)
	if err != nil {
		return nil, err
	}
	t.EventCriteria = ec
	if t.Response.Type == "" {
		return nil, fmt.Errorf("response.type is required")
	}
	if _, err := parseTemplate(t.Name, t.Response.Content); err != nil {
		return nil, err
	}
	if t.Audience == "" {
		t.Audience = "player"
	}
	return &t, nil
}

func reloadTriggers() {
	files, _ := filepath.Glob(filepath.Join(triggersDir(), "*.yaml"))
	fresh := map[string]*Trigger{}
	errs := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		t, err := parseTrigger(string(b))
		if err != nil {
			errs[filepath.Base(f)] = err.Error()
			logf("trigger %s: %v", filepath.Base(f), err)
			continue
		}
		t.Source, t.FileName = "file", filepath.Base(f)
		fresh[t.Name] = t
	}
	trigMu.Lock()
	for k, t := range triggers {
		if t.Source != "file" {
			fresh[k] = t
		} else if old := fresh[k]; old != nil {
			old.Fired, old.LastFired = t.Fired, t.LastFired
		}
	}
	triggers = fresh
	trigErrs = errs
	trigMu.Unlock()
}

func registerAPITrigger(src, mod string) (*Trigger, error) {
	t, err := parseTrigger(src)
	if err != nil {
		return nil, err
	}
	noteMod(mod) // (2.1.22) Plugin Hub
	t.Source = "api:" + mod
	trigMu.Lock()
	triggers[t.Name] = t
	trigMu.Unlock()
	return t, nil
}

func triggerList() []Trigger {
	trigMu.Lock()
	defer trigMu.Unlock()
	out := []Trigger{}
	for _, t := range triggers {
		c := *t
		c.Enabled = triggerEnabledLocked(t)
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func triggerEnabledLocked(t *Trigger) bool {
	if v, ok := C().TriggerStates[t.Name]; ok {
		return v
	}
	return t.Enabled
}

func validTrigOp(op string) bool {
	switch op {
	case "equals", "not_equals", "contains", "not_contains", "starts_with", "ends_with", "regex", "greater_than", "less_than",
		"greater_equal", "less_equal", "length_equals", "length_greater", "length_less", "has_field", "not_has_field":
		return true
	}
	return false
}

// eventFields: what a trigger's fieldPath can see (data fields, then the event's own fields).
func eventFields(e Event) map[string]any {
	m := map[string]any{}
	for k, v := range e.public() {
		if k != "data" {
			m[k] = v
		}
	}
	for k, v := range e.Data {
		m[k] = jValue(v)
	}
	return m
}

func fieldAt(m map[string]any, path string) (any, bool) {
	var cur any = m
	for _, part := range strings.Split(path, ".") {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		v, ok := mm[part]
		if !ok {
			return nil, false
		}
		cur = v
	}
	return cur, true
}

func condMatch(c SchemaCondition, fields map[string]any) bool {
	v, has := fieldAt(fields, c.FieldPath)
	switch c.Operator {
	case "has_field":
		return has
	case "not_has_field":
		return !has
	}
	if !has {
		return c.Operator == "not_equals" || c.Operator == "not_contains"
	}
	cs := c.CaseSensitive == nil || *c.CaseSensitive
	str := func(x any) string {
		s := jString(jValue(x))
		if !cs {
			s = strings.ToLower(s)
		}
		return s
	}
	want := jValue(c.Value)
	switch c.Operator {
	case "equals":
		if _, isNum := want.(int64); isNum {
			return jFloat(v) == jFloat(want)
		}
		if _, isNum := want.(float64); isNum {
			return jFloat(v) == jFloat(want)
		}
		return str(v) == str(want)
	case "not_equals":
		return str(v) != str(want)
	case "contains", "not_contains":
		in := false
		if l, ok := v.([]any); ok {
			for _, x := range l {
				if str(x) == str(want) {
					in = true
				}
			}
		} else {
			in = strings.Contains(str(v), str(want))
		}
		return in == (c.Operator == "contains")
	case "starts_with":
		return strings.HasPrefix(str(v), str(want))
	case "ends_with":
		return strings.HasSuffix(str(v), str(want))
	case "regex":
		expr := jString(want)
		if !cs {
			expr = "(?i)" + expr
		}
		re, err := regexp.Compile(expr)
		return err == nil && re.MatchString(jString(v))
	case "greater_than":
		return jFloat(v) > jFloat(want)
	case "less_than":
		return jFloat(v) < jFloat(want)
	case "greater_equal":
		return jFloat(v) >= jFloat(want)
	case "less_equal":
		return jFloat(v) <= jFloat(want)
	case "length_equals", "length_greater", "length_less":
		n := int64(0)
		switch x := v.(type) {
		case []any:
			n = int64(len(x))
		case string:
			n = int64(len(x))
		}
		switch c.Operator {
		case "length_equals":
			return n == jInt(want)
		case "length_greater":
			return n > jInt(want)
		}
		return n < jInt(want)
	}
	return false
}

func criteriaMatch(list []EventCriteria, e Event) bool {
	fields := eventFields(e)
	for _, c := range list {
		if c.EventType != "*" && c.EventType != e.Type {
			continue
		}
		or := strings.EqualFold(c.LogicalOperator, "OR")
		ok := !or || len(c.SchemaConditions) == 0
		for _, sc := range c.SchemaConditions {
			m := condMatch(sc, fields)
			if or && m {
				ok = true
				break
			}
			if !or && !m {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func fireTriggers(e Event) {
	if !C().TriggersEnabled {
		return
	}
	trigMu.Lock()
	var hit []*Trigger
	for _, t := range triggers {
		if !triggerEnabledLocked(t) {
			continue
		}
		if t.CooldownSeconds > 0 && time.Since(t.LastFired).Seconds() < t.CooldownSeconds {
			continue
		}
		if !criteriaMatch(t.EventCriteria, e) {
			continue
		}
		if (e.Kind == "ran_red_light" || e.Kind == "speeding") && driveNagged() || e.Kind == "ran_red_light" && redLightNagged() {
			continue // (2.0.83) the driving's been commented on twice this ride
		}
		if t.Probability != nil && rand.Float64() > *t.Probability {
			continue
		}
		t.LastFired = time.Now()
		t.Fired++
		c := *t
		hit = append(hit, &c)
	}
	trigMu.Unlock()
	sort.Slice(hit, func(i, j int) bool { return hit[i].Priority > hit[j].Priority })
	for _, t := range hit {
		out, err := runTrigger(t, e)
		fire := TriggerFire{Time: time.Now(), Trigger: t.Name, Event: e.Type + ": " + truncate(e.Text, 120), Response: t.Response.Type, Output: truncate(out, 400)}
		if err != nil {
			fire.Error = err.Error()
		}
		trigMu.Lock()
		if x := triggers[t.Name]; x != nil {
			x.LastError = fire.Error
		}
		trigFires = append(trigFires, fire)
		if len(trigFires) > 200 {
			trigFires = trigFires[len(trigFires)-200:]
		}
		trigMu.Unlock()
		publish("trigger", t.Name, fmt.Sprintf("%s → %s %s", t.Name, t.Response.Type, truncate(out, 100)), nil)
		docWrite("trigger", fmt.Sprintf("%s on %s → %s: %s %s", t.Name, e.Type, t.Response.Type, truncate(out, 300), fire.Error))
	}
}

func triggerFires() []TriggerFire {
	trigMu.Lock()
	defer trigMu.Unlock()
	out := make([]TriggerFire, len(trigFires))
	copy(out, trigFires)
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// triggerVars: SkyrimNet's trigger template variables.
func triggerVars(e Event) map[string]any {
	s := currentWorld()
	loc, gt := "", ""
	if s != nil {
		loc = describeLocation(s.Player.X, s.Player.Y, s.Player.Interior)
		gt = clockText(s)
	}
	return map[string]any{
		"originator": nameOrEmpty(e.Originator), "originator_uuid": e.Originator, "target": nameOrEmpty(e.Target), "target_uuid": e.Target,
		"actor": actorInfo(e.Originator), "target_actor": actorInfo(e.Target), "player": playerInfo(), "event_json": e.Data,
		"event": e.public(), "event_type": e.Type, "event_location": loc, "location": loc, "gameTime": gt, "timestamp": time.Now().Format(time.RFC3339),
	}
}

// audienceActors: who a trigger's response is for (NPC entity ids; "player" for the player).
func audienceActors(t *Trigger, e Event) []string {
	s := currentWorld()
	scope := t.Response.TargetScope
	if scope == "" {
		scope = t.Audience
	}
	isNPC := func(id string) bool { return id != "" && id != "player" && id != noID }
	var out []string
	switch scope {
	case "player":
		return []string{"player"}
	case "originator", "triggering_actor":
		if isNPC(e.Originator) {
			out = append(out, e.Originator)
		}
	case "target":
		if isNPC(e.Target) {
			out = append(out, e.Target)
		}
	case "originator_or_target":
		if isNPC(e.Originator) {
			out = append(out, e.Originator)
		} else if isNPC(e.Target) {
			out = append(out, e.Target)
		}
	case "followers":
		for _, n := range allNPCs() {
			if n.Following {
				if _, _, ok := resolveActor(n.ID); ok {
					// (2.1.41) a red light is "with you in the car": only companions riding with the player
					if e.Kind == "ran_red_light" {
						if s == nil {
							continue
						}
						if p, ok := s.ped(n.ID); !ok || !p.Inpv {
							continue
						}
					}
					out = append(out, n.ID)
				}
			}
		}
	case "named":
		for _, n := range allNPCs() {
			if strings.EqualFold(n.Name, t.Response.TargetName) {
				out = append(out, n.ID)
			}
		}
	default: // nearby_npcs, nearby, everyone
		if s == nil {
			return nil
		}
		r := t.Response.NearbyRadius
		if r <= 0 {
			r = C().HearingRadius
		}
		if r > 200 {
			r = r / 70 // SkyrimNet radii are in Skyrim units (~70 per meter)
		}
		x, y, z := s.Player.X, s.Player.Y, s.Player.Z
		if ex, ey, ez, ok := posOf(e.Originator); ok && isNPC(e.Originator) {
			x, y, z = ex, ey, ez
		}
		// (2.0.31) the player's own companions aren't bothered by the player getting a gun out
		calm := (e.Kind == "weapon_drawn" || e.Type == "weapon_drawn" || e.Kind == "weapon_holstered" || e.Type == "weapon_holstered") &&
			(e.Originator == "player" || e.Originator == "" || strings.HasPrefix(e.Text, playerName()))
		for _, p := range s.Peds {
			if p.Human && !p.Dead && dist(p.X, p.Y, p.Z, x, y, z) <= r {
				if calm && (p.Follower || p.Guard) {
					continue
				}
				out = append(out, p.ID)
			}
		}
		if scope == "everyone" {
			out = append(out, "player")
		}
	}
	return out
}

func runTrigger(t *Trigger, e Event) (string, error) {
	vars := triggerVars(e)
	content, err := renderString(t.Name, t.Response.Content, vars)
	if err != nil {
		return "", err
	}
	content = strings.TrimSpace(content)
	if content == "" {
		return "", nil // the template chose to do nothing
	}
	targets := audienceActors(t, e)
	npcTargets := []string{}
	for _, id := range targets {
		if id != "player" {
			npcTargets = append(npcTargets, id)
		}
	}
	if t.Interrupt {
		interruptSpeech()
	}
	switch t.Response.Type {
	case "direct_narration":
		resp := ""
		if len(npcTargets) > 0 {
			resp = closestTo(npcTargets)
		}
		directNarrationP(content, firstNonEmpty(e.Originator, resp), firstNonEmpty(e.Target, resp), P2Urgent, "trigger:"+t.Name)
		return content, nil
	case "npc_dialogue":
		if len(npcTargets) == 0 {
			return content, fmt.Errorf("no NPC in the audience")
		}
		sp := closestTo(npcTargets)
		scope := t.Response.TargetScope
		requestSpeak(P2Urgent, "trigger:"+t.Name, content, 0, func(tt *SpeechTurn) {
			// (2.1.55) a trigger for whoever's around (not one aimed at them): not right after they spoke
			if (scope == "followers" || scope == "nearby" || scope == "") && unpromptedHeld(sp, "trigger") {
				return
			}
			npcRespondT(sp, "player", content, 0, tt)
		})
		return npcName(sp) + ": " + content, nil
	case "player_thought", "npc_thought":
		// (2.2.30) thoughts are gone: no AI call is made for these trigger responses
		return "", nil
	case "player_thought_removed":
		out, err := generateThought("player", content)
		if err != nil {
			return "", err
		}
		showSubtitle(playerName()+" (thinking)", out, 0)
		addDialogue("player", "", "("+out+")", "thought", false, "")
		emitEvent("player_thoughts", map[string]any{"dialogue": out}, "player", "", EmitOpts{Text: playerName() + " thought: " + out})
		return out, nil
	case "player_dialogue":
		out, err := generatePlayerLine(content)
		if err != nil {
			return "", err
		}
		playerSays("", out, "trigger")
		return out, nil
	case "npc_thought_removed":
		var outs []string
		for _, id := range limitN(npcTargets, 4) {
			out, err := generateThought(id, content)
			if err != nil {
				return strings.Join(outs, " | "), err
			}
			if memoryJunk(out) { // (2.1.28) "Max 25 words. --- ..." / "Just the text. # Thinking": the model echoed its prompt
				docWrite("trigger", npcName(id)+": thought dropped (it echoed its instructions)")
				continue
			}
			addMemory(id, "thought: "+out)
			if !memoryJunk(out) {
				go addThoughtObservation(id, out) // (2.1.28) part of their next memory, not a memory of its own
			}
			emitEvent("npc_thoughts", map[string]any{"dialogue": out, "speaker": npcName(id)}, id, "", EmitOpts{Text: npcName(id) + " thought: " + out})
			outs = append(outs, npcName(id)+": "+out)
		}
		return strings.Join(outs, " | "), nil
	case "persistent_generic":
		for _, id := range npcTargets {
			addMemory(id, content)
			storeMemory(id, content, MemoryOpts{Importance: 0.6, Tags: []string{"event"}})
		}
		emitEvent("persistent_generic", map[string]any{"line": content}, e.Originator, e.Target, EmitOpts{Text: content, ShortLived: true, Importance: 3})
		return content, nil
	case "diary_entry":
		var outs []string
		for _, id := range limitN(npcTargets, 3) {
			entry, err := writeDiary(id, content)
			if err != nil {
				return strings.Join(outs, " | "), err
			}
			outs = append(outs, npcName(id)+": "+entry)
		}
		return strings.Join(outs, " | "), nil
	case "dynamic_bio_update":
		for _, id := range limitN(npcTargets, 2) {
			go func(id string) {
				if b, err := generateBio(id, content); err == nil {
					withNPC(id, func(n *NPC) { n.Bio = b })
				}
			}(id)
		}
		return content, nil
	case "short_lived_event":
		emitEvent("short_lived_event", map[string]any{}, e.Originator, e.Target, EmitOpts{Text: content, ShortLived: true, Importance: 3, Source: "trigger"})
		return content, nil
	case "notification":
		notify(content)
		return content, nil
	case "enable_virtual_npc", "disable_virtual_npc", "activate_voice_effect", "deactivate_voice_effect":
		return "", fmt.Errorf("%s isn't supported in ViceNet yet", t.Response.Type)
	}
	return "", fmt.Errorf("unknown response type %q", t.Response.Type)
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

func limitN(l []string, n int) []string {
	if len(l) > n {
		return l[:n]
	}
	return l
}

func closestTo(ids []string) string {
	s := currentWorld()
	best, bd := ids[0], 1e18
	if s == nil {
		return best
	}
	for _, id := range ids {
		if p, _, ok := resolveActor(id); ok {
			if d := s.distToPlayer(p); d < bd {
				best, bd = id, d
			}
		}
	}
	return best
}

// generateThought: one inner thought for the player or an NPC.
func generateThought(id, situation string) (string, error) {
	who := playerName()
	persona := "the player character, " + who
	if id != "player" {
		n := npcSnapshot(id)
		who = n.Name
		persona = describePersona(n)
	}
	out, err := chatL("default", []Msg{{Role: "system", Content: renderPrompt("thought", map[string]any{
		"name": who, "persona": persona, "situation": situation, "world": worldContext(currentWorld()), "NpcID": thoughtNPC(id)})}}, who)
	if err != nil {
		return "", err
	}
	return cleanSpeech(out), nil
}

func generatePlayerLine(situation string) (string, error) {
	out, err := chatL("default", []Msg{{Role: "system", Content: renderPrompt("player_dialogue", map[string]any{
		"name": playerName(), "situation": situation, "world": worldContext(currentWorld()), "nearby": nearbyText(currentWorld(), "player", 6)})}}, playerName())
	if err != nil {
		return "", err
	}
	return cleanSpeech(out), nil
}

func writeDiary(id, situation string) (string, error) {
	n := npcSnapshot(id)
	out, err := chatL(diaryRole(), []Msg{{Role: "system", Content: renderPrompt("diary_entry", map[string]any{
		// (2.2.38) only what the entry needs: the relevant part of who they are, a one-line where/when, and a few
		// older memories related to what's new (not the full persona, world report and history)
		"name": n.Name, "persona": truncate(bioTextFor(n, situation), 1200), "situation": situation, "world": compactWhere(),
		"memories": jValue(recallMemories(id, situation, 3))})}}, n.Name)
	if err != nil {
		return "", err
	}
	entry, mood, opinion, goal := splitDiaryReply(stripThinking(out)) // (2.2.38) one call: the entry and what changed
	out = plainThought(strings.TrimSpace(entry))                      // (1.26) standard English, whatever slipped in
	storeMemory(id, out, MemoryOpts{Importance: 0.7, Emotion: "reflective", Tags: []string{"diary"}, Source: "diary"})
	addDiary(id, out)
	applyDiaryChanges(id, mood, opinion, goal)
	emitEvent("diary_entry_created", map[string]any{"actor": n.Name, "entry_contents": out, "emotion": "reflective", "importance_score": 0.7}, id, "", EmitOpts{})
	return out, nil
}

// triggerFileOf: the fields that belong in a trigger file (not the runtime counters).
func triggerFileOf(t Trigger) any {
	return struct {
		Name            string          `json:"name"`
		Description     string          `json:"description"`
		EventCriteria   any             `json:"eventCriteria"`
		Response        TriggerResponse `json:"response"`
		Audience        string          `json:"audience"`
		Enabled         bool            `json:"enabled"`
		Probability     *float64        `json:"probability,omitempty"`
		CooldownSeconds float64         `json:"cooldownSeconds"`
		Priority        int             `json:"priority"`
		Interrupt       bool            `json:"interrupt,omitempty"`
	}{t.Name, t.Description, t.RawCriteria, t.Response, t.Audience, t.Enabled, t.Probability, t.CooldownSeconds, t.Priority, t.Interrupt}
}

func thoughtNPC(id string) string {
	if id == "player" {
		return ""
	}
	return id
}
