package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// Decorators (SkyrimNet's name for template functions that read the game): prompts, triggers, action
// eligibility rules and the ViceNet API all use this one registry. Mods add their own through the API
// (POST /api/v1/decorators) with a fixed value, a template, or a callback URL ViceNet asks for the value.

type Decorator struct {
	Name        string   `json:"name"`
	Category    string   `json:"category"`
	Description string   `json:"description"`
	Args        []string `json:"args"`
	Returns     string   `json:"returns"`
	Example     string   `json:"example,omitempty"`
	Source      string   `json:"source"` // builtin, or the mod that registered it
	Mode        string   `json:"mode,omitempty"`
	Value       any      `json:"value,omitempty"`
	Template    string   `json:"template,omitempty"`
	URL         string   `json:"url,omitempty"`
	// (2.2.37) optional, for the dialogue context compiler: when this decorator's output goes into a line
	IncludeInDialogue bool     `json:"includeInDialogue,omitempty"` // put its output in dialogue lines (called with the speaker)
	Topics            []string `json:"topics,omitempty"`            // only when what's said is about one of these
	NPCStates         []string `json:"npcStates,omitempty"`         // only in these states (companion, in_vehicle, combat, at_work...)
	Priority          int      `json:"priority,omitempty"`
	TokenBudget       int      `json:"tokenBudget,omitempty"` // trimmed (at a sentence boundary) to about this many tokens
	Essential         bool     `json:"essential,omitempty"`   // never cut by the budget
	Actions           []string `json:"actions,omitempty"`     // included whenever one of these actions is shortlisted
	fn                jFunc
}

var (
	decoMu     sync.RWMutex
	decorators = map[string]*Decorator{}
)

func deco(category, name, args, returns, desc, example string, fn jFunc) {
	var a []string
	if args != "" {
		a = strings.Split(args, ", ")
	}
	decorators[name] = &Decorator{Name: name, Category: category, Args: a, Returns: returns, Description: desc, Example: example, Source: "builtin", fn: fn}
}

func templateFuncs() map[string]jFunc {
	decoMu.RLock()
	defer decoMu.RUnlock()
	m := make(map[string]jFunc, len(decorators))
	for k, d := range decorators {
		m[k] = d.fn
	}
	return m
}

func decoratorList() []*Decorator {
	decoMu.RLock()
	defer decoMu.RUnlock()
	out := make([]*Decorator, 0, len(decorators))
	for _, d := range decorators {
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

func callDecorator(name string, args []any) (any, error) {
	decoMu.RLock()
	d := decorators[name]
	decoMu.RUnlock()
	if d == nil {
		return nil, fmt.Errorf("no decorator %q", name)
	}
	for i := range args {
		args[i] = jValue(args[i])
	}
	v, err := d.fn(args)
	return jValue(v), err
}

// registerExternalDecorator: a mod's decorator (SkyrimNet RegisterDecorator). mode: value | template | url.
func registerExternalDecorator(d Decorator) error {
	if d.Name == "" {
		return fmt.Errorf("name is required")
	}
	decoMu.Lock()
	defer decoMu.Unlock()
	if old := decorators[d.Name]; old != nil && old.Source == "builtin" {
		return fmt.Errorf("%q is a built-in decorator", d.Name)
	}
	if d.Category == "" {
		d.Category = "Mods"
	}
	dd := d
	switch d.Mode {
	case "value", "":
		dd.Mode = "value"
		dd.fn = func(args []any) (any, error) {
			decoMu.RLock()
			defer decoMu.RUnlock()
			if x := decorators[dd.Name]; x != nil {
				return x.Value, nil
			}
			return nil, nil
		}
	case "template":
		if _, err := parseTemplate(d.Name, d.Template); err != nil {
			return err
		}
		dd.fn = func(args []any) (any, error) {
			return renderString(dd.Name, dd.Template, map[string]any{"args": args, "player": playerInfo()})
		}
	case "url":
		if !strings.HasPrefix(d.URL, "http://127.0.0.1") && !strings.HasPrefix(d.URL, "http://localhost") {
			return fmt.Errorf("callback URLs must be on this PC (http://127.0.0.1:...)")
		}
		cache := map[string]struct {
			v  any
			at time.Time
		}{}
		var cmu sync.Mutex
		dd.fn = func(args []any) (any, error) {
			key, _ := json.Marshal(args)
			cmu.Lock()
			if c, ok := cache[string(key)]; ok && time.Since(c.at) < time.Second {
				cmu.Unlock()
				return c.v, nil
			}
			cmu.Unlock()
			body, _ := json.Marshal(map[string]any{"decorator": dd.Name, "args": args})
			cl := &http.Client{Timeout: 400 * time.Millisecond}
			resp, err := cl.Post(dd.URL, "application/json", bytes.NewReader(body))
			if err != nil {
				return nil, err
			}
			defer resp.Body.Close()
			var out struct {
				Value any `json:"value"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
				return nil, err
			}
			cmu.Lock()
			cache[string(key)] = struct {
				v  any
				at time.Time
			}{out.Value, time.Now()}
			cmu.Unlock()
			return out.Value, nil
		}
	default:
		return fmt.Errorf("mode must be value, template or url")
	}
	decorators[d.Name] = &dd
	return nil
}

func setDecoratorValue(name string, v any) bool {
	decoMu.Lock()
	defer decoMu.Unlock()
	d := decorators[name]
	if d == nil || d.Mode != "value" {
		return false
	}
	d.Value = v
	return true
}

// ---------------------------------------------------------------- actors

// resolveActor: "player", an entity reference, or an NPC key (pc:XXXXXXXX) -> the ped now.
func resolveActor(id string) (Ped, *NPC, bool) {
	s := currentWorld()
	if s == nil || id == "" || id == "player" || id == noID {
		return Ped{}, nil, false
	}
	npcMu.Lock()
	n := lookup(id)
	var cp *NPC
	if n != nil {
		c := *n
		cp = &c
		id = n.ID
	}
	npcMu.Unlock()
	p, ok := s.ped(id)
	if cp == nil && ok {
		cp = getNPC(id)
	}
	return p, cp, ok
}

func argStr(a []any, i int) string {
	if i < len(a) {
		return jString(a[i])
	}
	return ""
}

func argNum(a []any, i int, def float64) float64 {
	if i < len(a) && a[i] != nil {
		return jFloat(a[i])
	}
	return def
}

func actorID(v any) string {
	if m, ok := v.(map[string]any); ok {
		return jString(jGet(m, "UUID"))
	}
	return jString(v)
}

func posOf(id string) (float64, float64, float64, bool) {
	s := currentWorld()
	if s == nil {
		return 0, 0, 0, false
	}
	if id == "player" || id == "" {
		return s.Player.X, s.Player.Y, s.Player.Z, true
	}
	p, _, ok := resolveActor(id)
	return p.X, p.Y, p.Z, ok
}

func relRank(r int) int64 {
	switch r {
	case 0:
		return 4
	case 1:
		return 3
	case 2:
		return 1
	case 4:
		return -2
	case 5:
		return -4
	}
	return 0
}

func playerInfo() map[string]any {
	s := currentWorld()
	m := map[string]any{"UUID": "player", "name": playerName(), "isPlayer": true, "__str__": playerName()}
	if s == nil {
		return m
	}
	p := s.Player
	m["isFemale"] = !p.Male
	m["gender"] = map[bool]string{true: "male", false: "female"}[p.Male]
	m["health"] = int64(p.HP)
	m["maxHealth"] = int64(p.MaxHP)
	m["wantedLevel"] = int64(p.Wanted)
	m["inVehicle"] = p.Veh
	m["speedMph"] = math.Round(p.Speed * 2.237)
	m["isArmed"] = p.Armed
	m["isShooting"] = p.Shooting
	m["isInCombat"] = p.Combat
	m["isAiming"] = p.Aim != "" && p.Aim != noID
	m["aimTarget"] = p.Aim
	m["isIndoors"] = p.Interior != 0
	m["state"] = playerText(s)
	m["items"] = jValue(C().PlayerItems)
	return m
}

// actorInfo is decnpc(): everything ViceNet knows about one actor.
func actorInfo(id string) map[string]any {
	if id == "player" || id == "" {
		return playerInfo()
	}
	p, n, ok := resolveActor(id)
	if n == nil {
		return map[string]any{"UUID": id, "name": "someone", "isValid": false, "__str__": "someone"}
	}
	s := currentWorld()
	m := map[string]any{
		"UUID": n.ID, "key": n.Key, "name": n.Name, "isValid": ok && !p.Dead, "isFemale": !n.Male,
		"gender": map[bool]string{true: "male", false: "female"}[n.Male], "age": int64(n.Age), "occupation": n.Occupation,
		"traits": jValue(n.Traits), "mood": func() string { // (2.1.95) the in-game mood first, while it lasts
			if gm, _ := gameMoodOf(n.ID); gm != "" {
				return gm
			}
			return n.Mood
		}(), "moodWhy": func() string { _, w := gameMoodOf(n.ID); return w }(), "isPolice": n.Police, "group": n.Group, "isFollower": n.Following, "askedAlong": askedAlong(n.ID), "joinOK": n.Following || n.Guard || askedAlong(n.ID),
		"isBodyguard": n.Guard, "isPersistent": n.Persistent, "items": jValue(n.Items), "bucked": int64(n.Bucked),
		"voice": func() string { v, _ := effectiveVoice(*n); return v }(), "gameVoice": fmt.Sprintf("%08X", uint32(n.GameVoice)), "packages": jValue(packageNames(n.ID)),
		"memoryCount": int64(len(n.Memories)), "__str__": n.Name,
		"relationshipGroup": n.Group, "relationshipGroupMeaning": groupText(n.Group), "gameLabel": firstNonEmpty(n.GameLabel, gameLabel(n)),
		"vnId": n.VNID, "isPersisted": n.VNID != "", "previousName": n.PrevName, "nickname": n.Nickname, "dateOfBirth": n.DOB,
		"appearance": jValue(n.Appearance), "hasContact": hasContact(n.Key), "relationshipToPlayer": relationLevel(getRelation(n.Key, "player")),
		"vnUuid": n.UUID, "pedType": n.PedType, "modelName": n.ModelName, "modelKey": n.ModelKey, "populationType": popTypes[n.PopType],
	}
	if n.Bio != nil && n.Bio.Address != nil {
		m["homeAddress"] = n.Bio.Address.Text
		m["isHomeless"] = n.Bio.Address.Homeless
	}
	if n.Bio != nil && n.Bio.DateOfBirth != "" {
		m["dateOfBirth"] = n.Bio.DateOfBirth
	}
	if n.Bio != nil {
		m["bio"] = n.Bio.Summary
		m["personality"] = n.Bio.Personality
		m["background"] = n.Bio.Background
		m["appearance"] = n.Bio.Appearance
		m["speechStyle"] = n.Bio.SpeechStyle
	}
	m["numberTalkOK"] = numberTalkOK(*n) && !attackedPlayerRecently(n.Key) // (2.0.61) GiveContactToPlayer
	m["custAt"] = customerAt(id) != nil                                    // (2.2.11) ServeCustomer / TurnAwayCustomer
	cuSelf := customerOf(id)
	m["custSelf"] = cuSelf != nil && cuSelf.Stage == "talking" // CustomerDone
	_, _, handover := questHandover(n.VNID, "AcquireItem")
	m["questHandover"] = handover // (2.2.11) GiveItemToPlayer: a mission's hand-over
	if ev := bizVisitorOf(id); ev != nil && ev.Result != nil && ev.Result.Load() == 0 {
		m["bizOpen"] = true // (2.2.10) BizAgreed / BizRefused
	} else {
		m["bizOpen"] = false
	}
	_, ipOpen := inPersonOffer(n.Key)
	m["assistAskOpen"] = ipOpen                    // (2.2.38) AcceptAssistanceQuest / DeclineAssistanceQuest
	m["askedForNumber"] = playerAskedForNumber(*n) // (2.0.61) ShareNumber
	if ok && s != nil {
		m["canAskHelp"] = canAskInPerson(p, *n, s)                             // (2.2.38) RequestAssistance (the 2.2.38 build never set it)
		m["canAttackPlayer"], _ = canActorAttackTarget(p.ID, "player", "rule") // (2.2.39) the one hostility check
		m["health"] = int64(p.HP)
		m["isDead"] = p.Dead
		m["isInCombat"] = p.Combat
		m["inPlayerVehicle"] = p.Inpv
		m["isFleeing"] = p.Flee
		if p.Hr != nil { // (2.2.4) the game's own hearing check on the player (within 40 m)
			m["canHearPlayer"] = *p.Hr
		}
		m["isShooting"] = p.Shoot
		m["isArmed"] = p.Armed
		m["isKnockedDown"] = p.Ragdoll
		m["inVehicle"] = p.Veh
		m["isUsingScenario"] = p.Scen
		_, ec := nearestCar(s, p, false, 40)
		_, dc := nearestCar(s, p, true, 30)
		m["emptyCarNearby"], m["drivenCarNearby"] = ec, dc
		m["carNearby"] = len(s.Vehs) > 0
		near60 := false // (2.1.50) a car (not the player's) within 60 m: HijackCarForPlayer
		for _, v := range s.Vehs {
			if v.ID != "" && !v.Mine && math.Hypot(v.X-p.X, v.Y-p.Y) < 60 {
				near60 = true
				break
			}
		}
		m["carWithin60"] = near60
		if e, ok := employeeOf(p.ID); ok { // (2.1.60)
			m["isEmployee"] = true
			r, have := staffRoleOf(e.Role)
			m["roleHasOutfit"] = have && r.OutfitKey != ""
		} else {
			m["isEmployee"], m["roleHasOutfit"] = false, false
		}
		m["othersNearby"] = otherPeople(s, p.ID) > 0
		m["posture"] = postureOf(p)
		m["chattiness"] = math.Round(chattiness(p)*100) / 100
		m["atWork"] = atWork(p)
		m["isGuardRole"] = isGuard(p)
		m["cash"] = p.Cash
		m["relationship"] = relText(p.Rel)
		m["relationshipRank"] = relRank(p.Rel)
		m["hostileToPlayer"] = againstPlayerNow(p, *n)
		m["state"] = pedState(p)
		m["distance"] = math.Round(s.distToPlayer(p)*10) / 10
		m["isFollower"] = n.Following || p.Follower
		m["isWaiting"] = n.Waiting
		m["knowsNumbers"] = len(n.Numbers) > 0
		m["phone"] = n.Phone
		m["isBodyguard"] = n.Guard || p.Guard
		m["movement"] = moveText(p.Mv)
		m["footing"] = footText(p.Foot)
		m["weapon"] = weaponText(p.Wpn)
		m["weaponOnBack"] = weaponText(p.Bwpn)
		var with []string
		var withIDs []map[string]any // (2.0.13) the dashboard links each one
		for _, c := range companionsOf(s, p.ID) {
			with = append(with, otherFor(p.ID, c))
			cn := npcSnapshot(c.ID)
			withIDs = append(withIDs, map[string]any{"id": c.ID, "uuid": cn.UUID, "name": firstNonEmpty(cn.Name, lookOf(c)), "look": lookOf(c)})
		}
		m["with"] = strings.Join(with, ", ")
		m["with_ids"] = withIDs
		m["atWork"] = atWorkNow(s, p)
	}
	return m
}

func nearbyList(id string, radius float64) []any {
	s := currentWorld()
	if s == nil {
		return []any{}
	}
	x, y, z, ok := posOf(id)
	if !ok {
		return []any{}
	}
	type e struct {
		p Ped
		d float64
	}
	var l []e
	selfEntity := id
	if _, n, ok := resolveActor(id); ok && n != nil {
		selfEntity = n.ID
	}
	for _, p := range s.Peds {
		if !p.Human || p.Dead || p.ID == selfEntity {
			continue
		}
		d := dist(p.X, p.Y, p.Z, x, y, z)
		if d <= radius {
			l = append(l, e{p, d})
		}
	}
	sort.Slice(l, func(i, j int) bool { return l[i].d < l[j].d })
	out := []any{}
	if id != "player" && id != "" {
		out = append(out, map[string]any{"UUID": "player", "name": playerName(), "distance": math.Round(dist(s.Player.X, s.Player.Y, s.Player.Z, x, y, z)*10) / 10})
	}
	for _, x := range l {
		out = append(out, map[string]any{"UUID": x.p.ID, "name": npcName(x.p.ID), "distance": math.Round(x.d*10) / 10})
	}
	return out
}

func eventMaps(evs []Event) []any {
	out := []any{}
	for _, e := range evs {
		out = append(out, jValue(e.public()))
	}
	return out
}

var moods = []string{"neutral", "happy", "cheerful", "relaxed", "bored", "tired", "curious", "flirty", "amused", "proud",
	"annoyed", "angry", "furious", "anxious", "nervous", "scared", "terrified", "sad", "depressed", "suspicious",
	"disgusted", "drunk", "high", "stressed", "excited", "confident", "embarrassed", "jealous", "grateful", "hostile"}

func init() {
	// ---- Actor
	deco("Actor", "decnpc", "actor", "object", "Everything ViceNet knows about an actor: name, gender, age, occupation, traits, mood, police, group, follower/bodyguard, bio, items, cash, health, state, distance to the player, packages.", "{{ decnpc(npc.UUID).name }}",
		func(a []any) (any, error) { return actorInfo(actorID(argOr(a, 0))), nil })
	deco("Actor", "isValidActor", "actor", "bool", "True if the actor exists in the world right now and is alive.", "{% if isValidActor(target.UUID) %}",
		func(a []any) (any, error) {
			id := actorID(argOr(a, 0))
			if id == "player" {
				return true, nil
			}
			p, _, ok := resolveActor(id)
			return ok && !p.Dead, nil
		})
	deco("Actor", "get_actor_name", "actor", "string", "The actor's name.", "", func(a []any) (any, error) { return npcName(actorID(argOr(a, 0))), nil })
	boolDeco := func(name, desc string, f func(m map[string]any) bool) {
		deco("Actor", name, "actor", "bool", desc, "", func(a []any) (any, error) { return f(actorInfo(actorID(argOr(a, 0)))), nil })
	}
	boolDeco("is_follower", "Following the player (ViceNet companion or bodyguard).", func(m map[string]any) bool { return jTruthy(m["isFollower"]) })
	boolDeco("is_bodyguard", "The player's bodyguard.", func(m map[string]any) bool { return jTruthy(m["isBodyguard"]) })
	boolDeco("asked_along", "(2.2.34) The player (or one of their companions) asked them to come along in the last 2 minutes.", func(m map[string]any) bool { return jTruthy(m["askedAlong"]) })
	boolDeco("with_player_or_asked", "(2.2.34) Already with the player, or asked to come along in the last 2 minutes.", func(m map[string]any) bool { return jTruthy(m["joinOK"]) })
	boolDeco("knows_numbers", "Has other people's phone numbers (1.23).", func(m map[string]any) bool { return jTruthy(m["knowsNumbers"]) })
	boolDeco("customer_at_counter", "(2.2.11) At work with a walk-in customer in front of them (ServeCustomer / TurnAwayCustomer).", func(m map[string]any) bool { return jTruthy(m["custAt"]) })
	boolDeco("is_customer", "(2.2.11) A walk-in customer talking to the staff (CustomerDone).", func(m map[string]any) bool { return jTruthy(m["custSelf"]) })
	boolDeco("mission_handover", "(2.2.11) Hands the player something for a mission step they're in (AcquireItem).", func(m map[string]any) bool { return jTruthy(m["questHandover"]) })
	boolDeco("can_attack_player", "(2.2.39) They may attack the player: not a companion, and not a friend (Friend or closer) who's in the player's contacts.", func(m map[string]any) bool { return jTruthy(m["canAttackPlayer"]) })
	boolDeco("can_ask_player_for_help", "(2.2.38) They know the player well enough to ask him for help in person now (RequestAssistance): a contact, or a companion asking something small (Companion casual quests on); not asked lately.", func(m map[string]any) bool { return jTruthy(m["canAskHelp"]) })
	boolDeco("assistance_ask_open", "(2.2.38) They asked the player for help in person and it waits on his answer (AcceptAssistanceQuest / DeclineAssistanceQuest).", func(m map[string]any) bool { return jTruthy(m["assistAskOpen"]) })
	boolDeco("business_visit_open", "(2.2.10) On a business visit to the player's place that hasn't been decided yet (BizAgreed / BizRefused).", func(m map[string]any) bool { return jTruthy(m["bizOpen"]) })
	boolDeco("number_talk_ok", "(2.0.61) A real conversation with the player (3+ lines each way in the last 30 min) where numbers or plans came up, and they haven't attacked the player in the last 2 hours.", func(m map[string]any) bool { return jTruthy(m["numberTalkOK"]) })
	boolDeco("asked_for_number", "(2.0.61) The player asked them for a phone number in the last 5 minutes.", func(m map[string]any) bool { return jTruthy(m["askedForNumber"]) })
	boolDeco("is_waiting", "A follower or bodyguard told to wait (1.19).", func(m map[string]any) bool { return jTruthy(m["isWaiting"]) })
	boolDeco("is_police", "In the COP relationship group (Vice City police).", func(m map[string]any) bool { return jTruthy(m["isPolice"]) })
	boolDeco("is_in_combat", "Fighting right now.", func(m map[string]any) bool { return jTruthy(m["isInCombat"]) })
	boolDeco("is_hostile_to_player", "(2.0.9) Against the player right now: fighting them, the game has them hating/disliking the player, ViceNet has them as an enemy, or they came over to hurt the player.", func(m map[string]any) bool { return jTruthy(m["hostileToPlayer"]) })
	boolDeco("in_player_vehicle", "Riding in the player's vehicle.", func(m map[string]any) bool { return jTruthy(m["inPlayerVehicle"]) })
	boolDeco("is_dead", "Dead.", func(m map[string]any) bool { return jTruthy(m["isDead"]) })
	boolDeco("is_in_vehicle", "Sitting in a vehicle.", func(m map[string]any) bool { return jTruthy(m["inVehicle"]) })
	boolDeco("is_employee", "Works for the player (hired, 2.1.60).", func(m map[string]any) bool { return jTruthy(m["isEmployee"]) })
	boolDeco("role_has_outfit", "Their role (as the player's employee) has an outfit set (2.1.60).", func(m map[string]any) bool { return jTruthy(m["roleHasOutfit"]) })
	boolDeco("car_within_60m", "A car that isn't the player's within 60 m (2.1.50).", func(m map[string]any) bool { return jTruthy(m["carWithin60"]) })
	boolDeco("empty_car_nearby", "An empty car within 40 m (1.17).", func(m map[string]any) bool { return jTruthy(m["emptyCarNearby"]) })
	boolDeco("driven_car_nearby", "Someone driving a car within 30 m (1.17).", func(m map[string]any) bool { return jTruthy(m["drivenCarNearby"]) })
	boolDeco("car_nearby", "Any vehicle close by (1.21).", func(m map[string]any) bool { return jTruthy(m["carNearby"]) })
	boolDeco("others_nearby", "Someone other than the player close by (1.21).", func(m map[string]any) bool { return jTruthy(m["othersNearby"]) })
	boolDeco("is_at_work", "Staff at work here, not a customer (1.17).", func(m map[string]any) bool { return jTruthy(m["atWork"]) })
	boolDeco("is_armed", "Holding a weapon.", func(m map[string]any) bool { return jTruthy(m["isArmed"]) })
	boolDeco("is_fleeing", "Running away in fear.", func(m map[string]any) bool { return jTruthy(m["isFleeing"]) })
	boolDeco("can_hear_player", "The game says they can hear the player right now (its own hearing check, within 40 m; 2.2.4).", func(m map[string]any) bool { return jTruthy(m["canHearPlayer"]) })
	boolDeco("is_knocked_down", "Ragdolled / on the ground.", func(m map[string]any) bool { return jTruthy(m["isKnockedDown"]) })
	boolDeco("is_using_scenario", "Playing a scenario (sitting, smoking, dancing...).", func(m map[string]any) bool { return jTruthy(m["isUsingScenario"]) })
	boolDeco("is_persistent", "A named character whose bio and memories persist across sessions.", func(m map[string]any) bool { return jTruthy(m["isPersistent"]) })
	boolDeco("is_female", "Female.", func(m map[string]any) bool { return jTruthy(m["isFemale"]) })
	deco("Actor", "get_health", "actor", "number", "Health points.", "", func(a []any) (any, error) { return actorInfo(actorID(argOr(a, 0)))["health"], nil })
	deco("Actor", "get_cash", "actor", "number", "Cash the ped carries (GET_PED_MONEY).", "", func(a []any) (any, error) { return actorInfo(actorID(argOr(a, 0)))["cash"], nil })
	deco("Actor", "get_mood", "actor", "string", "The actor's current mood.", "", func(a []any) (any, error) { return actorInfo(actorID(argOr(a, 0)))["mood"], nil })
	deco("Actor", "get_bio", "actor", "string", "The character profile text (bio).", "", func(a []any) (any, error) {
		_, n, _ := resolveActor(actorID(argOr(a, 0)))
		if n == nil {
			return "", nil
		}
		return bioText(*n), nil
	})
	deco("Actor", "get_group", "actor", "string", "Relationship group name (COP, GANG_1, CIVMALE...).", "", func(a []any) (any, error) { return actorInfo(actorID(argOr(a, 0)))["group"], nil })
	deco("Actor", "is_in_group", "actor, group", "bool", "In that relationship group (SkyrimNet's is_in_faction).", "{% if is_in_group(npc.UUID, \"COP\") %}", func(a []any) (any, error) {
		return strings.EqualFold(jString(actorInfo(actorID(argOr(a, 0)))["group"]), argStr(a, 1)), nil
	})
	inGroup := decorators["is_in_group"].fn
	decorators["is_in_faction"] = &Decorator{Name: "is_in_faction", Category: "Actor", Args: []string{"actor", "group"}, Returns: "bool", Description: "Alias of is_in_group (SkyrimNet name).", Source: "builtin", fn: inGroup}
	deco("Actor", "distance_between", "actorA, actorB", "number", "Distance in meters between two actors (either may be \"player\").", "{% if distance_between(npc.UUID, player.UUID) < 5 %}", func(a []any) (any, error) {
		ax, ay, az, ok1 := posOf(actorID(argOr(a, 0)))
		bx, by, bz, ok2 := posOf(actorID(argOr(a, 1)))
		if !ok1 || !ok2 {
			return 99999.0, nil
		}
		return math.Round(dist(ax, ay, az, bx, by, bz)*10) / 10, nil
	})
	deco("Actor", "distance_to_player", "actor", "number", "Distance to the player in meters.", "", func(a []any) (any, error) {
		ax, ay, az, ok1 := posOf(actorID(argOr(a, 0)))
		bx, by, bz, ok2 := posOf("player")
		if !ok1 || !ok2 {
			return 99999.0, nil
		}
		return math.Round(dist(ax, ay, az, bx, by, bz)*10) / 10, nil
	})
	deco("Actor", "is_hostile_to_actor", "actor, other", "bool", "Hostile relationship (only known towards the player).", "", func(a []any) (any, error) {
		m := actorInfo(actorID(argOr(a, 0)))
		return jInt(m["relationshipRank"]) <= -2 || jTruthy(m["isInCombat"]) && actorID(argOr(a, 1)) == "player", nil
	})
	deco("Actor", "get_relationship_rank", "actor, other", "number", "SkyrimNet-style rank -4 (enemy) .. 4 (companion), towards the player.", "", func(a []any) (any, error) {
		return actorInfo(actorID(argOr(a, 0)))["relationshipRank"], nil
	})
	deco("Actor", "units_to_meters", "units", "number", "GTA world units are meters already; returned unchanged (kept for SkyrimNet prompts).", "", func(a []any) (any, error) { return argNum(a, 0, 0), nil })

	// ---- Relationship groups (the game's factions)
	deco("Actor", "get_relationship_group", "actor", "string", "The game relationship group the actor belongs to (COP, CIVMALE, GANG_1, ...).", "{{ get_relationship_group(npc.UUID) }}",
		func(a []any) (any, error) { return actorInfo(actorID(argOr(a, 0)))["relationshipGroup"], nil })
	deco("Actor", "get_relationship_group_meaning", "actor", "string", "What the actor's relationship group means, in words.", "", func(a []any) (any, error) {
		return actorInfo(actorID(argOr(a, 0)))["relationshipGroupMeaning"], nil
	})
	deco("Actor", "get_game_label", "actor", "string", "The game's generic label for them (Local, Police Officer, ...).", "", func(a []any) (any, error) {
		return actorInfo(actorID(argOr(a, 0)))["gameLabel"], nil
	})

	// ---- Persistent NPCs
	deco("Persistent NPCs", "is_persisted", "actor", "bool", "The NPC is a persistent character in this save chain.", "{% if is_persisted(npc.UUID) %}", func(a []any) (any, error) {
		return isPersisted(actorID(argOr(a, 0))), nil
	})
	deco("Persistent NPCs", "get_persistent_id", "actor", "string", "The NPC's ViceNet ID (vn-0007), empty if not persistent.", "", func(a []any) (any, error) {
		return actorInfo(actorID(argOr(a, 0)))["vnId"], nil
	})
	deco("Persistent NPCs", "get_persistent_npcs", "", "list", "Every persistent NPC in this save chain: {id, name, dob, label, despawned}.", "", func(a []any) (any, error) {
		out := []any{}
		for _, n := range personas() {
			out = append(out, map[string]any{"id": n.VNID, "UUID": n.Key, "name": n.Name, "dob": n.DOB, "label": n.GameLabel, "despawned": n.Despawned})
		}
		return out, nil
	})
	deco("Persistent NPCs", "get_save_chain", "", "string", "The save chain persistent NPCs belong to.", "", func(a []any) (any, error) { return C().SaveChain, nil })
	deco("Persistent NPCs", "get_age", "actor", "number", "Age in years.", "", func(a []any) (any, error) { return actorInfo(actorID(argOr(a, 0)))["age"], nil })
	deco("Persistent NPCs", "get_date_of_birth", "actor", "string", "Date of birth (YYYY-MM-DD) of a persistent NPC.", "", func(a []any) (any, error) {
		return actorInfo(actorID(argOr(a, 0)))["dateOfBirth"], nil
	})
	deco("Persistent NPCs", "get_appearance", "actor", "object", "What they look like: description, build, skin, hair, tattoos, clothing, accessories.", "{{ get_appearance(npc.UUID).tattoos }}", func(a []any) (any, error) {
		return actorInfo(actorID(argOr(a, 0)))["appearance"], nil
	})

	// ---- Relationships (acquaintance / friendship)
	deco("Relationships", "get_relationship", "actorA, actorB", "object", "How two people know each other: level (stranger, met once, acquaintance, friend, close friend, enemy), familiarity, affinity (-100..100), interactions, contact.", "{{ get_relationship(npc.UUID, \"player\").level }}", func(a []any) (any, error) {
		r := getRelation(actorID(argOr(a, 0)), actorID(argOr(a, 1)))
		return relationMap(r, actorID(argOr(a, 0))), nil
	})
	deco("Phone", "get_phone_contacts", "", "list", "The player's phone contacts with their texts: {vn_id, name, level, unread, last}.", "{% for c in get_phone_contacts() %}{{ c.name }} {% endfor %}", func(a []any) (any, error) {
		var out []any
		for _, c := range contacts() {
			out = append(out, map[string]any{"vn_id": c.VNID, "UUID": c.Key, "name": c.Name, "level": c.Level, "unread": int64(c.Unread), "last": c.Last})
		}
		return out, nil
	})
	deco("Phone", "is_contact", "actor", "bool", "The NPC gave the player their number.", "{% if is_contact(npc.UUID) %}...{% endif %}", func(a []any) (any, error) {
		return getRelation(actorID(argOr(a, 0)), "player").Contact, nil
	})
	deco("Phone", "get_text_thread", "actor, count", "list", "The last texts between the NPC and the player: {from, text, ago}.", "", func(a []any) (any, error) {
		k := relKey(actorID(argOr(a, 0)))
		th := thread(k)
		nmax := 10
		if v, ok := argOr(a, 1).(int64); ok && v > 0 {
			nmax = int(v)
		}
		if len(th) > nmax {
			th = th[len(th)-nmax:]
		}
		var out []any
		for _, m := range th {
			out = append(out, map[string]any{"from": m.From, "text": m.Text, "ago": humanAgo(m.Time)})
		}
		return out, nil
	})
	deco("Phone", "get_meeting", "actor", "object", "A meeting the NPC agreed to over the phone: {place, state, ago}, or null.", "", func(a []any) (any, error) {
		if m := pendingMeeting(relKey(actorID(argOr(a, 0)))); m != nil {
			return map[string]any{"place": m.Place, "state": m.State, "ago": humanAgo(m.Created)}, nil
		}
		return nil, nil
	})
	deco("Relationships", "get_relationship_level", "actorA, actorB", "string", "stranger | met once | acquaintance | friend | close friend | enemy.", "", func(a []any) (any, error) {
		return relationLevel(getRelation(actorID(argOr(a, 0)), actorID(argOr(a, 1)))), nil
	})
	deco("Relationships", "get_familiarity", "actorA, actorB", "number", "How well they know each other (grows with every exchange).", "", func(a []any) (any, error) {
		return getRelation(actorID(argOr(a, 0)), actorID(argOr(a, 1))).Familiarity, nil
	})
	deco("Relationships", "get_affinity", "actorA, actorB", "number", "How much they like each other (-100..100).", "", func(a []any) (any, error) {
		return getRelation(actorID(argOr(a, 0)), actorID(argOr(a, 1))).Affinity, nil
	})
	deco("Relationships", "is_acquainted", "actorA, actorB", "bool", "They're at least acquaintances.", "", func(a []any) (any, error) {
		l := relationLevel(getRelation(actorID(argOr(a, 0)), actorID(argOr(a, 1))))
		return l == "acquaintance" || l == "friend" || l == "close friend" || l == "confidant", nil
	})
	deco("Relationships", "is_friend", "actorA, actorB", "bool", "They're friends (or close friends).", "", func(a []any) (any, error) {
		l := relationLevel(getRelation(actorID(argOr(a, 0)), actorID(argOr(a, 1))))
		return l == "friend" || l == "close friend" || l == "confidant", nil
	})
	deco("Relationships", "get_acquaintances", "actor, minFamiliarity?", "list", "Everyone the actor knows, closest first: [{with, with_name, level, familiarity, affinity, contact}].", "", func(a []any) (any, error) {
		return jValue(relationsOf(actorID(argOr(a, 0)), argNum(a, 1, 0.5))), nil
	})
	deco("Relationships", "has_contact", "actor", "bool", "The player has this NPC's phone number.", "", func(a []any) (any, error) { return hasContact(actorID(argOr(a, 0))), nil })
	deco("Relationships", "get_contacts", "", "list", "The NPCs whose numbers the player has.", "", func(a []any) (any, error) {
		out := []any{}
		for _, r := range relationsOf("player", 0) {
			if jTruthy(r["contact"]) {
				out = append(out, r)
			}
		}
		return out, nil
	})

	// ---- Location
	deco("World", "get_location", "actor?", "object", "Where the actor (or the player) is: country, state, region, district, street, crossing, landmark, building, indoors.", "{{ get_location(npc.UUID).street }}", func(a []any) (any, error) {
		return jValue(locationOf(actorID(argOr(a, 0)))), nil
	})
	deco("World", "get_street", "actor?", "string", "The street the actor (or the player) is on.", "", func(a []any) (any, error) { return locationOf(actorID(argOr(a, 0))).Street, nil })
	deco("World", "get_country", "", "string", "The country (and state).", "", func(a []any) (any, error) { return "United States (Leonida)", nil })

	// ---- Packages
	deco("Packages", "has_package", "actor, packageName", "bool", "True if the actor has that package right now (e.g. ViceNet_TalkPackage).", "{% if has_package(npc.UUID, \"ViceNet_TalkPackage\") %}[ENGAGED]{% endif %}",
		func(a []any) (any, error) { return hasPackage(actorID(argOr(a, 0)), argStr(a, 1)), nil })
	deco("Packages", "get_packages", "actor", "list", "The actor's active packages.", "", func(a []any) (any, error) { return jValue(packageList(actorID(argOr(a, 0)))), nil })

	// ---- Equipment / items
	deco("Equipment", "get_inventory", "actor", "list", "Items ViceNet tracks for the actor (the player's configured items for \"player\").", "", func(a []any) (any, error) {
		return actorInfo(actorID(argOr(a, 0)))["items"], nil
	})
	deco("Equipment", "has_item", "actor, item", "bool", "True if the actor has the item (loose match).", "", func(a []any) (any, error) {
		items := actorInfo(actorID(argOr(a, 0)))["items"]
		l, _ := items.([]any)
		var ss []string
		for _, x := range l {
			ss = append(ss, jString(x))
		}
		return hasItem(ss, argStr(a, 1)) >= 0, nil
	})

	// ---- Player
	deco("Player", "player", "", "object", "The player (also available as the variable player): name, gender, health, wantedLevel, inVehicle, isArmed, isAiming, state, items.", "{{ player.name }}", func(a []any) (any, error) { return playerInfo(), nil })
	deco("Player", "get_wanted_level", "", "number", "The player's wanted stars (0-5).", "", func(a []any) (any, error) { return playerInfo()["wantedLevel"], nil })
	deco("Player", "player_in_vehicle", "", "bool", "The player is in a vehicle.", "", func(a []any) (any, error) { return jTruthy(playerInfo()["inVehicle"]), nil })
	deco("Player", "player_is_armed", "", "bool", "The player holds a weapon.", "", func(a []any) (any, error) { return jTruthy(playerInfo()["isArmed"]), nil })
	deco("Player", "player_looking_at_vehicle", "", "bool", "The player is looking at a vehicle (the camera is on one).", "", func(a []any) (any, error) { // (2.0.31)
		s := currentWorld()
		return s != nil && s.Player.Look != nil && s.Player.Look.T == 2 && s.Player.Look.ID != "", nil
	})
	deco("Player", "player_is_aiming", "", "bool", "The player is aiming at someone.", "", func(a []any) (any, error) { return jTruthy(playerInfo()["isAiming"]), nil })
	deco("Player", "player_is_shooting", "", "bool", "The player is shooting.", "", func(a []any) (any, error) { return jTruthy(playerInfo()["isShooting"]), nil })
	deco("Player", "player_in_combat", "", "bool", "The player is fighting.", "", func(a []any) (any, error) { return jTruthy(playerInfo()["isInCombat"]), nil })
	deco("Player", "player_asked_number", "", "bool", "(2.1.28) The player asked for a number or contact in the last minute.", "", func(a []any) (any, error) { return playerAskedNumber(), nil })
	deco("Player", "player_said_calm_down", "", "bool", "(2.1.32) The player's last line (within 45 s) told people to calm down / stop fighting (\"relax, we're good now\").", "", func(a []any) (any, error) { return calmOrdered(), nil })
	deco("Player", "player_ordered_attack", "", "bool", "(2.1.28) The player's last line (within 45 s) explicitly told someone to attack (\"shoot him\", \"get that guy\").", "", func(a []any) (any, error) { return attackOrdered() != "", nil })
	deco("Player", "get_player_target", "", "string", "UUID of the ped the player aims at (empty if none).", "", func(a []any) (any, error) {
		t := jString(playerInfo()["aimTarget"])
		if t == noID {
			t = ""
		}
		return t, nil
	})
	deco("Player", "get_followers", "", "list", "The player's current followers and bodyguards.", "", func(a []any) (any, error) {
		out := []any{}
		for _, n := range allNPCs() {
			if n.Following {
				out = append(out, map[string]any{"UUID": n.ID, "name": n.Name, "isBodyguard": n.Guard})
			}
		}
		return out, nil
	})

	// ---- World / environment
	deco("World", "currentWeather", "", "object", "Weather now: name, next, temperature (estimated).", "{{ currentWeather().name }}", func(a []any) (any, error) {
		s := currentWorld()
		if s == nil {
			return map[string]any{"name": "unknown"}, nil
		}
		w, wet := weatherNow(s) // (2.0.88)
		return map[string]any{"name": w, "raining": wet, "next": weatherName(s.Weather.Next), "temperature": temperatureText(s, w), "hash": fmt.Sprintf("%08X", uint32(s.Weather.Prev))}, nil
	})
	deco("World", "gameTime", "", "string", "In-game date and time, written out.", "", func(a []any) (any, error) {
		if s := currentWorld(); s != nil {
			return clockText(s), nil
		}
		return "", nil
	})
	deco("World", "currentTime", "", "string", "Real-world time (HH:MM).", "", func(a []any) (any, error) { return time.Now().Format("15:04"), nil })
	deco("World", "short_time", "", "string", "In-game time like 9:41 PM.", "", func(a []any) (any, error) {
		s := currentWorld()
		if s == nil {
			return "", nil
		}
		h := s.Clock.H % 12
		if h == 0 {
			h = 12
		}
		ap := "AM"
		if s.Clock.H >= 12 {
			ap = "PM"
		}
		return fmt.Sprintf("%d:%02d %s", h, s.Clock.M, ap), nil
	})
	deco("World", "gameTimeJson", "", "object", "In-game clock: hour, minute, day, month, year, dayOfWeek, timeOfDay.", "", func(a []any) (any, error) {
		s := currentWorld()
		if s == nil {
			return map[string]any{}, nil
		}
		k := s.Clock
		dow := ""
		if k.Dow >= 0 && k.Dow < 7 {
			dow = dayNames[k.Dow]
		}
		return map[string]any{"hour": int64(k.H), "minute": int64(k.M), "day": int64(k.Day), "month": monthNames[month0(k.Mon)], "year": int64(k.Yr), "dayOfWeek": dow, "timeOfDay": timeOfDay(k.H)}, nil
	})
	deco("World", "location", "", "string", "Where the player is (district / interior).", "", func(a []any) (any, error) {
		if s := currentWorld(); s != nil {
			return describeLocation(s.Player.X, s.Player.Y, s.Player.Interior), nil
		}
		return "", nil
	})
	deco("World", "is_indoors", "", "bool", "The player is inside an interior.", "", func(a []any) (any, error) { return jTruthy(playerInfo()["isIndoors"]), nil })
	deco("World", "world_context", "", "string", "ViceNet's standard world block (place, time, weather, player).", "", func(a []any) (any, error) { return worldContext(currentWorld()), nil })

	// ---- Scene
	deco("Scene", "get_nearby_npc_list", "actor, radius?", "list", "People near the actor, closest first: [{UUID, name, distance}] (includes the player for NPCs).", "{% for p in get_nearby_npc_list(npc.UUID) %}{{ p.name }} {% endfor %}",
		func(a []any) (any, error) {
			return nearbyList(actorID(argOr(a, 0)), argNum(a, 1, C().HearingRadius)), nil
		})
	deco("Scene", "nearby_npc_count", "actor, radius?", "number", "How many other people are near the actor.", "", func(a []any) (any, error) {
		l := nearbyList(actorID(argOr(a, 0)), argNum(a, 1, C().HearingRadius))
		n := 0
		for _, x := range l {
			if jString(jGet(x, "UUID")) != "player" {
				n++
			}
		}
		return int64(n), nil
	})
	deco("Scene", "get_active_short_lived_events", "", "list", "All unexpired short-lived events.", "", func(a []any) (any, error) { return eventMaps(recentEvents("", 50)), nil })
	deco("Scene", "get_short_lived_events_by_type", "type", "list", "Unexpired events of one type.", "", func(a []any) (any, error) {
		var l []Event
		for _, e := range recentEvents("", 100) {
			if e.Type == argStr(a, 0) || e.Kind == argStr(a, 0) {
				l = append(l, e)
			}
		}
		return eventMaps(l), nil
	})
	deco("Scene", "get_short_lived_events_by_entity", "actor", "list", "Unexpired events the actor took part in or witnessed.", "", func(a []any) (any, error) {
		return eventMaps(recentEvents(actorID(argOr(a, 0)), 50)), nil
	})
	deco("Scene", "get_short_lived_events_count", "", "number", "How many short-lived events are active.", "", func(a []any) (any, error) { return int64(len(recentEvents("", 300))), nil })
	deco("Scene", "get_recent_events", "actor, max?", "list", "Recent events the actor saw, newest first.", "", func(a []any) (any, error) {
		return eventMaps(recentEvents(actorID(argOr(a, 0)), int(argNum(a, 1, 8)))), nil
	})
	deco("Scene", "get_recent_dialogue", "actor, max?", "string", "What the actor heard said around them recently (AI and vanilla lines).", "", func(a []any) (any, error) {
		return heardBy(actorID(argOr(a, 0)), int(argNum(a, 1, 10))), nil
	})
	deco("Scene", "get_scene_description", "", "string", "The latest Omnisight description of the screen.", "", func(a []any) (any, error) { s, _ := sceneDescription(); return s, nil })

	// ---- Memory
	deco("Memory", "get_relevant_memories", "actor, query?, max?", "list", "Memories recalled for the actor (semantic + time + actor + emotion + location + keyword scoring).", "{% for m in get_relevant_memories(npc.UUID, \"the player\", 5) %}- {{ m.content }}{% endfor %}",
		func(a []any) (any, error) {
			return jValue(recallMemories(actorID(argOr(a, 0)), argStr(a, 1), int(argNum(a, 2, 5)))), nil
		})
	deco("Memory", "get_memory_count", "actor", "number", "How many memories the actor has.", "", func(a []any) (any, error) { return int64(memoryCount(actorID(argOr(a, 0)))), nil })

	// ---- Mood
	deco("Mood", "moodsList", "", "list", "Moods NPCs can have.", "", func(a []any) (any, error) { return jValue(moods), nil })
	deco("Mood", "mood_description", "mood", "string", "A one-line description of a mood for prompts.", "", func(a []any) (any, error) {
		m := strings.ToLower(argStr(a, 0))
		if m == "" || m == "neutral" {
			return "calm and even", nil
		}
		return "feeling " + m, nil
	})

	// ---- Actions
	deco("Actions", "is_action_enabled", "name", "bool", "The action is enabled on the Actions page.", "", func(a []any) (any, error) { return actionEnabled(argStr(a, 0)), nil })
	deco("Actions", "get_eligible_actions", "actor", "list", "Names of the actions the actor may choose right now.", "", func(a []any) (any, error) {
		out := []any{}
		for _, x := range eligibleFor(actorID(argOr(a, 0))) {
			out = append(out, x.Name)
		}
		return out, nil
	})

	// ---- Game system
	deco("Game System", "is_caching_enabled", "", "bool", "Prompt caching is on (SkyrimNet cache layout).", "", func(a []any) (any, error) { return C().PromptCaching, nil })
	deco("Game System", "is_plugin_loaded", "name", "bool", "A ViceNet API mod with that name has registered itself.", "", func(a []any) (any, error) { return modLoaded(argStr(a, 0)), nil })
	deco("Game System", "is_game_connected", "", "bool", "The game is running and talking to ViceNet.", "", func(a []any) (any, error) { return isConnected(), nil })
	deco("Game System", "get_game_version", "", "number", "The game build ViceHook reported.", "", func(a []any) (any, error) { return gameInfo.Version, nil })
	deco("Game System", "vicenet_version", "", "string", "ViceNet's version.", "", func(a []any) (any, error) { return version, nil })

	// ---- String
	deco("String", "length", "value", "number", "Length of a string or list.", "{{ length(items) }}", func(a []any) (any, error) {
		switch x := argOr(a, 0).(type) {
		case string:
			return int64(len([]rune(x))), nil
		case []any:
			return int64(len(x)), nil
		case map[string]any:
			return int64(len(x)), nil
		}
		return int64(0), nil
	})
	deco("String", "join", "list, separator?", "string", "Join a list into text.", "{{ join(names, \", \") }}", func(a []any) (any, error) {
		l, _ := argOr(a, 0).([]any)
		sep := ", "
		if len(a) > 1 {
			sep = argStr(a, 1)
		}
		var ss []string
		for _, x := range l {
			ss = append(ss, jString(x))
		}
		return strings.Join(ss, sep), nil
	})
	strDeco := func(name, desc string, f func(s string) any) {
		deco("String", name, "text", "string", desc, "", func(a []any) (any, error) { return f(argStr(a, 0)), nil })
	}
	strDeco("lower", "Lowercase.", func(s string) any { return strings.ToLower(s) })
	strDeco("upper", "Uppercase.", func(s string) any { return strings.ToUpper(s) })
	strDeco("trim", "Trim spaces.", func(s string) any { return strings.TrimSpace(s) })
	strDeco("capitalize", "First letter uppercase.", func(s string) any {
		if s == "" {
			return s
		}
		r := []rune(s)
		return strings.ToUpper(string(r[0])) + strings.ToLower(string(r[1:]))
	})
	strDeco("title", "Title Case.", func(s string) any {
		w := strings.Fields(s)
		for i := range w {
			r := []rune(w[i])
			w[i] = strings.ToUpper(string(r[0])) + string(r[1:])
		}
		return strings.Join(w, " ")
	})
	strDeco("to_number", "Text to a number.", func(s string) any { return jFloat(s) })
	deco("String", "contains", "text|list, value", "bool", "Text contains text, or list contains value.", "", func(a []any) (any, error) {
		if s, ok := argOr(a, 0).(string); ok {
			return strings.Contains(strings.ToLower(s), strings.ToLower(argStr(a, 1))), nil
		}
		return jContains(argOr(a, 0), argOr(a, 1)), nil
	})
	deco("String", "starts_with", "text, prefix", "bool", "", "", func(a []any) (any, error) { return strings.HasPrefix(argStr(a, 0), argStr(a, 1)), nil })
	deco("String", "ends_with", "text, suffix", "bool", "", "", func(a []any) (any, error) { return strings.HasSuffix(argStr(a, 0), argStr(a, 1)), nil })
	deco("String", "replace", "text, old, new", "string", "", "", func(a []any) (any, error) { return strings.ReplaceAll(argStr(a, 0), argStr(a, 1), argStr(a, 2)), nil })
	deco("String", "split", "text, separator", "list", "", "", func(a []any) (any, error) { return jValue(strings.Split(argStr(a, 0), argStr(a, 1))), nil })
	deco("String", "is_array", "value", "bool", "", "", func(a []any) (any, error) { _, ok := argOr(a, 0).([]any); return ok, nil })
	deco("String", "string", "value", "string", "", "", func(a []any) (any, error) { return argStr(a, 0), nil })
	deco("String", "json", "value", "string", "JSON text of a value.", "", func(a []any) (any, error) { b, _ := json.Marshal(argOr(a, 0)); return string(b), nil })

	// ---- Utility
	deco("Utility", "random", "", "number", "A random whole number (use random % n).", "{% set i = random % 3 %}", func(a []any) (any, error) { return int64(rand.Intn(1 << 30)), nil })
	deco("Utility", "random_range", "min, max", "number", "Random whole number in [min, max].", "", func(a []any) (any, error) {
		lo, hi := jInt(argOr(a, 0)), jInt(argOr(a, 1))
		if hi < lo {
			lo, hi = hi, lo
		}
		return lo + rand.Int63n(hi-lo+1), nil
	})
	deco("Utility", "random_choice", "list", "any", "A random element.", "", func(a []any) (any, error) {
		l, _ := argOr(a, 0).([]any)
		if len(l) == 0 {
			return nil, nil
		}
		return l[rand.Intn(len(l))], nil
	})
	deco("Utility", "at", "list, index", "any", "Element at index (negative counts from the end).", "", func(a []any) (any, error) { return jAt(argOr(a, 0), jInt(argOr(a, 1))), nil })
	deco("Utility", "first", "list", "any", "", "", func(a []any) (any, error) { return jAt(argOr(a, 0), 0), nil })
	deco("Utility", "last", "list", "any", "", "", func(a []any) (any, error) { return jAt(argOr(a, 0), -1), nil })
	deco("Utility", "range", "n | start, end", "list", "", "", func(a []any) (any, error) {
		lo, hi := int64(0), jInt(argOr(a, 0))
		if len(a) > 1 {
			lo, hi = hi, jInt(a[1])
		}
		out := []any{}
		for i := lo; i < hi && i-lo < 10000; i++ {
			out = append(out, i)
		}
		return out, nil
	})
	deco("Utility", "default", "value, fallback", "any", "fallback when value is empty.", "{{ name | default(\"someone\") }}", func(a []any) (any, error) {
		if jTruthy(argOr(a, 0)) {
			return a[0], nil
		}
		return argOr(a, 1), nil
	})
	deco("Utility", "round", "number, digits?", "number", "", "", func(a []any) (any, error) {
		p := math.Pow(10, argNum(a, 1, 0))
		return math.Round(argNum(a, 0, 0)*p) / p, nil
	})
	deco("Utility", "int", "value", "number", "", "", func(a []any) (any, error) { return jInt(argOr(a, 0)), nil })
	deco("Utility", "float", "value", "number", "", "", func(a []any) (any, error) { return jFloat(argOr(a, 0)), nil })
	deco("Utility", "abs", "number", "number", "", "", func(a []any) (any, error) { return math.Abs(argNum(a, 0, 0)), nil })
	deco("Utility", "min", "a, b", "number", "", "", func(a []any) (any, error) { return math.Min(argNum(a, 0, 0), argNum(a, 1, 0)), nil })
	deco("Utility", "max", "a, b", "number", "", "", func(a []any) (any, error) { return math.Max(argNum(a, 0, 0), argNum(a, 1, 0)), nil })
	deco("Utility", "keys", "object", "list", "", "", func(a []any) (any, error) {
		m, _ := argOr(a, 0).(map[string]any)
		var k []string
		for x := range m {
			k = append(k, x)
		}
		sort.Strings(k)
		return jValue(k), nil
	})
	deco("Utility", "get", "object, key, fallback?", "any", "", "", func(a []any) (any, error) {
		if v := jGet(argOr(a, 0), argStr(a, 1)); v != nil {
			return v, nil
		}
		return argOr(a, 2), nil
	})
	deco("Utility", "slice", "list, start, end?", "list", "", "", func(a []any) (any, error) {
		l, _ := argOr(a, 0).([]any)
		lo, hi := int(argNum(a, 1, 0)), int(argNum(a, 2, float64(len(l))))
		lo, hi = max(0, min(lo, len(l))), max(0, min(hi, len(l)))
		if lo > hi {
			return []any{}, nil
		}
		return l[lo:hi], nil
	})
	deco("Utility", "reverse", "list", "list", "", "", func(a []any) (any, error) {
		l, _ := argOr(a, 0).([]any)
		out := make([]any, len(l))
		for i, x := range l {
			out[len(l)-1-i] = x
		}
		return out, nil
	})
	deco("Utility", "sort", "list", "list", "", "", func(a []any) (any, error) {
		l, _ := argOr(a, 0).([]any)
		out := append([]any{}, l...)
		sort.SliceStable(out, func(i, j int) bool {
			r, _ := jBinary("<", out[i], out[j])
			return r == true
		})
		return out, nil
	})
	// tests for "x is defined", "x is none", ...
	deco("Utility", "is_defined", "value", "bool", "", "", func(a []any) (any, error) { return argOr(a, 0) != nil, nil })
	deco("Utility", "is_none", "value", "bool", "", "", func(a []any) (any, error) { return argOr(a, 0) == nil, nil })
	deco("Utility", "is_number", "value", "bool", "", "", func(a []any) (any, error) {
		switch argOr(a, 0).(type) {
		case int64, float64:
			return true, nil
		}
		return false, nil
	})
	deco("Utility", "is_string", "value", "bool", "", "", func(a []any) (any, error) { _, ok := argOr(a, 0).(string); return ok, nil })
	deco("Utility", "is_empty", "value", "bool", "", "", func(a []any) (any, error) { return !jTruthy(argOr(a, 0)), nil })
	deco("Utility", "exists", "name", "bool", "Inja's exists(): a decorator with that name exists.", "", func(a []any) (any, error) {
		decoMu.RLock()
		defer decoMu.RUnlock()
		_, ok := decorators[argStr(a, 0)]
		return ok, nil
	})
}

func argOr(a []any, i int) any {
	if i < len(a) {
		return a[i]
	}
	return nil
}
