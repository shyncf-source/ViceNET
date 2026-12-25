package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Quick bios (1.15): before an ambient NPC says anything, the Meta role writes a short, grounded sketch of who
// they are from everything the game says about them: ped model (kind, age, style, outfit, wealth), group,
// what they're doing (the game's scenario, e.g. sit_ground_backonwall_beg), where (district, street, the
// shops around), what they carry, cash, their vehicle. It keeps ambient talk in character (no 5G rants from
// a corporate lawyer in a suit) and is the reference for the full bio when they get one.

type QuickBio struct {
	Occupation  string         `json:"occupation"`
	Age         int            `json:"age"`
	Personality string         `json:"personality"`
	Background  string         `json:"background"`
	SpeechStyle string         `json:"speech_style"`
	TalksAbout  string         `json:"talks_about"`
	Avoid       string         `json:"avoid"`
	Wealth      string         `json:"wealth"`
	Hometown    string         `json:"hometown,omitempty"` // visitors: where they really live
	Facts       string         `json:"facts"`              // what the game told us, for the record
	Public      *PublicProfile `json:"public,omitempty"`   // 1.18: what anyone can see (schedule.go)
	Schedule    []ScheduleItem `json:"schedule,omitempty"` // 1.18: their usual day
	Home        *Address       `json:"home,omitempty"`     // 1.18: where they live (residential), until a full bio
	Made        time.Time      `json:"made"`
}

var (
	qbMu      sync.Mutex
	qbPending = map[string]chan struct{}{}
	qbSem     = make(chan struct{}, 2)
	qbFailed  = map[string]struct {
		n     int
		until time.Time
	}{} // (1.28) failed quick bios: back off, give up after three
)

// gameFacts: everything the game tells us about this person, as plain lines.
func gameFacts(n NPC, p Ped, s *Snapshot) string {
	var f []string
	if n.PedType != "" {
		f = append(f, "Game ped type: "+n.PedType)
	}
	if n.ModelName != "" {
		f = append(f, "Game model: "+n.ModelName)
	}
	if j := modelJob(n.ModelName); j != "" { // (2.0.25)
		f = append(f, "Their job, fixed by the game's model: "+j+". Write exactly this as their occupation.")
	}
	g := "male"
	if !n.Male {
		g = "female"
	}
	f = append(f, fmt.Sprintf("Sex: %s", g))
	if pp := parseModelName(n.ModelName); pp.Wealth != "" || pp.Style != "" {
		if pp.Style != "" {
			f = append(f, "Look (from the model): "+strings.TrimSpace(pp.Style+" "+pp.Outfit))
		}
		if pp.Wealth != "" {
			f = append(f, "Money (from the model): "+wealthBand(pp.Wealth))
		}
	}
	if _, _, l, ok := ageBand(n); ok {
		f = append(f, "Age (from the model): "+l+". Their age MUST be in this range")
	}
	switch visitorKind(n) {
	case "tourist":
		f = append(f, "Visitor: the game made them a tourist. They don't live in Vice City: they're here on vacation and staying at a hotel")
	case "international":
		f = append(f, "Visitor: an international tourist, from another country, on vacation and staying at a hotel")
	case "snowbird":
		f = append(f, "Visitor: a snowbird: a retiree from up north who spends the winter in Leonida")
	}
	if gt := groupText(n.Group); gt != "" {
		f = append(f, "Relationship group: "+gt)
	} else if n.Group != "" {
		f = append(f, "Relationship group: "+n.Group)
	}
	if sc := scenarioName(p.Scnt); sc != "" {
		f = append(f, "Doing (the game's scenario): "+sc)
	}
	f = append(f, "State: "+pedState(p))
	if s != nil {
		for _, c := range companionsOf(s, n.ID) {
			cn := npcSnapshot(c.ID)
			line := "Out together with: " + lookOf(c)
			if cn.Quick != nil && cn.Quick.Occupation != "" {
				line += " (" + cn.Name + ", " + cn.Quick.Occupation + ")"
			}
			f = append(f, line+": a partner, family member or friend; make them fit each other")
		}
	}
	if s != nil {
		f = append(f, "Where: "+locationAt(p.X, p.Y, s.Player.Interior, s.Player.Street, s.Player.Cross).Text())
		if sp := spotsText(p.X, p.Y, 0, 300, 5); sp != "" {
			f = append(f, "Around: "+sp)
		}
		f = append(f, "Time: "+clockText(s))
	}
	if w := wearingOf(n.ID); w != "" { // (2.1.28) a clue, not something to describe
		f = append(f, "What they have on (reference only: let it tell you their job, money, taste, plans and where they're headed; don't describe their clothes in the bio): "+w)
	}
	if len(n.Items) > 0 {
		f = append(f, "Carrying: "+strings.Join(n.Items, ", "))
	}
	f = append(f, fmt.Sprintf("Cash on them: $%d", p.Cash))
	if wh := workplaceHint(p.ID); wh != "" {
		f = append(f, "Workplace hint: "+wh)
	}
	if fs := firstSeenText(n); fs != "" {
		f = append(f, fs) // (2.0.13)
	}
	return strings.Join(f, "\n")
}

// wealthBand: what the model's wealth tag means for a job.
func wealthBand(w string) string {
	switch w {
	case "low":
		return "low: working poor or broke (minimum-wage jobs, day labor, between jobs, benefits)"
	case "mid":
		return "middle class: steady jobs with some training or a desk (office worker, nurse, teacher, tradesman, store manager, small business owner, cop, mechanic with his own bay). Not minimum wage, not rich"
	case "high":
		return "well off: professionals, executives, business owners, old money, retirees with money"
	}
	return w
}

// ensureQuickBio writes one in the background (or waits up to `wait` for it); never for story characters.
func ensureQuickBio(id string, wait time.Duration) {
	n := npcSnapshot(id)
	if n.Key == "" || n.Quick != nil || n.Bio != nil || n.Persistent || !roleUsable("meta") || !C().QuickBios {
		return
	}
	qbMu.Lock()
	if f := qbFailed[n.Key]; f.n >= 3 || time.Now().Before(f.until) {
		qbMu.Unlock()
		return // (1.28) it failed lately (or three times): no new call every 1.5 seconds
	}
	ch, busy := qbPending[n.Key]
	if !busy && !bioAllowed(id, n.Key) {
		qbMu.Unlock()
		return // (2.0.31) 10 bios per 5 minutes, except for the person the player talks to
	}
	if !busy {
		ch = make(chan struct{})
		qbPending[n.Key] = ch
		go func() {
			defer func() {
				qbMu.Lock()
				delete(qbPending, n.Key)
				qbMu.Unlock()
				close(ch)
			}()
			qbSem <- struct{}{}
			defer func() { <-qbSem }()
			if x := npcSnapshot(n.Key); x.Quick != nil || x.Bio != nil {
				return // written meanwhile
			}
			if wait == 0 && replyTo() != id && replyTo() != n.Key {
				waitPlayerFirst(20 * time.Second) // (2.2.40) a bio nobody waits for doesn't go alongside your reply
			}
			if err := writeQuickBio(id); err != nil {
				logf("quick bio for %s: %v", n.Name, err)
				qbMu.Lock()
				f := qbFailed[n.Key]
				f.n++
				f.until = time.Now().Add(time.Duration(2*f.n) * time.Minute)
				qbFailed[n.Key] = f
				qbMu.Unlock()
			}
		}()
	}
	qbMu.Unlock()
	if wait > 0 {
		select {
		case <-ch:
		case <-time.After(wait):
		}
	}
}

func writeQuickBio(id string) error {
	s := currentWorld()
	n := npcSnapshot(id)
	p, _ := s.ped(id)
	facts := gameFacts(n, p, s)
	so := scheduleOptions(n, p.X, p.Y, p.Cash, true)
	prompt := renderPrompt("quick_bio", map[string]any{"Setting": renderPrompt("setting", nil), "Name": firstNonEmpty(n.First, n.Name), "Facts": facts, "MiddleRule": middleNameRule(),
		"ScheduleOptions": so.Text, "TraitKeys": traitKeysText(), "TraitGuidance": traitGuidance})
	out, err := chatMin(charRole(), []Msg{{Role: "user", Content: prompt}}, n.Name+" (quick bio)", 3000)
	if err != nil {
		return err
	}
	var q QuickBio
	m := jsonObjRe.FindString(out)
	if m == "" || json.Unmarshal([]byte(looseJSON(m)), &q) != nil {
		return fmt.Errorf("not JSON")
	}
	q.Facts, q.Made = facts, time.Now()
	var nm struct {
		First  string `json:"first_name"`
		Middle string `json:"middle_name"`
		Last   string `json:"last_name"`
	}
	_ = json.Unmarshal([]byte(m), &nm)
	var tr struct {
		Traits json.RawMessage `json:"traits"`
	}
	_ = json.Unmarshal([]byte(m), &tr)
	sr := parseSchedReply(m)
	q.Public = sr.Public
	if len(so.Home) > 0 {
		q.Home = pickAddress(so.Home, sr.HomeOption)
		if q.Home != nil && q.Home.Visitor {
			q.Home.Hometown = q.Hometown
		}
	}
	q.Schedule = resolveSchedule(sr.Schedule, q.Home, so, visitorKind(n) != "")
	skip := false
	withNPC(id, func(x *NPC) {
		// (2.0.53) checked again now: the entity may belong to a persistent person by now (a respawn links it while
		// the sketch is being written). Their bio, name and job stay; the sketch is dropped.
		if x.Persistent || x.Bio != nil || x.Quick != nil {
			skip = true
			return
		}
		x.Quick = &q
		if q.Occupation != "" {
			x.Occupation = q.Occupation
		}
		enforceModelJob(x)          // (2.0.25) the model's job wins
		q.Age = clampAge(*x, q.Age) // the model's age band wins over the writer's guess
		if q.Age > 0 {
			x.Age = q.Age
		}
		if len(x.TraitVals) == 0 {
			x.TraitVals = fillTraits(*x, parseTraits(tr.Traits)) // (1.25) written with the quick bio
		}
	})
	if skip {
		docWrite("bio", npcName(id)+": quick bio dropped (they're someone with a bio already)")
		return nil
	}
	setNameParts(id, nm.First, nm.Middle, nm.Last)
	publish("bio", npcName(id), "Quick bio: "+truncate(q.Occupation+" · "+q.Personality, 140), nil)
	return nil
}

// quickBioText: the block for prompts while there's no full bio.
func quickBioText(q *QuickBio) string {
	var b strings.Builder
	sec := func(t, v string) {
		if strings.TrimSpace(v) != "" {
			fmt.Fprintf(&b, "### %s\n%s\n", t, strings.TrimSpace(v))
		}
	}
	sec("Occupation", q.Occupation)
	sec("Personality", q.Personality)
	if q.Hometown != "" {
		sec("From", q.Hometown+" (visiting Vice City)")
	}
	sec("Background", q.Background)
	sec("Speech style", q.SpeechStyle)
	sec("Talks about", q.TalksAbout)
	sec("Never talks about", q.Avoid)
	return b.String()
}

// runQuickBios: people coming into range get one before they speak.
func runQuickBios() {
	t := time.NewTicker(1500 * time.Millisecond)
	for range t.C {
		s := currentWorld()
		if s == nil || !gameActive() || !C().QuickBios {
			continue
		}
		for _, p := range s.Peds {
			if p.Human && !p.Dead && !p.Prot && p.PC == 0 && s.distToPlayer(p) <= nearbyR() {
				getNPC(p.ID)
				ensureQuickBio(p.ID, 0)
				if n := npcSnapshot(p.ID); len(n.TraitVals) == 0 && (n.Bio != nil || (n.Quick != nil && n.Quick.Made.Before(time.Now().Add(-20*time.Second)))) {
					ensureTraits(p.ID) // (1.25) people met before traits existed
				}
			}
		}
	}
}

// looseJSON (2.0.31): the model sometimes gives a list where a sentence is expected ("talks_about": ["x", "y"])
// or a number as text ("age": "34"); every quick bio failed on that ("not JSON") and was asked for again and
// again. Lists become one "; "-joined text, a numeric age text becomes a number.
func looseJSON(s string) string {
	var m map[string]any
	if json.Unmarshal([]byte(s), &m) != nil {
		return s
	}
	for _, k := range []string{"occupation", "personality", "background", "speech_style", "talks_about", "avoid", "wealth", "hometown"} {
		switch v := m[k].(type) {
		case []any:
			var parts []string
			for _, x := range v {
				parts = append(parts, fmt.Sprint(x))
			}
			m[k] = strings.Join(parts, "; ")
		case float64, bool:
			m[k] = fmt.Sprint(v)
		}
	}
	if a, ok := m["age"].(string); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(strings.Fields(a + " 0")[0])); err == nil {
			m["age"] = n
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return s
	}
	return string(b)
}
