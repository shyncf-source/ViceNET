package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// The action registry, SkyrimNet style: every action is a YAML file in ViceNet\actions\ with a
// description for the LLM, parameterMapping, eligibilityRules built from decorators, an eventString, and
// an executor (what ViceNet does in the game). Built-in actions are written there on first start; edit
// them, or add your own. Mods register more through the API (they run on the mod's callback URL).

type Condition struct {
	DecoratorName      string `json:"decoratorName"`
	Arguments          []any  `json:"arguments"`
	ComparisonOperator string `json:"comparisonOperator"`
	ExpectedValue      any    `json:"expectedValue"`
}

type EligibilityRule struct {
	Conditions      []Condition `json:"conditions"`
	LogicalOperator string      `json:"logicalOperator"`
	Required        bool        `json:"required"`
}

type ParamMap struct {
	Type        string `json:"type"` // speaker | dynamic | static
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Value       any    `json:"value,omitempty"`
}

type Executor struct {
	Type    string `json:"type"`              // builtin | game | http
	Name    string `json:"name,omitempty"`    // builtin: the built-in action
	Command string `json:"command,omitempty"` // game: ViceNet.asi ACT command (follow, wait, scenario, ...)
	Target  string `json:"target,omitempty"`  // game: "player", "{{ params.target }}"...
	Arg     string `json:"arg,omitempty"`     // game: argument template
	URL     string `json:"url,omitempty"`     // http: the mod's callback (POST, JSON)
}

// ActionFile is the YAML on disk.
type ActionFile struct {
	Name             string            `json:"name"`
	Description      string            `json:"description"`
	Category         string            `json:"category,omitempty"`
	Effect           string            `json:"effect,omitempty"`
	Experimental     bool              `json:"experimental,omitempty"`
	Executor         Executor          `json:"executor"`
	ParameterMapping []ParamMap        `json:"parameterMapping"`
	EligibilityRules []EligibilityRule `json:"eligibilityRules"`
	Tags             []string          `json:"tags"`
	Notification     string            `json:"notification,omitempty"`
	EventString      string            `json:"eventString,omitempty"`
	IsShortLived     bool              `json:"isShortLived"`
	TriggeringEvents []string          `json:"triggeringEventTypes,omitempty"`
	Enabled          bool              `json:"enabled"`
	DefaultPriority  int               `json:"defaultPriority"`
	// SkyrimNet fields, accepted for ported files
	QuestEditorID         string `json:"questEditorId,omitempty"`
	ScriptName            string `json:"scriptName,omitempty"`
	ExecutionFunctionName string `json:"executionFunctionName,omitempty"`
}

var (
	regMu      sync.RWMutex
	registry   = map[string]*ActionDef{} // lower-case name
	actionErrs = map[string]string{}     // file -> load error
)

func actionsDir() string { return filepath.Join(baseDir, "actions") }

// builtinRules: the eligibility of each built-in action, as decorator conditions.
// "a; b" = AND of rules; "x | y" inside one rule = OR. "deco op value", args default to currentActor.
var builtinRules = map[string]string{
	"FollowPlayer":           "is_follower == false; is_police == false; asked_along == true",
	"MeetPlayer":             "is_police == false; is_follower == false",
	"PlanMeetup":             "is_police == false; is_follower == false",
	"GoToNearestCar":         "is_in_vehicle == false; is_in_combat == false; empty_car_nearby == true",
	"HijackNearestCar":       "is_in_vehicle == false; driven_car_nearby == true",
	"WaitHere":               "is_follower == true; is_waiting == false",
	"ComeAlong":              "is_waiting == true",
	"GiveRide":               "is_in_combat == false",
	"GiveRideToPerson":       "is_in_combat == false; others_nearby == true",
	"GetInCar":               "is_in_vehicle == false; is_in_combat == false; car_nearby == true",
	"FindSeat":               "is_in_vehicle == false; is_in_combat == false",
	"LocalInteraction":       "is_in_vehicle == false; is_in_combat == false",
	"Brawl":                  "is_in_vehicle == false; is_in_combat == false; is_police == false",
	"ShowWeapon":             "is_in_vehicle == false; is_in_combat == false", // (2.1.3)
	"AimAt":                  "is_in_vehicle == false; has_gun == true",       // (2.1.50)
	"ChangeOutfit":           "is_in_combat == false",                         // (2.1.8; 2.1.77 the clothes system, no respawn)
	"PerformActivity":        "is_in_vehicle == false; is_in_combat == false",
	"ShareNumber":            "knows_numbers == true; is_in_combat == false; is_hostile_to_player == false; asked_for_number == true",
	"BringFriend":            "is_in_vehicle == false | is_follower == true; is_in_combat == false; is_police == false", // (2.1) on foot, or your companion (in a car too)
	"UseOwnCar":              "is_in_vehicle == false; is_in_combat == false",
	"WearClothes":            "is_in_combat == false", // (2.1.74)
	"ChangeOutfitItem":       "is_in_combat == false", // (2.1.75)
	"RemoveOutfit":           "is_in_combat == false", // (2.1.76)
	"TakeOffClothes":         "is_in_combat == false",
	"PutOwnClothesBack":      "is_in_combat == false",
	"CopyOutfit":             "is_in_combat == false",
	"FollowInCar":            "is_follower == true; is_in_combat == false",
	"FollowOnFoot":           "is_follower == true",
	"WaitInCar":              "is_follower == true; is_waiting == false; is_in_combat == false",
	"HijackCarForPlayer":     "is_in_vehicle == false; is_in_combat == false; car_within_60m == true", // (2.1.50) any car near them
	"ForcedToFollow":         "is_follower == false; is_police == false; player_is_armed == true",
	"StepOutOfCar":           "in_player_vehicle == true; player_in_vehicle == true; is_in_combat == false",
	"GiveNickname":           "is_in_combat == false",
	"ChangeDestination":      "in_player_vehicle == true | is_follower == true | distance_to_player < 12; is_in_combat == false", // (2.2.38) setting your GPS doesn't need them in the car
	"SetRideDestination":     "is_in_vehicle == true; in_player_vehicle == true; player_in_vehicle() == true",
	"GoSeePerson":            "is_in_combat == false; in_player_vehicle == false",
	"GoOver":                 "is_in_vehicle == false; is_in_combat == false",
	"DriveUsThere":           "in_player_vehicle == true; player_in_vehicle == true; is_in_combat == false",
	"BecomeCompanion":        "is_bodyguard == false; is_police == false; with_player_or_asked == true",
	"StopFollowing":          "is_follower == true",
	"SetFormation":           "is_follower == true",
	"FireWarningShots":       "is_armed == true",
	"PairedAnimWithPlayer":   "is_in_vehicle == false; player_in_vehicle == false; is_in_combat == false; is_customer == false; customer_at_counter == false",
	"PairedAnimWithPerson":   "is_in_vehicle == false; is_in_combat == false",
	"HoldHands":              "is_follower == true; is_in_vehicle == false; player_in_vehicle == false; is_in_combat == false",
	"DropYourGun":            "is_armed == true",
	"GetInPlayerVehicle":     "player_in_vehicle() == true; is_in_vehicle == false",
	"Wait":                   "is_in_vehicle == false",
	"WalkAway":               "is_in_vehicle == false; is_follower == false",
	"ApproachPlayer":         "is_in_vehicle == false; distance_to_player > 3",
	"LeaveVehicle":           "is_in_vehicle == true",
	"SwitchSeat":             "is_in_vehicle == true",
	"TakeDriverSeat":         "is_in_vehicle == true",
	"StopEmote":              "is_using_scenario == true",
	"Flee":                   "is_bodyguard == false",
	"HandsUp":                "is_in_vehicle == false",
	"Cower":                  "is_in_vehicle == false",
	"AttackPlayer":           "is_follower == false; can_attack_player == true",
	"AttackTarget":           "is_follower == true; player_ordered_attack() == true",
	"StandDown":              "is_follower == true; player_said_calm_down() == true",
	"SetHome":                "is_follower == true",
	"HireNPC":                "is_employee == false; is_in_combat == false",
	"FireNPC":                "is_employee == true",
	"UpdateNPCRole":          "is_employee == true",
	"GiveRaise":              "is_employee == true",
	"SetRoleOutfit":          "is_employee == true; is_in_vehicle == false",
	"CollectEarnings":        "is_employee == true",
	"TrainEmployee":          "is_employee == true",
	"FixRoleOutfit":          "is_employee == true; is_in_vehicle == false; role_has_outfit == true",
	"SetWork":                "is_follower == true",
	"AttackPerson":           "nearby_npc_count > 0; is_follower == false",
	"FightAlongsidePlayer":   "player_in_combat() == true | player_is_shooting() == true | player_is_aiming() == true | nearby_npc_count > 0; is_hostile_to_player == false; is_in_vehicle == false; is_follower == false",
	"CalmDown":               "is_in_combat == true | is_fleeing == true | is_knocked_down == true",
	"ClearWantedLevel":       "is_police == true; get_wanted_level() > 0",
	"RaiseWantedLevel":       "is_police == true; is_follower == false",
	"CallPolice":             "is_police == false; is_follower == false; get_wanted_level() == 0",
	"GiveItemToPlayer":       "get_inventory is_not_empty | mission_handover == true",
	"GiveItemToPerson":       "get_inventory is_not_empty; nearby_npc_count > 0",
	"AcceptItemFromPlayer":   "",
	"BizAgreed":              "business_visit_open == true",
	"BizRefused":             "business_visit_open == true",
	"RequestAssistance":      "can_ask_player_for_help == true",
	"AcceptAssistanceQuest":  "assistance_ask_open == true",
	"DeclineAssistanceQuest": "assistance_ask_open == true",
	"ServeCustomer":          "customer_at_counter == true",
	"TurnAwayCustomer":       "customer_at_counter == true",
	"CustomerDone":           "is_customer == true",
	"TakeOffAccessory":       "is_in_vehicle == false",
	"BuckPlayer":             "",
	"AcceptBuck":             "",
	"GiveContactToPlayer":    "has_contact == false; is_in_combat == false; is_hostile_to_player == false | player_asked_number() == true; number_talk_ok == true",
	"SitDown":                "is_in_vehicle == false; is_using_scenario == false; is_in_combat == false",
	"StandUp":                "is_in_vehicle == false; is_follower == false",
	"GoToLocation":           "is_in_vehicle == false; is_in_combat == false",
	"DriveToLocation":        "is_in_combat == false; in_player_vehicle == false",
	"LeaveInOwnCar":          "is_in_vehicle == false; is_in_combat == false; is_follower == false; is_bodyguard == false",
	"FollowPlayerInCar":      "player_in_vehicle() == true; is_in_combat == false; with_player_or_asked == true",
}

var builtinEvent = map[string]string{
	"FollowPlayer":        "{{ actor.name }} began following {{ player.name }}",
	"BecomeCompanion":     "{{ actor.name }} is now hanging out with {{ player.name }}: spending time together",
	"StopFollowing":       "{{ actor.name }} stopped following {{ player.name }}",
	"AttackPlayer":        "{{ actor.name }} attacked {{ player.name }}",
	"ClearWantedLevel":    "{{ actor.name }} let {{ player.name }} off and called off the chase",
	"GiveContactToPlayer": "{{ actor.name }} gave {{ player.name }} their phone number",
	"CalmDown":            "{{ actor.name }} calmed down",
	"RaiseWantedLevel":    "{{ actor.name }} reported {{ player.name }} to the police",
}

func parseRuleDSL(s string) []EligibilityRule {
	var out []EligibilityRule
	for _, rule := range strings.Split(s, ";") {
		rule = strings.TrimSpace(rule)
		if rule == "" {
			continue
		}
		r := EligibilityRule{LogicalOperator: "AND", Required: true}
		parts := strings.Split(rule, "|")
		if len(parts) > 1 {
			r.LogicalOperator = "OR"
		}
		for _, c := range parts {
			f := strings.Fields(strings.TrimSpace(c))
			cond := Condition{DecoratorName: f[0], Arguments: []any{"currentActor"}}
			if strings.HasSuffix(f[0], "()") {
				cond.DecoratorName = strings.TrimSuffix(f[0], "()")
				cond.Arguments = []any{}
			}
			if len(f) > 1 {
				cond.ComparisonOperator = f[1]
			}
			if len(f) > 2 {
				cond.ExpectedValue = plainScalar(f[2])
			}
			r.Conditions = append(r.Conditions, cond)
		}
		out = append(out, r)
	}
	return out
}

func paramsToMapping(params string) []ParamMap {
	m := []ParamMap{{Type: "speaker"}}
	if params == "" {
		return m
	}
	var raw map[string]string
	if json.Unmarshal([]byte(params), &raw) == nil {
		keys := make([]string, 0, len(raw))
		for k := range raw {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			m = append(m, ParamMap{Type: "dynamic", Name: k, Description: raw[k]})
		}
	}
	return m
}

func builtinFile(a *ActionDef) ActionFile {
	return ActionFile{Name: a.Name, Description: a.Description, Category: a.Category, Effect: a.Effect, Experimental: a.Experimental,
		Executor: Executor{Type: "builtin", Name: a.Name}, ParameterMapping: paramsToMapping(a.Params),
		EligibilityRules: parseRuleDSL(builtinRules[a.Name]), Tags: []string{strings.ToLower(strings.ReplaceAll(a.Category, " & ", "_"))},
		EventString: firstNonEmpty(builtinEvent[a.Name], autoEvent(a)), IsShortLived: true, Enabled: a.DefaultOn, DefaultPriority: 5}
}

func actionHeader(name string) string {
	return "# ViceNet action (SkyrimNet action format). Edit freely; delete the file to get the default back.\n" +
		"# Executor types: builtin (a ViceNet action), game (a ViceNet.asi command), http (a mod's callback).\n"
}

// loadActions writes missing built-in files, then loads every actions\*.yaml.
func loadActions() {
	dir := actionsDir()
	_ = os.MkdirAll(filepath.Join(dir, "_defaults"), 0o755)
	// (1.23) BecomeBodyguard is BecomeCompanion now: the old file goes (an edited one is kept as .old)
	if b, err := os.ReadFile(filepath.Join(dir, "BecomeBodyguard.yaml")); err == nil {
		d, _ := os.ReadFile(filepath.Join(dir, "_defaults", "BecomeBodyguard.yaml"))
		if string(d) != string(b) {
			_ = os.WriteFile(filepath.Join(dir, "BecomeBodyguard.yaml.old"), b, 0o644)
		}
		_ = os.Remove(filepath.Join(dir, "BecomeBodyguard.yaml"))
		_ = os.Remove(filepath.Join(dir, "_defaults", "BecomeBodyguard.yaml"))
	}
	for _, a := range actionDefs {
		y := actionHeader(a.Name) + yamlEncode(builtinFile(a))
		def := filepath.Join(dir, "_defaults", a.Name+".yaml")
		p := filepath.Join(dir, a.Name+".yaml")
		cur, errCur := os.ReadFile(p)
		old, errOld := os.ReadFile(def)
		// a file still exactly as the previous version wrote it gets the new default; edited files stay
		if os.IsNotExist(errCur) || (errOld == nil && string(cur) == string(old) && string(cur) != y) {
			_ = os.WriteFile(p, []byte(y), 0o644)
		}
		_ = os.WriteFile(def, []byte(y), 0o644)
	}
	reloadActions()
}

func reloadActions() {
	files, _ := filepath.Glob(filepath.Join(actionsDir(), "*.yaml"))
	fresh := map[string]*ActionDef{}
	errs := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var af ActionFile
		if err := yamlDecode(string(b), &af); err != nil {
			errs[filepath.Base(f)] = err.Error()
			continue
		}
		if af.Name == "" {
			errs[filepath.Base(f)] = "no name"
			continue
		}
		d, err := defFromFile(af, "file", filepath.Base(f))
		if err != nil {
			errs[filepath.Base(f)] = err.Error()
			continue
		}
		fresh[strings.ToLower(af.Name)] = d
	}
	regMu.Lock()
	for k, d := range registry {
		if d.Source != "file" { // keep API-registered actions
			fresh[k] = d
		}
	}
	registry = fresh
	actionErrs = errs
	regMu.Unlock()
	for f, e := range errs {
		logf("action file %s: %v", f, e)
	}
}

func defFromFile(af ActionFile, source, file string) (*ActionDef, error) {
	d := &ActionDef{Name: af.Name, Category: af.Category, Description: af.Description, Effect: af.Effect,
		Experimental: af.Experimental, DefaultOn: af.Enabled, File: af, Source: source, FileName: file}
	if d.Category == "" {
		d.Category = "Custom"
	}
	var ps []string
	for _, m := range af.ParameterMapping {
		if m.Type == "dynamic" {
			ps = append(ps, fmt.Sprintf("%q: %q", m.Name, m.Description))
		}
	}
	if len(ps) > 0 {
		d.Params = "{" + strings.Join(ps, ", ") + "}"
	}
	if af.Executor.Type == "" && af.ScriptName != "" {
		af.Executor.Type = "http" // a ported SkyrimNet action needs a mod to run it
	}
	switch af.Executor.Type {
	case "builtin", "":
		name := af.Executor.Name
		if name == "" {
			name = af.Name
		}
		b := builtinByName(name)
		if b == nil {
			return nil, fmt.Errorf("no built-in action %q (executor.name)", name)
		}
		d.run = b.run
		d.eligible = b.eligible
		if d.Effect == "" {
			d.Effect = b.Effect
		}
	case "game":
		if af.Executor.Command == "" {
			return nil, fmt.Errorf("executor.command is required for game actions")
		}
		ex := af.Executor
		d.run = func(s *Snapshot, n NPC, prm map[string]string) string {
			vars := map[string]any{"params": prm, "actor": actorInfo(n.ID), "player": playerInfo()}
			tgt, _ := renderString("target", ex.Target, vars)
			tgt = strings.TrimSpace(tgt)
			switch tgt {
			case "", "player":
				tgt = noID
			default:
				if p, ok := findPedByDescription(s, n.ID, strings.ToLower(tgt)); ok {
					tgt = p.ID
				} else if _, _, ok := resolveActor(tgt); !ok {
					tgt = noID
				}
			}
			arg, _ := renderString("arg", ex.Arg, vars)
			sendCmd("ACT", ex.Command, n.ID, tgt, strings.TrimSpace(arg))
			return ""
		}
		if d.Effect == "" {
			d.Effect = "ViceNet.asi command " + ex.Command
		}
	case "http":
		url := af.Executor.URL
		d.run = func(s *Snapshot, n NPC, prm map[string]string) string {
			if url == "" {
				publish("action", n.Name, af.Name+" has no executor.url: nothing ran", nil)
				return ""
			}
			body, _ := json.Marshal(map[string]any{"action": af.Name, "speaker": actorInfo(n.ID), "params": prm, "player": playerInfo(),
				"scriptName": af.ScriptName, "executionFunctionName": af.ExecutionFunctionName})
			go func() {
				cl := &http.Client{Timeout: 5 * time.Second}
				resp, err := cl.Post(url, "application/json", bytes.NewReader(body))
				if err != nil {
					publish("system", "", "Action "+af.Name+": the mod's callback failed: "+err.Error(), nil)
					return
				}
				resp.Body.Close()
			}()
			return ""
		}
		if d.Effect == "" {
			d.Effect = "runs in a mod (" + url + ")"
		}
	default:
		return nil, fmt.Errorf("unknown executor.type %q", af.Executor.Type)
	}
	for _, r := range af.EligibilityRules {
		for _, c := range r.Conditions {
			if _, ok := decorators[c.DecoratorName]; !ok {
				return nil, fmt.Errorf("eligibility uses unknown decorator %q", c.DecoratorName)
			}
		}
	}
	return d, nil
}

func builtinByName(name string) *ActionDef {
	for _, a := range actionDefs {
		if strings.EqualFold(a.Name, name) {
			return a
		}
	}
	return nil
}

func registeredActions() []*ActionDef {
	regMu.RLock()
	defer regMu.RUnlock()
	out := make([]*ActionDef, 0, len(registry))
	for _, d := range registry {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Category != out[j].Category {
			return out[i].Category < out[j].Category
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func registerAPIAction(af ActionFile, mod string) error {
	if af.Executor.Type == "" {
		af.Executor.Type = "http"
	}
	d, err := defFromFile(af, "api:"+mod, "")
	if err != nil {
		return err
	}
	noteMod(mod) // (2.1.22) Plugin Hub
	regMu.Lock()
	registry[strings.ToLower(af.Name)] = d
	regMu.Unlock()
	invalidateActionIndex(af.Name) // (2.2.37) re-indexed for the context compiler on next use
	updateConfig(func(c *Config) {
		if _, ok := c.Actions[af.Name]; !ok {
			c.Actions[af.Name] = ActionSetting{Enabled: af.Enabled}
		}
	})
	return nil
}

func unregisterAPIAction(name string) bool {
	regMu.Lock()
	defer regMu.Unlock()
	d := registry[strings.ToLower(name)]
	if d == nil || d.Source == "file" {
		return false
	}
	delete(registry, strings.ToLower(name))
	return true
}

// ---------------------------------------------------------------- eligibility

type CondResult struct {
	Decorator string `json:"decorator"`
	Value     any    `json:"value"`
	Op        string `json:"op"`
	Expected  any    `json:"expected"`
	Pass      bool   `json:"pass"`
	Error     string `json:"error,omitempty"`
}

func resolveArg(a any, actor string) any {
	s, ok := a.(string)
	if !ok {
		return a
	}
	switch s {
	case "currentActor", "speaker", "actor":
		return actor
	case "player":
		return "player"
	}
	if strings.Contains(s, "{{") {
		out, _ := renderString("arg", s, map[string]any{"actor": actorInfo(actor), "player": playerInfo()})
		return out
	}
	return s
}

func compare(v any, op string, want any) bool {
	switch op {
	case "", "==":
		return jEqual(v, want) || (want == true && jTruthy(v) && v != nil && fmt.Sprint(v) == "true")
	case "!=":
		return !jEqual(v, want)
	case ">", "<", ">=", "<=":
		r, _ := jBinary(op, v, want)
		return r == true
	case "contains":
		return jContains(v, want) || strings.Contains(strings.ToLower(jString(v)), strings.ToLower(jString(want)))
	case "not_contains":
		return !(jContains(v, want) || strings.Contains(strings.ToLower(jString(v)), strings.ToLower(jString(want))))
	case "is_null":
		return v == nil
	case "is_not_null":
		return v != nil
	case "is_empty":
		return !jTruthy(v)
	case "is_not_empty":
		return jTruthy(v)
	}
	return false
}

// evalRules: SkyrimNet semantics: all required rules must pass; each rule combines its conditions with
// its logicalOperator; required: false rules are ignored.
func evalRules(rules []EligibilityRule, actor string) (bool, [][]CondResult) {
	ok := true
	var detail [][]CondResult
	for _, r := range rules {
		if !r.Required {
			continue
		}
		var res []CondResult
		pass := strings.EqualFold(r.LogicalOperator, "OR") == false
		anyPass := false
		for _, c := range r.Conditions {
			args := make([]any, len(c.Arguments))
			for i, a := range c.Arguments {
				args[i] = resolveArg(a, actor)
			}
			v, err := callDecorator(c.DecoratorName, args)
			cr := CondResult{Decorator: c.DecoratorName, Value: v, Op: c.ComparisonOperator, Expected: c.ExpectedValue}
			if err != nil {
				cr.Error = err.Error()
			} else {
				cr.Pass = compare(v, c.ComparisonOperator, jValue(c.ExpectedValue))
			}
			if cr.Pass {
				anyPass = true
			} else {
				pass = false
			}
			res = append(res, cr)
		}
		if strings.EqualFold(r.LogicalOperator, "OR") {
			pass = anyPass || len(r.Conditions) == 0
		}
		if !pass {
			ok = false
		}
		detail = append(detail, res)
	}
	return ok, detail
}

// eligibleFor: the enabled actions this actor may choose right now.
func eligibleFor(actor string) []*ActionDef {
	p, _, ok := resolveActor(actor)
	if !ok || p.Dead {
		return nil
	}
	var out []*ActionDef
	for _, a := range registeredActions() {
		if !actionEnabled(a.Name) {
			continue
		}
		if pass, _ := evalRules(a.File.EligibilityRules, actor); pass {
			// plugin actions (pluginhub.go) carry their own check too
			if strings.HasPrefix(a.Source, "plugin:") && a.eligible != nil {
				n := npcSnapshot(actor)
				if !a.eligible(p, n, currentWorld()) {
					continue
				}
			}
			out = append(out, a)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].File.DefaultPriority > out[j].File.DefaultPriority })
	return out
}

// renderDescription fills {{ player.name }} etc. in an action description for the prompt.
func renderDescription(a *ActionDef, actor string) string {
	if !strings.Contains(a.Description, "{") {
		return a.Description
	}
	out, err := renderString(a.Name, a.Description, map[string]any{"actor": actorInfo(actor), "player": playerInfo(), "npc": actorInfo(actor)})
	if err != nil {
		return a.Description
	}
	return out
}

// autoEvent (1.23): an event string for actions without a hand-written one, from what the action does.
func autoEvent(a *ActionDef) string {
	past := actionPast(a.Name)
	if strings.HasPrefix(past, "did: ") {
		e := strings.TrimSpace(a.Effect)
		if e == "" {
			return "{{ actor.name }} did " + a.Name
		}
		past = "did this: " + e
	}
	past = strings.ReplaceAll(past, "the player", "{{ player.name }}")
	return "{{ actor.name }} " + past
}

// actionEligibleNow (1.31): the YAML rules and, for plugin actions, their own check (what the dashboard shows
// under "who can call it now" is what the AI is really offered).
func actionEligibleNow(a *ActionDef, actor string) bool {
	if pass, _ := evalRules(a.File.EligibilityRules, actor); !pass {
		return false
	}
	if strings.HasPrefix(a.Source, "plugin:") && a.eligible != nil {
		p, _, ok := resolveActor(actor)
		if !ok {
			return false
		}
		return a.eligible(p, npcSnapshot(actor), currentWorld())
	}
	return true
}
