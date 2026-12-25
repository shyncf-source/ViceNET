package main

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// IntelEngine at your operations (2.1.60; reworked 2.1.64).
//
// Once a game day (IntelEngine setting: the chance, 40% by default) someone turns up at ONE of your workplaces:
// never two in a day, and never a second one while one is still going. The AI picks who, fitted to what goes on
// there (businessmen, the police, a gang after protection money, a rival crew, insurance, a delivery...). It comes
// 1 to 4 game hours after the day's roll.
//
// When it starts you get a notice and a pin on the place, and your people there know (and remember it after).
// Get within 200 m in the next 8 to 11 minutes (random) and they're there in whatever state it's reached: just
// pulling up, standing around waiting, already arguing with one of your people, in a fist fight with them, or (a
// racket or a rival crew) in a shootout. Their car is parked at the kerb nearby: a patrol car for the police,
// otherwise a car that fits who they are (never the same one every time). Once you're there it plays out: they
// talk to you, it's settled or fought out, and they leave (back to their car and off) or they're down. Then a
// notice says how it ended.
//
// Don't make it in time: the pin goes, and a notice says how it ended without you, and what it cost (taken from the
// manager's holdings) if it cost anything.

type bizEvent struct {
	Place   string
	X, Y, Z float64
	Kind    string
	Group   string
	Purpose string
	Deal    string // (2.1.95)
	Stage   string
	Leader  string
	Met     bool      // (2.1.75) they've reached the employee they came for
	Hostile bool      // (2.1.78) the player attacked one of them: they all fight
	MetAt   time.Time // (2.1.75)
	IDs     []string
	Car     string
	CarX    float64
	CarY    float64
	CarZ    float64
	Target  string // who they're dealing with: an employee's ped id, or "player"
	At      time.Time
	ToYou   *atomic.Bool // (2.2.6) the leader has started talking to you: no more lines at your people
	// (2.2.10) the two ways it ends, known to all of them from the start
	IfYes, IfNo, IfNoDo string
	Amount              int
	Payer               string
	Result              *atomic.Int32  // 0 open, 1 the player agreed, 2 the player refused
	QuestID             string         // (2.2.36) the quest that runs this visit (quest_bizvisit.go)
	cas                 *bizCasualties // (2.2.38) who of them went down, and the leader taking over
}

// bizCasualties (2.2.38): the group knows when one of them goes down: who, when, and who leads now.
type bizCasualties struct {
	mu     sync.Mutex
	down   map[string]time.Time
	leader string // the one talking for them now (the first one down: the next alive takes over)
}

func (ev *bizEvent) casualties() *bizCasualties {
	if ev.cas == nil {
		ev.cas = &bizCasualties{down: map[string]time.Time{}}
	}
	return ev.cas
}

// leaderNow: who talks for them now (the original leader unless they went down).
func (ev *bizEvent) leaderNow() string {
	if ev.cas == nil {
		return ev.Leader
	}
	ev.cas.mu.Lock()
	defer ev.cas.mu.Unlock()
	return firstNonEmpty(ev.cas.leader, ev.Leader)
}

// downList: names of the ones down.
func (ev *bizEvent) downList() []string {
	if ev.cas == nil {
		return nil
	}
	ev.cas.mu.Lock()
	defer ev.cas.mu.Unlock()
	var out []string
	for _, id := range ev.IDs {
		if _, d := ev.cas.down[id]; d {
			out = append(out, npcName(id))
		}
	}
	return out
}

// bizCasualtyCheck (2.2.38): someone of the group newly down: everyone there remembers it; the leader down → the
// next one standing speaks for them; with them not fighting and half or more of them down, the visit is
// interrupted (the rest leave). Returns an outcome when it ends the visit.
func bizCasualtyCheck(ev *bizEvent, s *Snapshot) string {
	c := ev.casualties()
	var fresh []string
	alive := []string{}
	for _, id := range ev.IDs {
		q, ok := s.ped(id)
		if !ok {
			continue
		}
		c.mu.Lock()
		_, known := c.down[id]
		if (q.Dead || q.Down) && !known {
			c.down[id] = time.Now()
			fresh = append(fresh, id)
		}
		c.mu.Unlock()
		if !q.Dead && !q.Down {
			alive = append(alive, id)
		}
	}
	if len(fresh) == 0 {
		return ""
	}
	var names []string
	for _, id := range fresh {
		names = append(names, npcName(id))
	}
	what := strings.Join(names, " and ") + " went down"
	for _, id := range alive {
		addMemory(id, fmt.Sprintf("At %s, %s (one of us, %s) right in front of me.", ev.Place, what, ev.Group))
	}
	for _, e := range func() []Employee { a, _ := staffAt(ev.Place); return a }() {
		addMemory(e.Key, fmt.Sprintf("At work at %s: %s (with %s, who'd come by).", ev.Place, what, ev.Group))
	}
	c.mu.Lock()
	cur := firstNonEmpty(c.leader, ev.Leader)
	_, leadDown := c.down[cur]
	if leadDown && len(alive) > 0 {
		c.leader = alive[0]
	}
	nl := c.leader
	c.mu.Unlock()
	if leadDown && len(alive) > 0 {
		retagIntent(cur, func(ci *convIntent) { ci.Live = nl })
		addMemory(nl, fmt.Sprintf("%s went down at %s: I'm the one speaking for us now.", npcName(cur), ev.Place))
		docWrite("intel", fmt.Sprintf("business visit at %s: %s (the leader) went down; %s speaks for them now", ev.Place, npcName(cur), npcName(nl)))
	}
	docWrite("intel", fmt.Sprintf("business visit at %s: %s", ev.Place, what))
	if !ev.Hostile && len(alive) > 0 && len(alive)*2 <= len(ev.IDs) && (ev.Result == nil || ev.Result.Load() == 0) {
		return fmt.Sprintf("%s: %s, and the rest of them left without finishing what they came for.", capFirst(ev.Group), what)
	}
	return ""
}

// bizNear (2.2.6): you're close enough that the leader is about to talk to you (or already is).
func (ev *bizEvent) bizNear() bool {
	if ev.ToYou != nil && ev.ToYou.Load() {
		return true
	}
	s := currentWorld()
	if s == nil {
		return false
	}
	lp, ok := s.ped(ev.Leader)
	if !ok {
		return false
	}
	return math.Hypot(lp.X-s.Player.X, lp.Y-s.Player.Y) <= 16
}

// bizPlan: the day's visit: planned at the roll, called at its hour, then played out or missed.
type bizPlan struct {
	Place     string
	X, Y, Z   float64
	Day       string
	Hour, Min int
	Pick      bizPick
	Announced time.Time
	Expire    time.Time // not there by then: it ends without you
	Spawned   bool
	Done      bool
	Ev        *bizEvent
}

type bizPick struct {
	Kind    string `json:"kind"`
	Group   string `json:"group"`
	Count   int    `json:"count"`
	Purpose string `json:"purpose"`
	TalkTo  string `json:"talk_to"`
	Mood    string `json:"mood"`
	Opener  string `json:"opener"`
	Deal    string `json:"deal,omitempty"`     // (2.1.95) the money, plainly: who pays whom, how much, for what
	IfYes   string `json:"if_yes,omitempty"`   // (2.2.10) what happens if the player agrees
	IfNo    string `json:"if_no,omitempty"`    // (2.2.10) what they do if the player refuses or tells them off
	IfNoDo  string `json:"if_no_do,omitempty"` // (2.2.10) attack | leave_angry | leave
	Amount  int    `json:"amount,omitempty"`   // (2.2.10) the money in the deal
	Payer   string `json:"payer,omitempty"`    // (2.2.10) player | them | none
}

var (
	bizMu        sync.Mutex
	bizPlans     []*bizPlan
	bizDayRolled string // the game day the daily roll was made for
	bizCheck     time.Time
	bizLastAt    = map[string]time.Time{}
)

var bizKinds = []string{"business_visit", "opportunity", "police_inquiry", "protection_racket", "rival_crew", "insurance", "delivery", "inspector", "customer_trouble"}

// (2.1.93) good news for the business, and trouble: visits take turns between them (see bizLean)
var bizGoodKinds = []string{"business_visit", "opportunity", "delivery"}
var bizBadKinds = []string{"police_inquiry", "protection_racket", "rival_crew", "customer_trouble", "inspector", "insurance"}

// BizVisit (2.1.93): one business visit and how it ended, so the next one can follow from it and isn't the same.
type BizVisit struct {
	Day     string `json:"day"`
	Place   string `json:"place"`
	Kind    string `json:"kind"`
	Group   string `json:"group"`
	Purpose string `json:"purpose"`
	Good    bool   `json:"good"`
	Outcome string `json:"outcome"`
}

// bizRecordLocked (staffMu held): a visit that's over goes into the history (the last 30 kept).
func bizRecordLocked(p *bizPlan, day, outcome string) {
	staff.BizHistory = append(staff.BizHistory, BizVisit{Day: day, Place: p.Place, Kind: p.Pick.Kind, Group: p.Pick.Group, Purpose: p.Pick.Purpose, Good: indexOf(bizGoodKinds, p.Pick.Kind) >= 0, Outcome: outcome})
	if n := len(staff.BizHistory); n > 30 {
		staff.BizHistory = staff.BizHistory[n-30:]
	}
}

// bizPlaceXY (2.2.6): where one of the player's places is (from the people posted there).
func bizPlaceXY(place string) (float64, float64, bool) {
	for _, e := range activeEmployees() {
		if strings.EqualFold(e.WorkName, place) {
			return e.WorkX, e.WorkY, true
		}
	}
	return 0, 0, false
}

// bizWhere (2.2.6): how a visit at other is described from place: "here" or "at <other>, a different place of
// <player>'s, 2.3 mi away". Each place is its own business: what happened at one didn't happen at another.
func bizWhere(place, other string) string {
	if strings.EqualFold(place, other) {
		return "HERE at " + place
	}
	d := ""
	if x1, y1, ok1 := bizPlaceXY(place); ok1 {
		if x2, y2, ok2 := bizPlaceXY(other); ok2 {
			d = ", " + distWords(math.Hypot(x2-x1, y2-y1)) + " away"
		}
	}
	return fmt.Sprintf("at %s (a COMPLETELY different place of %s's%s)", other, playerName(), d)
}

// bizRecent: the last n visits (newest last), the ones still going on included (no outcome yet).
func bizRecent(n int) []BizVisit {
	staffMu.Lock()
	h := append([]BizVisit(nil), staff.BizHistory...)
	staffMu.Unlock()
	bizMu.Lock()
	for _, p := range bizPlans {
		if !p.Done && p.Pick.Group != "" {
			h = append(h, BizVisit{Place: p.Place, Kind: p.Pick.Kind, Group: p.Pick.Group, Purpose: p.Pick.Purpose, Good: indexOf(bizGoodKinds, p.Pick.Kind) >= 0, Outcome: "(going on now)"})
		}
	}
	bizMu.Unlock()
	if len(h) > n {
		h = h[len(h)-n:]
	}
	return h
}

// bizNemesis (2.1.93): an enemy of the player whose turf is around this workplace (their home within 1.5 km, or
// the area where the grudge started is the workplace's area), who can send people after it.
type bizNem struct {
	Key, Name, Group, Why string
	Dist                  float64
}

func bizNemesesNear(x, y float64) []bizNem {
	nemMu.Lock()
	nemLoadLocked()
	var list []Nemesis
	for _, nm := range nemData.Nemeses {
		list = append(list, *nm)
	}
	nemMu.Unlock()
	for _, x := range llwNemeses() {
		dup := false
		for _, y := range list {
			dup = dup || y.Key == x.Key
		}
		if !dup {
			list = append(list, *x)
		}
	}
	li := locationAt(x, y, 0, 0, 0)
	var out []bizNem
	for i := range list {
		nm := &list[i]
		n, ok := personaByKey(nm.Key)
		if !ok || nm.Score < 12 || !storyHostileOK(n) || time.Since(nm.UsedAt) < 45*time.Minute {
			continue
		}
		d := -1.0
		if h := homeOf(n); h != nil && (h.X != 0 || h.Y != 0) {
			d = math.Hypot(h.X-x, h.Y-y)
		}
		near := d >= 0 && d < 1500
		for _, rs := range nm.Reasons {
			if rs.Where != "" && ((li.District != "" && strings.Contains(rs.Where, li.District)) || (li.Region != "" && strings.Contains(rs.Where, li.Region))) {
				near = true
			}
		}
		if !near {
			continue
		}
		out = append(out, bizNem{Key: nm.Key, Name: nm.Name, Group: nm.Group, Why: nemesisReason(nm), Dist: d})
	}
	return out
}

// bizLean (2.1.93): good news or trouble this time. About half and half, leaning away from what the last visits
// were, so neither runs on.
func bizLean(h []BizVisit) bool {
	pGood := 0.5
	if len(h) > 0 {
		if h[len(h)-1].Good {
			pGood = 0.3
		} else {
			pGood = 0.65
		}
		if len(h) > 1 && h[len(h)-1].Good == h[len(h)-2].Good {
			if h[len(h)-1].Good {
				pGood = 0.15
			} else {
				pGood = 0.8
			}
		}
	}
	return rand.Float64() < pGood
}

// bizKindsFor: the kinds for that lean, without the kinds of the last 2 visits (when that leaves any).
func bizKindsFor(good bool, h []BizVisit) []string {
	pool := bizBadKinds
	if good {
		pool = bizGoodKinds
	}
	recent := map[string]bool{}
	for i := len(h) - 1; i >= 0 && i >= len(h)-2; i-- {
		recent[h[i].Kind] = true
	}
	var out []string
	for _, k := range pool {
		if !recent[k] {
			out = append(out, k)
		}
	}
	if len(out) == 0 {
		return pool
	}
	return out
}

func gameDayKey(s *Snapshot) string {
	return fmt.Sprintf("%04d-%02d-%02d", s.Clock.Yr, s.Clock.Mon, s.Clock.Day)
}

// bizActive: the visit going on (called and not over), or nil.
func bizActiveLocked() *bizPlan {
	for _, p := range bizPlans {
		if !p.Done && !p.Announced.IsZero() {
			return p
		}
	}
	return nil
}

func bizPendingLocked() *bizPlan {
	for _, p := range bizPlans {
		if !p.Done {
			return p
		}
	}
	return nil
}

// bizBlips: the pin on the place while it's going on.
func bizBlips() [][4]string {
	bizMu.Lock()
	defer bizMu.Unlock()
	p := bizActiveLocked()
	if p == nil {
		return nil
	}
	return [][4]string{{fmt.Sprintf("%.1f", p.X), fmt.Sprintf("%.1f", p.Y), fmt.Sprintf("%.1f", p.Z), truncate(capFirst(p.Pick.Group)+" at "+p.Place+": "+p.Pick.Purpose, 90)}}
}

// bizAnnounced: a visit was called for that place in the last hour.
func bizAnnounced(place string) bool {
	bizMu.Lock()
	defer bizMu.Unlock()
	for _, p := range bizPlans {
		if strings.EqualFold(p.Place, place) && !p.Announced.IsZero() && time.Since(p.Announced) < time.Hour {
			return true
		}
	}
	return false
}

// bizNote: your companions, and your people at that place, know what's going on there while it is.
func bizNote(n NPC) []string {
	bizMu.Lock()
	p := bizActiveLocked()
	var cp bizPlan
	var ev bizEvent
	if p != nil {
		cp = *p
		if p.Ev != nil {
			ev = *p.Ev
		}
	}
	bizMu.Unlock()
	if p == nil {
		return nil
	}
	e, isStaff := employeeByKey(n.Key)
	atPlace := isStaff && strings.EqualFold(e.WorkName, cp.Place)
	if atPlace {
		return nil // in their bio (jobSection: bizNoteStaff)
	}
	if !isCompanionNPC(n) {
		return nil
	}
	state := "waiting there for " + playerName()
	if cp.Spawned {
		state = map[string]string{"arrived": "just pulled up", "waiting": "standing around waiting for " + playerName(), "talking": "arguing with the staff",
			"fight": "in a fist fight with the staff", "shootout": "in a shootout with the staff"}[ev.Stage]
	}
	if atPlace {
		return []string{fmt.Sprintf("RIGHT NOW at your work (%s): %s turned up %s (%s), and they're %s. %s has been told and is on the way (or not).", cp.Place, cp.Pick.Group, humanAgo(cp.Announced), cp.Pick.Purpose, state, playerName())}
	}
	return []string{fmt.Sprintf("At %s, one of %s's places of business, %s turned up %s: %s. They're %s.", cp.Place, playerName(), cp.Pick.Group, humanAgo(cp.Announced), cp.Pick.Purpose, state)}
}

func bizTick(s *Snapshot) {
	ip := pluginByID("intel")
	if ip == nil || !pluginEnabled("intel") || !ip.on("story_business") || s == nil || time.Since(bizCheck) < 15*time.Second {
		return
	}
	bizCheck = time.Now()
	day := gameDayKey(s)
	now := s.Clock.H*60 + s.Clock.M
	// the day's roll: one visit at ONE of your places, never two in a day, never while one is on
	bizMu.Lock()
	pending := false
	for _, p := range bizPlans {
		if !p.Done {
			pending = true
		}
	}
	roll := bizDayRolled != day && !pending
	plannedToday := false
	for _, p := range bizPlans {
		if p.Day == day {
			plannedToday = true
		}
	}
	if plannedToday {
		roll = false // one already planned for today
	}
	bizMu.Unlock()
	if !pending && !plannedToday {
		// kept across restarts: never a second roll for the same game day, unless (2.2.4) that day's visit never
		// happened (it was planned, then the game closed before it came: plans aren't saved, and the day was marked
		// done for good: no visit at all on 2019-10-25 after 22:55 the night before), or the game's date hasn't
		// moved in 100 minutes of real time since the last roll (a save loaded on the same day again and again)
		loadStaff()
		staffMu.Lock()
		if staff.BizDay == day {
			happened := false
			for _, h := range staff.BizHistory {
				if h.Day == day {
					happened = true
				}
			}
			stale := !staff.BizRolled.IsZero() && time.Since(staff.BizRolled) > 100*time.Minute
			switch {
			case happened && !stale:
				roll = false
			case bizDayRolled == day && !stale:
				roll = false // rolled this session already ("nobody turns up today")
			default:
				roll = true
				if !happened && bizDayRolled != day {
					docWrite("intel", "business events: today's visit never came (the game was closed before it): planning one again")
				} else {
					docWrite("intel", "business events: the game's date hasn't moved in 100 minutes since the last visit was planned: planning another")
				}
			}
		}
		if roll {
			staff.BizDay = day
			staff.BizRolled = time.Now()
			saveStaffLocked()
		}
		staffMu.Unlock()
	}
	if roll {
		bizMu.Lock()
		bizDayRolled = day
		bizMu.Unlock()
	}
	if roll {
		ws := workplaces()
		pct := ip.num("story_business_daily_pct")
		switch {
		case len(ws) == 0:
		case rand.Float64()*100 >= pct:
			docWrite("intel", fmt.Sprintf("business events: nobody turns up at your places today (rolled against %.0f%%)", pct))
		default:
			w := ws[rand.Intn(len(ws))]
			pday := day
			lo, hi := now+60, now+240
			if lo < 7*60 {
				lo, hi = 7*60, 10*60
			}
			if hi > 23*60 {
				hi = 23 * 60
			}
			if lo >= hi {
				t := time.Date(s.Clock.Yr, time.Month(s.Clock.Mon), s.Clock.Day+1, 0, 0, 0, 0, time.UTC)
				pday = t.Format("2006-01-02")
				lo, hi = 9*60, 12*60
			}
			at := lo + rand.Intn(hi-lo)
			go func(name string, x, y, z float64, at int, pday string) {
				pick, err := planBiz(name, "", fmt.Sprintf("%02d:%02d", at/60, at%60))
				if err != nil {
					docWrite("intel", "business event at "+name+" not planned: "+err.Error())
					return
				}
				bizMu.Lock()
				bizPlans = append(bizPlans, &bizPlan{Place: name, X: x, Y: y, Z: z, Day: pday, Hour: at / 60, Min: at % 60, Pick: pick})
				bizMu.Unlock()
				docWrite("intel", fmt.Sprintf("business event planned at %s for %s %02d:%02d: %s (%s)", name, pday, at/60, at%60, pick.Group, pick.Purpose))
			}(w.Name, w.X, w.Y, w.Z, at, pday)
		}
	}
	// the one going on
	bizMu.Lock()
	p := bizPendingLocked()
	what := ""
	if p != nil {
		due := p.Day < day || (p.Day == day && now >= p.Hour*60+p.Min)
		switch {
		case !due:
		case p.Announced.IsZero():
			p.Announced = time.Now()
			p.Expire = time.Now().Add(time.Duration(8*60+rand.Intn(181)) * time.Second) // 8 to 11 minutes
			what = "announce"
		case !p.Spawned && math.Hypot(s.Player.X-p.X, s.Player.Y-p.Y) < 200 && s.Player.Wanted == 0:
			p.Spawned = true
			what = "spawn"
		case !p.Spawned && time.Now().After(p.Expire):
			p.Done = true
			what = "missed"
		}
	}
	var cp bizPlan
	if p != nil {
		cp = *p
	}
	bizMu.Unlock()
	switch what {
	case "announce":
		noticeInfo("", "At "+cp.Place, fmt.Sprintf("%s turned up: %s Get over there; it's on your map.", capFirst(cp.Pick.Group), cp.Pick.Purpose))
		emitEvent("business_event_called", map[string]any{"kind": cp.Pick.Kind, "place": cp.Place, "group": cp.Pick.Group, "purpose": cp.Pick.Purpose}, "", "player",
			EmitOpts{Text: fmt.Sprintf("At %s (%s's place), %s turned up: %s. %s is being told to come.", cp.Place, playerName(), cp.Pick.Group, cp.Pick.Purpose, playerName()), Importance: 4, TTL: 15 * time.Minute})
		all, _ := staffAt(cp.Place)
		for _, e := range all {
			addMemory(e.Key, fmt.Sprintf("At work at %s, %s turned up: %s. %s was told.", cp.Place, cp.Pick.Group, cp.Pick.Purpose, playerName()))
		}
		docWrite("intel", fmt.Sprintf("business event called: %s: %s (ends without you in %s)", cp.Place, cp.Pick.Group, time.Until(cp.Expire).Round(time.Second)))
		go bizStaffText(cp) // (2.2.18) the manager texts you about it too: something to look back on, with its time
	case "spawn":
		go func(p *bizPlan) {
			ev, err := spawnBizStage(p.Place, p.X, p.Y, p.Z, p.Pick, "")
			if err != nil {
				docWrite("intel", "business event at "+p.Place+": couldn't bring them in ("+err.Error()+"); it ends without them")
				bizMu.Lock()
				p.Done = true
				bizMu.Unlock()
				go missedBiz(p, day, "")
				return
			}
			bizMu.Lock()
			p.Ev = ev
			bizMu.Unlock()
			bizRun(p, ev, day)
		}(p)
	case "missed":
		go missedBiz(p, day, "")
	}
}

// bizLossCap: the most a visit you missed can cost, as a share of what the manager holds.
func bizLossCap(kind string) float64 {
	switch kind {
	case "protection_racket":
		return 0.35
	case "rival_crew":
		return 0.25
	case "police_inquiry":
		return 0.15
	case "customer_trouble":
		return 0.10
	case "inspector", "insurance":
		return 0.08
	}
	return 0
}

// missedBiz: you didn't come (or they couldn't be brought in): how it ended without you, written by the AI to fit,
// and what it cost (if anything) out of the manager's holdings.
func missedBiz(p *bizPlan, day, stage string) {
	all, _ := staffAt(p.Place)
	who := "your people there"
	mgr, hasMgr := placeManager(p.Place)
	if hasMgr {
		who = mgr.Name + " (the manager)"
	}
	staffMu.Lock()
	holding := 0
	if l := staff.Ledgers[strings.ToLower(p.Place)]; l != nil {
		holding = l.Balance
	}
	staffMu.Unlock()
	capAmt := int(float64(holding) * bizLossCap(p.Pick.Kind))
	var names []string
	for _, e := range all {
		names = append(names, e.Name+" ("+e.Role+")")
	}
	if pi := placeInfo(p.Place); pi != "" { // (2.2.20)
		names = append(names, "and what the place really is: "+truncate(pi, 300))
	}
	prompt := fmt.Sprintf(`At %s, %s's place of business in Vice City (GTA VI), staffed by %s: %s turned up (%s). %s never showed up, so %s dealt with it. Say how it ended, believable for who they were and the people there, in one or two plain sentences, and what it cost in money: 0 if nothing was lost, at most $%d. Answer only JSON: {"outcome":"...","loss":0}`,
		p.Place, playerName(), strings.Join(names, ", "), p.Pick.Group, p.Pick.Purpose, playerName(), who, capAmt)
	outcome, loss := "", 0
	if out, err := chat(intelRole(), withLang([]Msg{{Role: "user", Content: prompt}}), "IntelEngine"); err == nil {
		var r struct {
			Outcome string `json:"outcome"`
			Loss    int    `json:"loss"`
		}
		if json.Unmarshal([]byte(looseJSON(out)), &r) == nil {
			outcome, loss = strings.TrimSpace(r.Outcome), r.Loss
		}
	}
	if outcome == "" {
		outcome = fmt.Sprintf("%s talked to them, and after a while they left.", capFirst(who))
		if capAmt > 0 {
			loss = capAmt / 3
			outcome = fmt.Sprintf("%s couldn't make them go away empty-handed.", capFirst(who))
		}
	}
	if loss < 0 {
		loss = 0
	}
	if loss > capAmt {
		loss = capAmt
	}
	staffMu.Lock()
	l := ledgerLocked(p.Place)
	if loss > l.Balance {
		loss = l.Balance
	}
	if loss > 0 {
		l.Balance -= loss
		l.add(day, "loss", -loss, capFirst(p.Pick.Group)+": "+outcome)
	}
	for _, e := range all {
		if (hasMgr && mgr.Key == e.Key) || len(all) == 1 {
			staff.WorkLog = append(staff.WorkLog, WorkEntry{Day: day, Key: e.Key, Name: e.Name, Place: p.Place, Text: capFirst(p.Pick.Group) + " came by (" + p.Pick.Purpose + "): " + outcome, Loss: loss})
		}
	}
	bizRecordLocked(p, day, fmt.Sprintf("%s (%s wasn't there; lost $%d)", outcome, playerName(), loss))
	saveStaffLocked()
	staffMu.Unlock()
	for _, e := range all {
		lost := ""
		if loss > 0 {
			lost = fmt.Sprintf(" We lost $%d of the takings over it.", loss) // (2.2.11) the money, too
			if hasMgr && mgr.Key == e.Key {
				lost += " As manager, that's on your books: " + playerName() + " will ask."
			}
		}
		addMemory(e.Key, fmt.Sprintf("At work at %s, %s came by (%s). %s didn't come. %s%s", p.Place, p.Pick.Group, p.Pick.Purpose, playerName(), outcome, lost))
	}
	cost := " Nothing was lost."
	if loss > 0 {
		cost = fmt.Sprintf(" It cost $%d of the takings.", loss)
	}
	noticeInfo("", "At "+p.Place, "You didn't make it. "+outcome+cost)
	go bizOutcomeText(p, outcome, loss) // (2.2.18) and someone there texts you how it went
	docWrite("intel", fmt.Sprintf("business event at %s ended without you: %s (lost $%d)", p.Place, outcome, loss))
}

// bizStages: what it can have come to by the time you get there, for that kind of visit.
func bizStages(kind string, staffHere bool) []string {
	if !staffHere {
		return []string{"arrived", "waiting"}
	}
	switch kind {
	case "protection_racket", "rival_crew":
		return []string{"arrived", "talking", "talking", "fight", "shootout"}
	case "customer_trouble":
		return []string{"arrived", "talking", "fight"}
	case "police_inquiry":
		return []string{"arrived", "talking", "waiting"}
	}
	return []string{"arrived", "waiting", "talking"}
}

// bizCarModel: a car that fits who they are (a different one each time).
func bizCarModel(kind string) string {
	tiers := map[string][]string{
		"business_visit": {"high", "mid"}, "opportunity": {"high", "mid"}, "insurance": {"mid", "high"}, "inspector": {"mid", "rental"}, "delivery": {"truck"},
		"protection_racket": {"lowrider", "muscle", "mid"}, "rival_crew": {"muscle", "lowrider", "high"}, "customer_trouble": {"beater", "mid"}, "customer": {"beater", "mid", "mid", "high"},
	}[kind]
	if len(tiers) == 0 {
		tiers = []string{"mid"}
	}
	var opts []string
	for _, t := range tiers {
		for _, c := range carTiers[t] {
			mk := modelKeyOf(c.model)
			if mk != "" && (len(rtVehicles) == 0 || rtHas(mk)) && carSeatsFour(mk) {
				opts = append(opts, mk)
			}
		}
	}
	if kind == "delivery" {
		for _, m := range []string{"burrito", "minivan"} {
			if mk := modelKeyOf(m); mk != "" && (len(rtVehicles) == 0 || rtHas(mk)) {
				opts = append(opts, mk)
			}
		}
	}
	if len(opts) == 0 {
		return crewCarModel(NPC{})
	}
	return opts[rand.Intn(len(opts))]
}

// kerbSpot: a parking spot at the kerb near (x,y): a road node 25-70 m off, moved from the middle of the road to its
// edge (the side nearer the place), facing along the road.
func kerbSpot(x, y, z float64) (float64, float64, float64, float64) {
	// (2.2.29) through the spawn placement service: beside the road, never in a lane, never on another car
	if sp, ok := vehParkSpot(x, y, z, 25, 70, "business visitor", nil); ok {
		return sp.X, sp.Y, sp.Z, sp.H
	}
	return x + 18, y + 18, z, 0
}

// onScreen (2.2.6): (x,y) is in front of the game camera, within its view and 250 m (walls aren't checked:
// in front counts as seen).
func onScreen(s *Snapshot, x, y float64) bool {
	if s == nil {
		return true
	}
	dx, dy := x-s.Cam.X, y-s.Cam.Y
	l := math.Hypot(dx, dy)
	if l < 6 {
		return true // right by the camera
	}
	if l > 250 {
		return false
	}
	h := s.Cam.RZ * math.Pi / 180
	fx, fy := -math.Sin(h), math.Cos(h)
	return (dx*fx+dy*fy)/l > math.Cos(70*math.Pi/180) // a 140-degree cone: the screen plus a margin
}

// offScreenKerb (2.2.6): a kerb spot near the place, at least 40 m from the player and out of the camera's view,
// for people who pull up while the player is there (they used to appear right in front of you).
func offScreenKerb(x, y, z float64) (float64, float64, float64, float64, bool) {
	s := currentWorld()
	if s == nil {
		return 0, 0, 0, 0, false
	}
	// (2.2.29) through the spawn placement service
	sp, ok := vehParkSpot(x, y, z, 45, 100, "business visitor (out of sight)", func(px, py float64) bool {
		return math.Hypot(px-s.Player.X, py-s.Player.Y) >= 40 && !onScreen(s, px, py)
	})
	return sp.X, sp.Y, sp.Z, sp.H, ok
}

// spawnBizStage: the group brought in at the place, at the stage it's reached ("" = a random one that fits).
func spawnBizStage(place string, x, y, z float64, pick bizPick, stage string) (*bizEvent, error) {
	// (2.1.93) word gets around: now and then the visitors have heard about the last visit or two (ones that are
	// over), and can bring it up
	heard := ""
	if rand.Intn(100) < 60 {
		var bits []string
		for _, v := range bizRecent(3) {
			if v.Outcome != "" && v.Outcome != "(going on now)" {
				bits = append(bits, fmt.Sprintf("%s came %s (%s): %s.", capFirst(v.Group), bizWhere(place, v.Place), v.Purpose, v.Outcome))
			}
		}
		if len(bits) > 2 {
			bits = bits[len(bits)-2:]
		}
		if len(bits) > 0 {
			heard = "Word gets around: you heard what happened when other people went to " + playerName() + "'s places lately. " + strings.Join(bits, " ") + " Each place is its own business: something that happened at another place isn't about this one. You can bring it up if it fits, saying where it happened."
		}
	}
	// your people there get a moment to be brought into the world first (they are, within 200 m)
	_, here := staffAt(place)
	for w := 0; w < 8 && len(here) == 0; w++ {
		time.Sleep(time.Second)
		_, here = staffAt(place)
	}
	// (2.2.6) you're already there (within 90 m): you see them arrive. They pull up out of sight and walk up;
	// something already going on (an argument, a fight) is only there before you are (spawned while you're
	// 90-200 m off)
	youHere := false
	if w := currentWorld(); w != nil && math.Hypot(w.Player.X-x, w.Player.Y-y) < 90 {
		youHere = true
	}
	if stage == "" {
		st := bizStages(pick.Kind, len(here) > 0)
		stage = st[rand.Intn(len(st))]
		if youHere {
			stage = "arrived"
		}
	}
	models := bizModels(pick.Kind)
	if len(models) == 0 {
		return nil, fmt.Errorf("no people models known yet for that")
	}
	cx, cy, cz, ch := kerbSpot(x, y, z)
	if youHere && stage == "arrived" {
		if ox, oy, oz, oh, ok := offScreenKerb(x, y, z); ok {
			cx, cy, cz, ch = ox, oy, oz, oh
			docWrite("intel", fmt.Sprintf("business event at %s: you're there, so they pull up out of sight and walk over", place))
		}
	}
	bizOutcomes(&pick)
	ev := &bizEvent{Place: place, X: x, Y: y, Z: z, Kind: pick.Kind, Group: pick.Group, Purpose: pick.Purpose, Deal: pick.Deal, Stage: stage, CarX: cx, CarY: cy, CarZ: cz, At: time.Now(), ToYou: new(atomic.Bool),
		IfYes: pick.IfYes, IfNo: pick.IfNo, IfNoDo: pick.IfNoDo, Amount: pick.Amount, Payer: pick.Payer, Result: new(atomic.Int32)}
	// their car: a patrol car for the police (the game's police build on a road car), else one that fits them
	if pick.Kind == "police_inquiry" {
		b := policeBuilds[rand.Intn(len(policeBuilds))]
		if mk := modelKeyOf(b.model); mk != "" && (len(rtVehicles) == 0 || rtHas(mk)) {
			if veh, err := spawnVehAt(mk, cx, cy, cz+0.3, ch); err == nil {
				ev.Car = veh
				var parts []string
				for _, pp := range b.parts {
					parts = append(parts, fmt.Sprintf("%08x", pp))
				}
				sendCmd("VFIT", veh, "-", "-", fmt.Sprintf("%08x", b.preset), strings.Join(parts, ","))
			}
		}
	}
	if ev.Car == "" {
		if mk := bizCarModel(pick.Kind); mk != "" {
			if veh, err := spawnVehAt(mk, cx, cy, cz+0.3, ch); err == nil {
				ev.Car = veh
			} else {
				docWrite("intel", "business event: no car ("+err.Error()+")")
			}
		}
	}
	// where they stand: by their car (just pulled up), around the place (waiting), or on one of your people
	target := "player"
	if len(here) > 0 && (stage == "talking" || stage == "fight" || stage == "shootout" || pick.TalkTo == "employee") {
		target = here[rand.Intn(len(here))]
	}
	ev.Target = target
	ax, ay, az := cx+2.5, cy+1.5, cz
	switch stage {
	case "waiting":
		a := rand.Float64() * 2 * math.Pi
		ax, ay, az = x+7*math.Cos(a), y+7*math.Sin(a), z
	case "talking", "fight", "shootout":
		if s := currentWorld(); s != nil && target != "player" {
			if t, ok := s.ped(target); ok {
				a := rand.Float64() * 2 * math.Pi
				ax, ay, az = t.X+3.5*math.Cos(a), t.Y+3.5*math.Sin(a), t.Z
			}
		}
	}
	for i := 0; i < pick.Count; i++ {
		id, err := spawnPedAt(models[rand.Intn(len(models))], ax+float64(i)*0.9, ay+float64(i%2)*0.8, az+0.5, ch)
		if err != nil {
			continue
		}
		ev.IDs = append(ev.IDs, id)
		keepAlive(id)
		getNPC(id)
		how := "You came to talk, not to start a fight (unless someone else does)."
		switch stage {
		case "fight":
			how = "It's turned into a fist fight with the staff."
		case "shootout":
			how = "It's turned into a shootout with the staff."
		case "talking":
			how = "You're in the middle of it with one of the staff: it's getting heated."
		}
		addMemory(id, fmt.Sprintf("You're one of %s. You came to %s, %s's place, because: %s. %s", pick.Group, place, playerName(), pick.Purpose, how))
		if heard != "" {
			addMemory(id, heard)
		}
	}
	if len(ev.IDs) == 0 {
		return nil, fmt.Errorf("nobody could be spawned")
	}
	ev.Leader = ev.IDs[0]
	for _, id := range ev.IDs { // (2.1.95) every line they say knows why they're here
		bizLive.Store(id, ev)
	}
	tname := playerName()
	if target != "player" {
		tname = npcName(target)
	}
	switch stage {
	case "fight", "shootout":
		for _, id := range ev.IDs {
			if stage == "shootout" {
				sendCmd("ACT", "give_gun", id, noID, "")
			}
		}
		go func() {
			time.Sleep(1500 * time.Millisecond)
			s := currentWorld()
			for i, id := range ev.IDs {
				t := target
				if len(here) > 0 {
					t = here[i%len(here)]
				}
				sendCmd("ACT", "attack", id, t, "")
			}
			for i, eid := range here { // your people fight back
				if stage == "shootout" {
					sendCmd("ACT", "arm_if_unarmed", eid, noID, "")
				}
				sendCmd("ACT", "attack", eid, ev.IDs[i%len(ev.IDs)], "")
			}
			_ = s
		}()
	case "talking":
		trig := fmt.Sprintf("(You speak for %s. You're at %s, in %s's face about why you came: %s. Your mood: %s. Say it to them, heated, in your own words.)", pick.Group, place, tname, pick.Purpose, pick.Mood)
		leader, tgt := ev.Leader, target
		for _, id := range ev.IDs {
			sendCmd("ACT", "face", id, tgt, "")
		}
		// (2.2.6) not when you're already there: the leader's line to you is the one he says (Jalen said his intro
		// to you and then a second, different one to the cashier, 0.4 s apart)
		requestSpeak(P1Directed, "biz-argue", trig, 0, func(t *SpeechTurn) {
			if ev.bizNear() {
				return
			}
			npcRespondT(leader, tgt, trig, 1, t)
		})
		go func() {
			time.Sleep(7 * time.Second)
			reply := fmt.Sprintf("(At work at %s, %s are in your face: %s. %s isn't here yet. Answer them, as yourself.)", place, pick.Group, pick.Purpose, playerName())
			requestSpeak(P1Directed, "biz-argue", reply, 0, func(t *SpeechTurn) {
				if ev.bizNear() || answeredRecently(tgt, leader, 20*time.Second) {
					return
				}
				npcRespondT(tgt, leader, reply, 1, t)
			})
		}()
	}
	// the line for you, made now: said the moment you're close
	// (2.1.95) names first: they introduce themselves (Shane Paul went straight into the deal), and the money
	// stated the right way round (he sounded like he wanted paying, when they'd come to pay)
	deal := ""
	if pick.Deal != "" {
		deal = " The money: " + pick.Deal + "."
	}
	ptrig := fmt.Sprintf("(You're the one doing the talking for %s, at %s. %s (whose place it is) just walked up: you've never met. Introduce yourself first, the way people do: your first name and who you're with. Then why you came: %s.%s Your mood: %s. Say it to him in your own words, something like \"%s\", with your name in front.)", pick.Group, place, playerName(), pick.Purpose, deal, pick.Mood, pick.Opener)
	if stage == "fight" || stage == "shootout" {
		ptrig = fmt.Sprintf("(You speak for %s, at %s. It came to a fight with the staff; %s (whose place it is) just showed up. Shout at him what this is about: %s.)", pick.Group, place, playerName(), pick.Purpose)
	}
	// (2.2.15) said first, or at the start of the answer if you speak first; (2.2.36) a structured intent: owed until
	// a line that carries the purpose is actually played to you
	registerIntent(convIntent{Live: ev.Leader, Target: "player", Opening: ptrig, Source: "business", Reason: pick.Purpose,
		Topic: pick.Purpose, Required: true, WantReply: pick.Deal != "", Fallback: pick.Opener, QuestID: ev.QuestID})
	createBizQuest(ev, pick) // (2.2.36) the stages and the decision run as a quest (quest_bizvisit.go)
	go prepArrival(ev.Leader, ptrig, stage == "shootout")
	go bizStaffWatch(ev) // (2.1.93) your people never keep shooting someone who's down or not fighting
	emitEvent("business_event", map[string]any{"kind": pick.Kind, "place": place, "group": pick.Group, "purpose": pick.Purpose, "stage": stage}, ev.Leader, target,
		EmitOpts{Text: fmt.Sprintf("At %s (%s's place), %s turned up: %s", place, playerName(), pick.Group, pick.Purpose), Importance: 4, TTL: 30 * time.Minute})
	storyStart("business", pick.Group, "", tname, pick.Purpose, "stage: "+stage, false)
	docWrite("intel", fmt.Sprintf("business event at %s: %s (%s), %d people, stage %s, with %s", place, pick.Group, pick.Kind, len(ev.IDs), stage, tname))
	go bizWalkUp(ev, ptrig)
	return ev, nil
}

// bizWalkUp: as you get close, the leader comes to you and says why they're here (a fight first runs its course).
func bizWalkUp(ev *bizEvent, trig string) {
	time.Sleep(2 * time.Second)
	for i := 0; i < 600; i++ {
		time.Sleep(time.Second)
		s := currentWorld()
		if s == nil {
			continue
		}
		lp, ok := s.ped(ev.Leader)
		if !ok || lp.Dead {
			return
		}
		if ev.Hostile {
			return // (2.1.78) they've turned on you: no more walking up or talking
		}
		if lp.Combat {
			// (2.2.15) the fight first, but only a real one: the plainclothes detectives took a stray hit as they
			// arrived, the game kept them flagged "in a fight" with nobody, and they stood by their car 118 m off
			// for six minutes and never came over
			if inRealFight(s, lp) || threatPerceived(s, lp) {
				continue
			}
			if i%5 != 0 {
				continue
			}
			for _, id := range ev.IDs {
				sendCmd("ACT", "end_combat", id, noID, "")
			}
			docWrite("intel", fmt.Sprintf("business event at %s: the game had them in a fight with nobody; back to why they came", ev.Place))
		}
		d := math.Hypot(lp.X-s.Player.X, lp.Y-s.Player.Y)
		if d <= 12 {
			for _, id := range ev.IDs {
				sendCmd("ACT", "face", id, noID, "")
			}
			for w := 0; w < 25 && !prepReady(ev.Leader) && prepBusyNow(ev.Leader); w++ {
				time.Sleep(400 * time.Millisecond)
			}
			if ev.ToYou != nil {
				ev.ToYou.Store(true)
			}
			if !introOwed(ev.Leader) { // (2.2.15) you spoke first and their answer had the intro: not twice
				dropPrepped(ev.Leader)
				return
			}
			noteIntentTry(ev.Leader)
			if !speakPrepped(ev.Leader, "player") {
				requestSpeak(P1Directed, "biz-arrive", trig, 0, func(t *SpeechTurn) { npcRespondT(ev.Leader, "player", trig, 0, t) })
			}
			return
		}
		// (2.1.75) came for one of your people: they walk over to them and have it out with them (it used to wait
		// by the car for you, 47 m off, saying nothing)
		if !ev.Met && ev.Target != "" && ev.Target != "player" && (ev.Stage == "arrived" || ev.Stage == "waiting") && i%3 == 0 {
			if t, ok := s.ped(ev.Target); ok && !t.Dead {
				if math.Hypot(lp.X-t.X, lp.Y-t.Y) > 3.5 {
					for k, id := range ev.IDs {
						sendCmd("ACT", "goto", id, noID, fmt.Sprintf("%.1f,%.1f,%.1f", t.X+1.8+float64(k)*0.9, t.Y+1.2, t.Z))
					}
				} else {
					ev.Met = true
					bizTalkStaff(ev)
				}
				continue
			}
		}
		// you're coming: the ones just pulling up or waiting walk up to you; an argument carries on until you're close
		dp := math.Hypot(ev.X-s.Player.X, ev.Y-s.Player.Y)
		if (d <= 80 || dp <= 45 || (ev.Stage == "arrived" && d <= 140)) && (ev.Stage == "arrived" || ev.Stage == "waiting" || d <= 25) && i%3 == 0 && (!ev.Met || time.Since(ev.MetAt) > 25*time.Second) {
			for k, id := range ev.IDs {
				sendCmd("ACT", "goto", id, noID, fmt.Sprintf("%.1f,%.1f,%.1f", s.Player.X+float64(k)*0.8, s.Player.Y+1, s.Player.Z))
			}
		}
	}
}

// bizTalkStaff (2.1.75): they've reached the one of your people they came for: the leader says why they came,
// the employee answers.
func bizTalkStaff(ev *bizEvent) {
	ev.MetAt = time.Now()
	leader, tgt := ev.Leader, ev.Target
	for _, id := range ev.IDs {
		sendCmd("ACT", "face", id, tgt, "")
	}
	sendCmd("ACT", "face", tgt, leader, "")
	trig := fmt.Sprintf("(You speak for %s. You've walked up to %s at %s, %s's place, because: %s. Say it to them, in your own words, the way people like you would.)", ev.Group, npcName(tgt), ev.Place, playerName(), ev.Purpose)
	requestSpeak(P1Directed, "biz-staff", trig, 0, func(t *SpeechTurn) {
		if ev.bizNear() {
			return
		}
		npcRespondT(leader, tgt, trig, 1, t)
	})
	go func() {
		time.Sleep(7 * time.Second)
		reply := fmt.Sprintf("(At work at %s, %s just walked up to you: %s. Answer them, as yourself.)", ev.Place, ev.Group, ev.Purpose)
		requestSpeak(P1Directed, "biz-staff", reply, 0, func(t *SpeechTurn) {
			if ev.bizNear() || answeredRecently(tgt, leader, 20*time.Second) {
				return
			}
			npcRespondT(tgt, leader, reply, 1, t)
		})
	}()
}

// bizStaffWatch (2.1.93): your people who went for the visitors (a fight, a shootout, or their own reaction) were
// told to fight one of them and kept at it: on someone already down, or who'd stopped fighting. Every 2 seconds:
// someone of yours in a fight whose visitor is down, dead or hasn't been fighting for 4 s goes for one who's still
// up and fighting; when none is, they stand down. Runs while the visit is on (at most 20 minutes).
func bizStaffWatch(ev *bizEvent) {
	tgt := map[string]string{} // staff ped id -> the visitor they were sent at
	calm := map[string]int{}   // visitor id -> checks in a row not fighting
	stood := map[string]bool{} // (2.2.6) staff already told to stand down
	quiet := 0
	for start := time.Now(); time.Since(start) < 20*time.Minute; {
		time.Sleep(2 * time.Second)
		s := currentWorld()
		if s == nil {
			continue
		}
		var fighters []string
		up := 0
		for _, id := range ev.IDs {
			q, ok := s.ped(id)
			if !ok || q.Dead || q.Down {
				calm[id] = 99
				continue
			}
			up++
			if q.Combat {
				calm[id] = 0
				fighters = append(fighters, id)
			} else {
				calm[id]++
			}
		}
		_, here := staffAt(ev.Place)
		busy := 0
		for i, sid := range here {
			q, ok := s.ped(sid)
			if !ok || q.Dead || q.Down || !q.Combat {
				delete(tgt, sid)
				delete(stood, sid)
				continue
			}
			busy++
			cur, had := tgt[sid]
			if had && calm[cur] < 2 {
				continue // still on someone who's up and fighting
			}
			if len(fighters) > 0 {
				// on one still up and fighting (the first time too: who the game's own fight has them on isn't known)
				t := fighters[i%len(fighters)]
				tgt[sid] = t
				delete(stood, sid)
				sendCmd("ACT", "attack", sid, t, "")
				if had {
					docWrite("intel", fmt.Sprintf("business event at %s: %s's visitor is down or stopped fighting; on to another who's still fighting", ev.Place, npcName(sid)))
				}
				continue
			}
			// nobody of theirs is still fighting: stand down (2.2.6: once per person until they fight again; it was
			// sent and logged every 2 seconds while the game kept them in its combat state)
			delete(tgt, sid)
			if stood[sid] {
				continue
			}
			stood[sid] = true
			sendCmd("ACT", "end_combat", sid, noID, "") // (2.2.6) a plain clear left the game's combat task on
			docWrite("intel", fmt.Sprintf("business event at %s: %s stands down (none of them is still fighting)", ev.Place, npcName(sid)))
		}
		bizMu.Lock()
		over, found := true, false
		for _, p := range bizPlans {
			if p.Ev == ev {
				found = true
				over = over && p.Done
			}
		}
		bizMu.Unlock()
		if !found { // started from the dashboard: over when none of them is up
			over = up == 0
		}
		if busy == 0 && (over || len(fighters) == 0) {
			if quiet++; quiet >= 10 && over {
				return
			}
		} else {
			quiet = 0
		}
	}
}

// bizRun: it plays out with you there, then ends: they're all down, or it's been talked out and they leave, or you
// left. A notice says how it ended; your people there remember it.
func bizRun(p *bizPlan, ev *bizEvent, day string) {
	start := time.Now()
	var farSince time.Time
	came := false
	end := func(outcome string, leave bool) {
		if leave {
			bizLeave(ev)
		}
		bizMu.Lock()
		p.Done = true
		bizMu.Unlock()
		all, _ := staffAt(p.Place)
		for _, e := range all {
			addMemory(e.Key, fmt.Sprintf("At work at %s, %s came (%s). %s", p.Place, p.Pick.Group, p.Pick.Purpose, outcome))
		}
		staffMu.Lock()
		for _, e := range all {
			if m, ok := staff.Employees[e.Key]; ok && m.Manager || len(all) == 1 {
				staff.WorkLog = append(staff.WorkLog, WorkEntry{Day: day, Key: e.Key, Name: e.Name, Place: p.Place, Text: capFirst(p.Pick.Group) + " came by (" + p.Pick.Purpose + "): " + outcome})
			}
		}
		bizRecordLocked(p, day, outcome+" ("+playerName()+" was there)")
		saveStaffLocked()
		staffMu.Unlock()
		noticeInfo("", "At "+p.Place, outcome)
		if w := currentWorld(); w != nil && math.Hypot(w.Player.X-p.X, w.Player.Y-p.Y) > 150 {
			go bizOutcomeText(p, outcome, 0) // (2.2.18) you'd left before it ended: someone there texts how it went
		}
		docWrite("intel", "business event at "+p.Place+" over: "+outcome)
	}
	for {
		time.Sleep(2 * time.Second)
		s := currentWorld()
		if s == nil {
			continue
		}
		alive, fighting := 0, false
		var lastTalk time.Time
		for _, id := range ev.IDs {
			q, ok := s.ped(id)
			if ok && !q.Dead && !q.Down {
				alive++
				fighting = fighting || q.Combat
			}
			n := npcSnapshot(id)
			if n.LastTalk.After(lastTalk) {
				lastTalk = n.LastTalk
			}
			spokeToMu.Lock()
			if t := spokeToAt[n.Key]; t.After(lastTalk) {
				lastTalk = t
			}
			spokeToMu.Unlock()
		}
		d := math.Hypot(s.Player.X-ev.X, s.Player.Y-ev.Y)
		if d < 40 {
			came = true
		}
		if alive > 0 {
			if out := bizCasualtyCheck(ev, s); out != "" { // (2.2.38) interrupted
				bizLeave(ev)
				bizLeaving(ev, 25*time.Second)
				end(out, false)
				return
			}
		}
		switch {
		case alive == 0:
			end(fmt.Sprintf("%s won't be back: all %d of them are down.", capFirst(ev.Group), len(ev.IDs)), false)
			return
		case d > 300:
			if farSince.IsZero() {
				farSince = time.Now()
			} else if time.Since(farSince) > time.Minute {
				if came {
					end(fmt.Sprintf("You left; %s went off after a while.", ev.Group), true)
				} else {
					bizLeave(ev)
					bizMu.Lock()
					p.Done = true
					bizMu.Unlock()
					missedBiz(p, day, ev.Stage)
				}
				return
			}
		default:
			farSince = time.Time{}
		}
		// (2.1.78) you hit one of them while they came in peace: they all turn on you, your companions and your
		// people there
		if !ev.Hostile && ev.Stage != "fight" && ev.Stage != "shootout" {
			for _, id := range ev.IDs {
				if q, ok := s.ped(id); ok && !q.Dead && q.Dmg && !q.Hitv && !q.Wrp {
					bizTurnHostile(ev, s, npcName(id))
					break
				}
			}
		}
		// (2.2.10) decided: the ending that was set out for it
		if ev.Result != nil && !ev.Hostile {
			switch ev.Result.Load() {
			case 1:
				bizLeave(ev)
				bizLeaving(ev, 25*time.Second)
				end(capFirst(ev.Group)+": "+playerName()+" agreed. "+capFirst(ev.IfYes)+".", false)
				return
			case 2:
				bizLeave(ev)
				bizLeaving(ev, 25*time.Second)
				end(capFirst(ev.Group)+": "+playerName()+" refused. "+capFirst(ev.IfNo)+".", false)
				return
			}
		}
		if fighting || ev.Hostile { // (2.1.78) turned on you: it ends when they're down or you've gone
			continue
		}
		// talked out: you were there and nobody's said anything to or from them for a minute (after at least 3
		// minutes), or it's gone on 10 minutes
		// (2.1.75) only lines said during this visit count (an old line made it end after 3 minutes with nobody
		// having said a word); never said anything at all: it runs until the 10 minutes
		talked := lastTalk.After(start)
		if came && ((time.Since(start) > 3*time.Minute && talked && time.Since(lastTalk) > time.Minute) || time.Since(start) > 10*time.Minute) {
			out := fmt.Sprintf("%s said their piece and headed off.", capFirst(ev.Group))
			if !talked {
				out = fmt.Sprintf("%s gave up waiting and headed off.", capFirst(ev.Group))
			}
			if alive < len(ev.IDs) {
				out = fmt.Sprintf("%s headed off, %d of them fewer than they came with.", capFirst(ev.Group), len(ev.IDs)-alive)
			}
			// (2.1.75) the notice once they're really on their way: back in their car or walking off
			bizLeave(ev)
			bizLeaving(ev, 25*time.Second)
			end(out, false)
			return
		}
	}
}

// bizLeave: they go back to their car and drive off (the leader drives; the rest walk off), and are let go.
func bizLeave(ev *bizEvent) {
	// (2.2.11) a chat on the way out took the walk back to the car away from them (Natasha stood around talking
	// a minute after it was settled): for 2 minutes, anyone still standing near the place is sent off again
	go func() {
		for i := 0; i < 8; i++ {
			time.Sleep(15 * time.Second)
			w := currentWorld()
			if w == nil {
				return
			}
			for j, id := range ev.IDs {
				p, ok := w.ped(id)
				if !ok || p.Dead || p.Veh || p.Combat || math.Hypot(p.X-ev.X, p.Y-ev.Y) > 30 {
					continue
				}
				if j == 0 && ev.Car != "" {
					sendCmd("ACT", "take_car", id, ev.Car, "")
				} else {
					sendCmd("ACT", "goto", id, noID, fmt.Sprintf("%.1f,%.1f,%.1f", ev.CarX+float64(j)*1.5, ev.CarY, ev.CarZ))
				}
			}
		}
	}()
	for i, id := range ev.IDs {
		if i == 0 && ev.Car != "" {
			sendCmd("ACT", "take_car", id, ev.Car, "")
			go func(id string) {
				time.Sleep(20 * time.Second)
				a := rand.Float64() * 2 * math.Pi
				sendCmd("ACT", "drive_car", id, noID, fmt.Sprintf("%.1f,%.1f,%.1f,10", ev.X+600*math.Cos(a), ev.Y+600*math.Sin(a), ev.Z))
				time.Sleep(60 * time.Second)
				sendCmd("ACT", "release", id, noID, "")
			}(id)
			continue
		}
		sendCmd("ACT", "goto", id, noID, fmt.Sprintf("%.1f,%.1f,%.1f", ev.CarX+float64(i)*1.5, ev.CarY, ev.CarZ))
		go func(id string) {
			time.Sleep(30 * time.Second)
			sendCmd("ACT", "wander", id, noID, "")
			sendCmd("ACT", "release", id, noID, "")
		}(id)
	}
}

// bizTurnHostile (2.1.78): the player hit one of the visitors: every one of them still standing arms up and
// goes for the player, the companions near and the employees there (spread across them); the employees fight
// back. Companions stay on the player's side as always.
func bizTurnHostile(ev *bizEvent, s *Snapshot, hit string) {
	ev.Hostile = true
	targets := []string{"player"}
	nComp := 0
	for _, p := range s.Peds {
		if (p.Follower || p.Guard) && !p.Dead && s.distToPlayer(p) <= 60 {
			targets = append(targets, p.ID)
			nComp++
		}
	}
	_, here := staffAt(ev.Place)
	for _, e := range here {
		if q, ok := s.ped(e); ok && !q.Dead {
			targets = append(targets, e)
		}
	}
	var alive []string
	for _, id := range ev.IDs {
		if q, ok := s.ped(id); ok && !q.Dead && !q.Down {
			alive = append(alive, id)
		}
	}
	for i, id := range alive {
		t := targets[i%len(targets)] // the first goes for the player; the rest spread out
		sendCmd("ACT", "arm_if_unarmed", id, noID, "")
		sendCmd("ACT", "attack", id, t, "")
		addMemory(id, fmt.Sprintf("At %s, %s attacked %s, one of you, so you all turned on %s and %s's people.", ev.Place, playerName(), hit, playerName(), playerName()))
	}
	if len(alive) > 0 {
		for i, e := range here { // your people there fight back
			sendCmd("ACT", "attack", e, alive[i%len(alive)], "")
		}
	}
	emitEvent("business_event", map[string]any{"place": ev.Place, "group": ev.Group, "stage": "fight"}, ev.Leader, "player",
		EmitOpts{Text: fmt.Sprintf("At %s, %s attacked %s, and %s turned on %s and everyone with them", ev.Place, playerName(), hit, ev.Group, playerName()), Importance: 5, TTL: 20 * time.Minute})
	docWrite("intel", fmt.Sprintf("business event at %s: you attacked %s; all %d of %s turned hostile (on you, %d companion(s) and %d of your people)", ev.Place, hit, len(alive), ev.Group, nComp, len(here)))
}

// bizLeaving (2.1.75): waits (up to max) until the leader is in their car or they've all moved 8 m off.
func bizLeaving(ev *bizEvent, max time.Duration) {
	deadline := time.Now().Add(max)
	from := map[string][2]float64{}
	if s := currentWorld(); s != nil {
		for _, id := range ev.IDs {
			if q, ok := s.ped(id); ok {
				from[id] = [2]float64{q.X, q.Y}
			}
		}
	}
	for time.Now().Before(deadline) {
		time.Sleep(time.Second)
		s := currentWorld()
		if s == nil {
			continue
		}
		lp, ok := s.ped(ev.Leader)
		if !ok || lp.Dead || lp.Veh {
			return
		}
		gone := true
		for _, id := range ev.IDs {
			f, had := from[id]
			if q, ok := s.ped(id); ok && !q.Dead && had && math.Hypot(q.X-f[0], q.Y-f[1]) < 8 {
				gone = false
			}
		}
		if gone {
			return
		}
	}
}

// staffAt: the active employees at a workplace (and the ones in the world now).
func staffAt(place string) (all []Employee, here []string) {
	s := currentWorld()
	for _, e := range activeEmployees() {
		if !strings.EqualFold(e.WorkName, place) {
			continue
		}
		all = append(all, e)
		if s != nil {
			if p, ok := s.ped(npcSnapshot(e.Key).ID); ok && !p.Dead && math.Hypot(p.X-e.WorkX, p.Y-e.WorkY) < 40 {
				here = append(here, p.ID)
			}
		}
	}
	return
}

// startBizEvent: the AI picks who turns up (kind "" = its choice), then they're brought in now.
func startBizEvent(place string, x, y, z float64, kind string) (string, error) {
	tod := ""
	if s := currentWorld(); s != nil {
		tod = fmt.Sprintf("%02d:%02d", s.Clock.H, s.Clock.M)
	}
	pick, err := planBiz(place, kind, tod)
	if err != nil {
		return "", err
	}
	ev, err := spawnBizStage(place, x, y, z, pick, "")
	if err != nil {
		return "", err
	}
	return pick.Group + ": " + pick.Purpose + " (" + ev.Stage + ")", nil
}

// planBiz: who turns up and why (the AI, fitted to the place).
func planBiz(place, kind, tod string) (bizPick, error) {
	all, _ := staffAt(place)
	if len(all) == 0 {
		return bizPick{}, fmt.Errorf("nobody works at %s", place)
	}
	// (2.1.93) who works there, on what pay and terms, how long and how good; what the place holds; the visits so
	// far (so this one is a new idea, can follow from them, and today's visitors may have heard about them); and
	// good news or trouble this time, taking turns
	var staffLines []string
	staffMu.Lock()
	holds := 0
	if l := staff.Ledgers[strings.ToLower(place)]; l != nil {
		holds = l.Balance
	}
	staffMu.Unlock()
	for _, e := range all {
		terms := fmt.Sprintf("$%d a day", e.Pay)
		switch e.Terms {
		case "partner":
			terms = fmt.Sprintf("a %d%% cut, no daily pay", e.Cut)
		case "sworn":
			terms += ", makes nothing (sworn to " + playerName() + ")"
		}
		extra := ""
		if e.Manager {
			extra += ", the manager"
		}
		if e.Level > 1 {
			extra += fmt.Sprintf(", training level %d of 5", e.Level)
		}
		if !e.HiredAt.IsZero() {
			extra += fmt.Sprintf(", with %s %.0f game days", playerName(), math.Max(1, gameDays(time.Since(e.HiredAt))))
		}
		staffLines = append(staffLines, fmt.Sprintf("- %s: %s (%s); %s%s", e.Name, e.Role, e.Desc, terms, extra))
	}
	hist := bizRecent(8)
	// (2.2.6) each place is its own business: the visits here and the ones at his other places are listed apart
	// (an electrical crew came to the gas station over a film crew's permit that was for a different place)
	var hereLines, elseLines []string
	for _, v := range hist {
		l := fmt.Sprintf("- %s: %s (%s): %s. How it went: %s", firstNonEmpty(v.Day, "today"), v.Group, v.Kind, v.Purpose, firstNonEmpty(v.Outcome, "not known"))
		if strings.EqualFold(v.Place, place) {
			hereLines = append(hereLines, l)
		} else {
			elseLines = append(elseLines, strings.Replace(l, "- ", "- "+bizWhere(place, v.Place)+", ", 1))
		}
	}
	histText := ""
	if info := placeInfo(place); info != "" {
		// (2.2.11) what the player wrote about the place: the visit has to fit it
		histText = "WHAT " + strings.ToUpper(place) + " REALLY IS (from " + playerName() + "; this OVERRIDES what its name or kind suggests: who'd come here, why, and what's at stake all follow from this): " + info + "\n\n"
	}
	histText += "At " + place + " itself:\n"
	if len(hereLines) > 0 {
		histText += strings.Join(hereLines, "\n")
	} else {
		histText += "(none yet)"
	}
	if len(elseLines) > 0 {
		histText += "\n\nAt " + playerName() + "'s OTHER places (different businesses at different addresses; none of this happened at " + place + "):\n" + strings.Join(elseLines, "\n")
	}
	good := bizLean(hist)
	kinds := bizKindsFit(place, bizKindsFor(good, hist)) // (2.2.38) only visits this kind of place gets
	lean := `This time it's TROUBLE for the business, a different kind than the last visits: the police with questions, a gang wanting protection money, a rival crew sizing it up, someone furious about something that happened, an inspector or an insurance man looking for a problem (or a bribe). They come to TALK first, not to attack.`
	if good {
		lean = `This time it's GOOD NEWS for the business: a real chance to make money or friends. For example an investor or a buyer with an actual offer (give the number), someone big wanting to book or rent the place, a supplier with a sweet deal, a big order, a celebrity or influencer who wants in, a skilled person after a job, a grateful regular with a tip-off, a reporter doing a story that's good publicity. Friendly or businesslike; they want something too, but it's worth hearing.`
	}
	// (2.1.93) an enemy of the player with turf around here can send people after the place: when it's trouble,
	// often (60%) it's them, by name
	nemNote := ""
	sentBy, sentName := "", ""
	if !good || kind != "" {
		if len(all) > 0 {
			if near := bizNemesesNear(all[0].WorkX, all[0].WorkY); len(near) > 0 && (kind == "" || indexOf(bizBadKinds, kind) >= 0) {
				nm := near[rand.Intn(len(near))]
				if rand.Intn(100) < 60 {
					sentBy, sentName = nm.Key, strings.Fields(nm.Name + " ?")[0]
					crew := ""
					if nm.Group != "" {
						crew = " (" + nm.Group + ")"
					}
					nemNote = fmt.Sprintf("\nThis time %s SENT them: %s%s is %s's enemy and this place is on their turf. Why they hate %s: %s. Say in the group and the purpose that %s sent them, and what %s wants out of it (payback, a cut, the place shut down, to scare the staff, a message for %s...). Use a fitting kind (a rival crew, protection money, or trouble made to look like an unhappy customer or an inspection).", nm.Name, nm.Name, crew, playerName(), playerName(), firstNonEmpty(nm.Why, "a grudge"), nm.Name, nm.Name, playerName())
				}
			}
		}
	}
	if kind != "" {
		kinds = []string{kind}
		good = indexOf(bizGoodKinds, kind) >= 0
		lean = ""
	}
	prompt := fmt.Sprintf(`%s runs an operation at %s (Vice City, GTA VI). It holds $%d right now. The people working there (pay, terms, how long, how good):
%s

The visits so far, at %s's places (oldest first):
%s

Time: %s. Pick ONE believable thing that happens now: a small group turns up there. Be creative: Vice City is wild and the possibilities are endless (a strange offer, a scheme, a favour, a stunt, a rumour, someone with a story), grounded in this place and these people, never the obvious stock visit.
%s%s
Fit it to what the place really is and to the people there: their roles, what they're paid (underpaid staff, a manager on big money, a partner's cut, how long they've been there), how much money the place has. Someone who heard what one of them gets paid, a worker's angry relative, a recruiter poaching the best one, someone who wants that job: all fair, when it fits.
It must be a COMPLETELY different idea from every visit above: different people, a different reason, a different opener. Never the same kind of group with the same kind of ask again. It can follow from what happened before AT THIS PLACE (a consequence of a fight, a deal or a no; someone sent by people from an earlier visit here; the inspector who got paid off back for more), or be something new. Every place is a separate business at its own address: a deal, a permit, a fight or a problem at one of his other places belongs to THAT place, never to this one. Only link this visit to something at another place when these visitors would really know about it AND have a good reason to come HERE, to a different address, about it (e.g. the same gang wants payback from the owner wherever they can find him); then the purpose and the opener must say plainly that it happened at that other place, by name. When in doubt, keep it about this place only. Only things that really happened above; don't make up earlier visits.
Kinds (use one of these): %s.
Answer only JSON: {"kind":"...","group":"who they are, short (e.g. 'three men from a rival crew')","count":2-4,"purpose":"why they came, specific, one sentence","talk_to":"player or employee","mood":"friendly | businesslike | tense | threatening","opener":"the first thing their leader says when they walk up, in their own voice, one or two sentences: they introduce themselves first (who they are, who they're with), then get to it","deal":"the money, if there is any, said plainly from %s's side: who pays whom, how much, for what (e.g. 'they pay %s $4,000 to film there' or '%s pays them $500 a week'), or 'none'","if_yes":"what happens if he agrees, plainly (e.g. 'he pays $500 and they leave the place alone this week')","if_no":"what they do right then if he refuses or tells them off (e.g. 'they beat him down and smash the front window', 'they leave and file the violation')","if_no_do":"attack | leave_angry | leave (a crew shaking him down attacks; officials and business people leave)","amount":0,"payer":"player | them | none"}`,
		playerName(), place, holds, strings.Join(staffLines, "\n"), playerName(), histText, tod, lean, nemNote, strings.Join(kinds, ", "), playerName(), playerName(), playerName())
	// (2.1.62) the default model: the decisions one is a classifier on some setups ("choice: none") and errored
	// (2.1.93) a plan of a kind that isn't this time's (trouble when it's good news, the same kind as the last
	// visit) is asked for again once, saying so; if it still is, a stock one of this time's kinds is used
	var pick bizPick
	msgs := []Msg{{Role: "user", Content: prompt}}
	for try := 0; try < 2; try++ {
		out, err := chat(intelRole(), withLang(msgs), "IntelEngine")
		if err != nil {
			docWrite("intel", "business event at "+place+": the AI didn't answer ("+err.Error()+"); a stock one is used")
			break
		}
		var pk bizPick
		if json.Unmarshal([]byte(looseJSON(out)), &pk) != nil || pk.Group == "" || pk.Purpose == "" {
			continue
		}
		if kind != "" {
			pk.Kind = kind
		}
		if indexOf(kinds, pk.Kind) >= 0 {
			pick = pk
			break
		}
		docWrite("intel", "business event at "+place+": the AI picked "+pk.Kind+", not one of this time's ("+strings.Join(kinds, ", ")+"); asked again")
		msgs = append(msgs, Msg{Role: "assistant", Content: out}, Msg{Role: "user", Content: "That kind isn't allowed this time. Use one of: " + strings.Join(kinds, ", ") + ", and a completely new idea. Answer only the JSON."})
	}
	if pick.Group == "" {
		docWrite("intel", "business event at "+place+": the AI's plan didn't come back usable; a stock one is used")
		pick = stockBiz(place, firstNonEmpty(kind, kinds[rand.Intn(len(kinds))]))
	}
	if kind != "" {
		pick.Kind = kind
	}
	if sentBy != "" && strings.Contains(strings.ToLower(pick.Group+" "+pick.Purpose), strings.ToLower(sentName)) {
		markNemesisUsed(sentBy) // (2.1.93) their move: not again for a while
	}
	if indexOf(bizKinds, pick.Kind) < 0 {
		pick.Kind = "business_visit"
	}
	if pick.Count < 2 {
		pick.Count = 2
	}
	if pick.Count > 4 {
		pick.Count = 4
	}
	pick.Count = bizCrewSize(pick.Kind, pick.Count)
	return pick, nil
}

// bizVisitorOf (2.2.6): the business visit this ped is part of, while it lasts.
func bizVisitorOf(id string) *bizEvent {
	v, ok := bizLive.Load(id)
	if !ok {
		return nil
	}
	ev := v.(*bizEvent)
	if time.Since(ev.At) > 40*time.Minute {
		return nil
	}
	return ev
}

// bizClaimsJob (2.2.6): a package or memory from a mod that says this person works here or for the player.
var bizJobWords = regexp.MustCompile(`(?i)\b(works? (for|at|here)|where i work|my (boss|job|employer)|your (boss|job|employer)|employee|on (the|his) payroll|staff (here|member))\b`)

// bizRefuseJob: true when id is a business visitor and text gives them a job at the player's place (another mod
// marked everyone standing near the place as staff, visitors included); logged once per person.
func bizRefuseJob(id, text string) bool {
	ev := bizVisitorOf(id)
	if ev == nil || !bizJobWords.MatchString(text) {
		return false
	}
	if _, said := bizRefusedSaid.LoadOrStore(id, true); !said {
		docWrite("intel", fmt.Sprintf("business event at %s: %s is one of %s, not staff; a mod's \"works here\" package/memory for them was refused (%s)", ev.Place, npcName(id), ev.Group, truncate(text, 80)))
	}
	return true
}

var bizRefusedSaid sync.Map

// bizLive (2.1.95): ped id -> the business visit they're part of.
var bizLive sync.Map

// bizVisitorNote (2.1.95): for a visitor's prompt, every line while the visit lasts: who they're here as (their
// profile can say something else: Shane Paul's said chauffeur), why they came, the money the right way round,
// where it's at, and their name first if they haven't given it to the player yet.
func bizVisitorNote(id string) []string {
	v, ok := bizLive.Load(id)
	if !ok {
		return nil
	}
	ev := v.(*bizEvent)
	if time.Since(ev.At) > 40*time.Minute {
		bizLive.Delete(id)
		return nil
	}
	lead := "one of"
	if ev.leaderNow() == id {
		lead = "the one doing the talking for"
	}
	note := fmt.Sprintf("Right now you're %s %s, at %s (%s's place). That's who you are here, whatever else your life is. Why you came: %s.", lead, ev.Group, ev.Place, playerName(), ev.Purpose)
	// (2.2.6) who's on which side: Rodolfo, who came with Jalen, argued with Jalen as if he were the owner
	var mates []string
	for _, o := range ev.IDs {
		if o != id {
			nm := npcName(o)
			if o == ev.leaderNow() {
				nm += " (doing the talking)"
			}
			mates = append(mates, nm)
		}
	}
	if len(mates) > 0 {
		note += fmt.Sprintf(" You came here WITH %s: you're on the same side, you want the same thing, and you back each other up; you never argue with them as if they were the other side.", strings.Join(mates, " and "))
	}
	note += fmt.Sprintf(" You don't work here and %s isn't your boss: %s owns this place, and he and his staff are the people you came to deal with.", playerName(), playerName())
	// (2.2.11) who is NOT with you, by name: Natasha (a tank inspector) took his companion, who said "we good", as
	// her backup ("Diaz has my back") and talked to her like a colleague
	if w := currentWorld(); w != nil {
		if me, ok := w.ped(id); ok {
			var his []string
			for _, p := range w.Peds {
				if p.ID == id || p.Dead || !p.Human || math.Hypot(p.X-me.X, p.Y-me.Y) > 40 {
					continue
				}
				_, emp := employeeOf(p.ID)
				if p.Follower || p.Guard || emp {
					his = append(his, npcName(p.ID))
				}
			}
			if len(his) > 0 {
				note += fmt.Sprintf(" %s: they're %s's people (with him, or working for him), NOT with you. Whatever they say, they're on his side: never treat them as your backup, your partner or your crew.", strings.Join(his, ", "), playerName())
			}
		}
	}
	note += fmt.Sprintf(" You're not %s's friend and not on his side: you came for your own reasons, and you talk to him like the outsider you are.", playerName())
	if dn := ev.downList(); len(dn) > 0 { // (2.2.38) they saw it
		note += fmt.Sprintf(" %s of your group went down here, in front of you: you know it, it shakes you, and it changes how you deal with this.", strings.Join(dn, " and "))
		if ev.leaderNow() == id && ev.leaderNow() != ev.Leader {
			note += " With " + npcName(ev.Leader) + " down, you're the one speaking for your group now."
		}
	}
	if ev.Result != nil && ev.Result.Load() != 0 {
		note += " It's been settled: you're done here and leaving now. You don't hang around, start new business, or go anywhere with him."
	}
	// (2.2.10) both ways it can end, and what to do the moment it's decided
	if ev.IfYes != "" || ev.IfNo != "" {
		note += fmt.Sprintf(" How this ends, one of two ways: if %s agrees, %s (then use BizAgreed). If he refuses, stalls you off or tells you where to go, %s (then use BizRefused, right then: you don't keep asking, and you never just walk off like nothing happened).", playerName(), firstNonEmpty(ev.IfYes, "you get what you came for and go"), firstNonEmpty(ev.IfNo, "you leave unhappy"))
	}
	if ev.Deal != "" && !strings.EqualFold(ev.Deal, "none") {
		note += " The money, exactly: " + ev.Deal + ". Keep who pays whom straight in everything you say, and say it so it can't be heard the wrong way round."
	}
	switch ev.Stage {
	case "waiting":
		note += fmt.Sprintf(" You've been waiting here for %s.", playerName())
	case "talking":
		note += " You're already talking it over with the staff."
	}
	if !toldOwnName(id) {
		note += fmt.Sprintf(" If you haven't told %s your name yet, you do it before anything else (first name, who you're with): names matter.", playerName())
	}
	return []string{note}
}

// toldOwnName (2.1.95): they've said their own first name in a line of theirs.
func toldOwnName(id string) bool {
	n := npcSnapshot(id)
	f := strings.Fields(n.Name)
	if len(f) == 0 {
		return false
	}
	for _, l := range n.History {
		if l.Speaker == n.Name && nameIn(l.Text, f[0]) {
			return true
		}
	}
	return false
}

// bizCrewSize (2.1.92): a racket or a rival crew comes in numbers: 3 up to "Business: at most this many" (10 by
// default); everyone else as they were (2 to 4).
func bizCrewSize(kind string, n int) int {
	if kind != "protection_racket" && kind != "rival_crew" {
		return n
	}
	max := 10
	if ip := pluginByID("intel"); ip != nil {
		if m := int(ip.num("story_business_max")); m >= 2 {
			max = m
		}
	}
	if max <= 3 {
		return max
	}
	return 3 + rand.Intn(max-2)
}

// bizModels: who the game can make for that kind of group, from the people ViceNet has met this save (cops for the
// police; gang members for a racket or a rival crew; people in work or business clothes otherwise), then anyone
// grown-up the game has made around you now. (2.1.62) It read only the persistent characters and then skipped
// every one of them, so it never had a single model: "Start a story" always failed.
func bizModels(kind string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(mk string) {
		if mk != "" && !seen[mk] && len(out) < 12 {
			seen[mk] = true
			out = append(out, mk)
		}
	}
	all := allNPCs()
	gangy := kind == "protection_racket" || kind == "rival_crew"
	want := []string{"business", "suit", "office", "exec", "manager", "worker", "delivery"}
	for _, x := range all {
		if x.ModelKey == "" || x.Deceased || x.VNID != "" && func() bool { _, ok := employeeByKey(x.Key); return ok }() {
			continue
		}
		hay := strings.ToLower(x.ModelName + " " + x.PedType + " " + x.Group)
		switch {
		case kind == "police_inquiry":
			if x.Police {
				add(x.ModelKey)
			}
		case gangy:
			if !x.Police && (strings.Contains(hay, "gang") || strings.Contains(hay, "thug") || strings.Contains(hay, "street")) {
				add(x.ModelKey)
			}
		default:
			if x.Police {
				continue
			}
			for _, w := range want {
				if strings.Contains(hay, w) {
					add(x.ModelKey)
					break
				}
			}
		}
	}
	if kind == "police_inquiry" && len(out) > 0 {
		return out
	}
	if len(out) < 3 { // anyone grown-up the game has made: around you now, then anyone met
		if s := currentWorld(); s != nil {
			for _, p := range s.Peds {
				if p.Human && !p.Dead && p.MK != "" && p.Grp != 0xA49E591C && !p.Follower && p.ID != "player" {
					if n := npcSnapshot(p.ID); n.Key != "" && n.VNID != "" {
						continue // never a copy of someone with a name
					}
					add(p.MK)
				}
			}
		}
		for _, x := range all {
			if x.ModelKey != "" && !x.Police && x.VNID == "" && !x.Deceased {
				add(x.ModelKey)
			}
		}
	}
	return out
}

// stockBiz: a plan without the AI (it didn't answer): fitted to the kind asked for, else a business visit.
func stockBiz(place, kind string) bizPick {
	stock := map[string]bizPick{
		"business_visit":    {Group: "two people in business clothes", Purpose: "they heard about " + place + " and want to talk about working together", TalkTo: "player", Mood: "businesslike", Opener: "You the one who runs this place? We'd like a minute."},
		"police_inquiry":    {Group: "two plainclothes detectives", Purpose: "they got a tip about what goes on at " + place + " and want to ask some questions", TalkTo: "employee", Mood: "tense", Opener: "Vice City PD. Who's in charge here?"},
		"protection_racket": {Group: "three men from a local crew", Purpose: "they want a weekly payment to keep " + place + " safe", TalkTo: "player", Mood: "threatening", Opener: "Nice spot. Be a shame if something happened to it."},
		"rival_crew":        {Group: "a rival crew", Purpose: "they're sizing up " + place + " and want to know who's backing it", TalkTo: "employee", Mood: "tense", Opener: "Who you working for? Somebody better start talking."},
		"insurance":         {Group: "an insurance assessor and an assistant", Purpose: "they're checking " + place + " for the policy", TalkTo: "employee", Mood: "businesslike", Opener: "Morning. We're here about the policy on this property."},
		"opportunity":       {Group: "a promoter and her assistant", Purpose: "she wants to book " + place + " for a private event and pay well for it", TalkTo: "player", Mood: "friendly", Opener: "This place has a vibe. Who do I talk to about renting it out?"},
		"delivery":          {Group: "a delivery crew", Purpose: "they've got a big delivery for " + place + " and need someone to sign", TalkTo: "employee", Mood: "friendly", Opener: "Got a load for you. Who's signing?"},
		"inspector":         {Group: "a city inspector", Purpose: "a routine inspection of " + place, TalkTo: "employee", Mood: "businesslike", Opener: "City inspection. I'll need to look around."},
		"customer_trouble":  {Group: "two unhappy customers", Purpose: "they say they got ripped off at " + place + " and want it made right", TalkTo: "employee", Mood: "tense", Opener: "Hey! We need to talk about what happened last time."},
	}
	if kind == "" || stock[kind].Group == "" {
		ks := bizKindsFit(place, bizKinds) // (2.2.38) one that fits the place
		kind = ks[rand.Intn(len(ks))]
	}
	p := stock[kind]
	p.Kind, p.Count = kind, bizCrewSize(kind, 2+rand.Intn(2))
	return p
}

func capFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

// inBusinessNow: "Start a story": at the nearest of your workplaces, wherever you are, unless one is already going
// on. Within 200 m they're there now (at a random stage); further away it's called like the daily one (a notice and
// a pin, 8 to 11 minutes to get there).
func inBusinessNow(s *Snapshot) bool {
	ws := workplaces()
	if len(ws) == 0 {
		docWrite("intel", "business story: nobody works for you anywhere yet (hire someone first)")
		noticeInfo("", "Business", "Nobody works for you anywhere yet: hire someone first.")
		return false
	}
	bizMu.Lock()
	act := bizActiveLocked()
	var actPlace string
	if act != nil {
		actPlace = act.Place
	}
	bizMu.Unlock()
	if act != nil {
		noticeInfo("", "Business", "One is already going on at "+actPlace+": it has to end first.")
		docWrite("intel", "business story: one is already going on at "+actPlace)
		return false
	}
	best, bd := 0, math.MaxFloat64
	for i, w := range ws {
		if d := math.Hypot(s.Player.X-w.X, s.Player.Y-w.Y); d < bd {
			best, bd = i, d
		}
	}
	w := ws[best]
	pick, err := planBiz(w.Name, "", fmt.Sprintf("%02d:%02d", s.Clock.H, s.Clock.M))
	if err != nil {
		docWrite("intel", "business story at "+w.Name+": "+err.Error())
		return false
	}
	p := &bizPlan{Place: w.Name, X: w.X, Y: w.Y, Z: w.Z, Day: gameDayKey(s), Hour: s.Clock.H, Min: s.Clock.M, Pick: pick}
	bizMu.Lock()
	bizPlans = append(bizPlans, p)
	bizMu.Unlock()
	bizCheck = time.Time{}
	staffNudge()
	return true
}

// bizNoteStaff: for your people at the place where it's going on (goes into their bio, every prompt).
func bizNoteStaff(key, workplace string) string {
	bizMu.Lock()
	p := bizActiveLocked()
	if p == nil || !strings.EqualFold(p.Place, workplace) {
		bizMu.Unlock()
		return ""
	}
	cp := *p
	stage := ""
	if p.Ev != nil {
		stage = p.Ev.Stage
	}
	bizMu.Unlock()
	state := "waiting there for " + playerName()
	if cp.Spawned {
		state = map[string]string{"arrived": "just pulled up", "waiting": "standing around waiting for " + playerName(), "talking": "arguing with you and the others",
			"fight": "in a fist fight with you and the others", "shootout": "in a shootout with you and the others"}[stage]
	}
	return fmt.Sprintf("RIGHT NOW at work (%s): %s turned up %s (%s), and they're %s. %s has been told.", cp.Place, cp.Pick.Group, humanAgo(cp.Announced), cp.Pick.Purpose, state, playerName())
}

// bizOutcomes (2.2.10): every visit has its two endings: if the player agrees, and if he refuses. Filled in by
// kind when the plan didn't say (a crew shaking him down attacks on a no).
func bizOutcomes(p *bizPick) {
	switch p.IfNoDo {
	case "attack", "leave_angry", "leave":
	default:
		switch p.Kind {
		case "protection_racket", "rival_crew":
			p.IfNoDo = "attack"
		case "police_inquiry", "inspector", "insurance", "customer_trouble":
			p.IfNoDo = "leave_angry"
		default:
			p.IfNoDo = "leave"
		}
	}
	if p.Payer != "player" && p.Payer != "them" {
		p.Payer = "none"
	}
	if p.Amount < 0 {
		p.Amount = 0
	}
	if p.Amount > 50000 {
		p.Amount = 50000
	}
	if p.Amount == 0 {
		p.Payer = "none"
	}
	if strings.TrimSpace(p.IfYes) == "" {
		switch p.Payer {
		case "player":
			p.IfYes = fmt.Sprintf("he pays $%d and they go", p.Amount)
		case "them":
			p.IfYes = fmt.Sprintf("they pay him $%d and go", p.Amount)
		default:
			p.IfYes = "they get what they came for and go"
		}
	}
	if strings.TrimSpace(p.IfNo) == "" {
		switch p.IfNoDo {
		case "attack":
			p.IfNo = "they make him regret it, right there"
		case "leave_angry":
			p.IfNo = "they leave angry, and it'll come back on him"
		default:
			p.IfNo = "they leave"
		}
	}
}

// bizResolve (2.2.10): the visit is decided (BizAgreed / BizRefused, or the player's words): what was set out
// for that ending happens. Once.
func bizResolve(ev *bizEvent, yes bool, why string) string {
	if ev == nil || ev.Result == nil || !ev.Result.CompareAndSwap(0, map[bool]int32{true: 1, false: 2}[yes]) {
		return ""
	}
	s := currentWorld()
	bizDecided(ev, yes) // (2.2.36) the visit's quest takes the same branch
	if yes {
		switch ev.Payer {
		case "player":
			r := takeFromPlayer(ev.Amount)
			if r == payShort {
				ev.Result.Store(2)
				docWrite("intel", fmt.Sprintf("business event at %s: you agreed but didn't have $%d", ev.Place, ev.Amount))
				return bizResolveNo(ev, s, "he agreed but didn't have the money")
			}
			recordBizPayment(ev, false, map[int]string{payDone: "completed", payLedger: "ledger", payFailed: "failed"}[r])
			noticeInfo("", "At "+ev.Place, fmt.Sprintf("You paid %s $%s.", ev.Group, commas(ev.Amount)))
		case "them":
			r := giveToPlayer(ev.Amount)
			recordBizPayment(ev, true, map[int]string{payDone: "completed", payLedger: "ledger", payFailed: "failed", payShort: "failed"}[r])
			noticeInfo("", "At "+ev.Place, fmt.Sprintf("%s paid you $%s.", capFirst(ev.Group), commas(ev.Amount)))
		}
		for _, id := range ev.IDs {
			addMemory(id, fmt.Sprintf("At %s, %s agreed: %s.", ev.Place, playerName(), ev.IfYes))
		}
		emitEvent("business_event", map[string]any{"place": ev.Place, "group": ev.Group, "stage": "agreed"}, ev.Leader, "player",
			EmitOpts{Text: fmt.Sprintf("At %s, %s agreed with %s: %s", ev.Place, playerName(), ev.Group, ev.IfYes), Importance: 3, TTL: 20 * time.Minute})
		docWrite("intel", fmt.Sprintf("business event at %s: you agreed (%s): %s", ev.Place, why, ev.IfYes))
		return ev.Group + ": " + ev.IfYes
	}
	return bizResolveNo(ev, s, why)
}

func bizResolveNo(ev *bizEvent, s *Snapshot, why string) string {
	for _, id := range ev.IDs {
		addMemory(id, fmt.Sprintf("At %s, %s refused you (%s): %s.", ev.Place, playerName(), why, ev.IfNo))
	}
	docWrite("intel", fmt.Sprintf("business event at %s: you refused (%s): %s (%s)", ev.Place, why, ev.IfNo, ev.IfNoDo))
	if ev.IfNoDo == "attack" && s != nil {
		ev.Hostile = true
		style := "fists"
		if rand.Intn(100) < C().HostileGunPct {
			style = "gun"
		}
		for _, id := range ev.IDs {
			if q, ok := s.ped(id); ok && !q.Dead && !q.Down {
				armForStyle(id, style)
				markAggressor(id, "player", fmt.Sprintf("%s refused you at %s: %s", playerName(), ev.Place, ev.IfNo))
				sendCmd("ACT", crewAttackAct(id), id, noID, "")
				go pressAttack(id, "player")
			}
		}
		emitEvent("business_event", map[string]any{"place": ev.Place, "group": ev.Group, "stage": "fight"}, ev.Leader, "player",
			EmitOpts{Text: fmt.Sprintf("At %s, %s refused %s, and they went for him: %s", ev.Place, playerName(), ev.Group, ev.IfNo), Importance: 5, TTL: 20 * time.Minute})
		return ev.Group + " turned on you"
	}
	emitEvent("business_event", map[string]any{"place": ev.Place, "group": ev.Group, "stage": "refused"}, ev.Leader, "player",
		EmitOpts{Text: fmt.Sprintf("At %s, %s refused %s: %s", ev.Place, playerName(), ev.Group, ev.IfNo), Importance: 3, TTL: 20 * time.Minute})
	return ev.Group + ": " + ev.IfNo
}

// bizRefusalRe (2.2.10): the player clearly turning them down.
var bizRefusalRe = regexp.MustCompile(`(?i)\b(fuck (off|you|outta here|out of here)|get (lost|out|the fuck)|beat it|go away|piss off|no deal|hell no|not (paying|giving|gonna pay|gonna give|happening|interested)|i'?m not (paying|giving)|you'?re not getting|ain'?t (paying|giving)|kill me|over my dead body|get off my)\b`)
var bizAgreeRe = regexp.MustCompile(`(?i)\b(deal|you got (it|a deal)|i'?ll pay|here'?s (the|your) (money|cash)|fine,? (i'?ll|take it)|okay,? (i'?ll|deal)|we have a deal)\b`)

// bizStaffText (2.2.18): when a visit at one of your places is called, the manager there (else someone working
// there now) texts you what's going on, in their own words: the left-side notice goes away, the text stays in
// your messages with its time. Quiet: the notice already went out (one notice per event).
func bizStaffText(cp bizPlan) {
	placeStaffText(cp.Place, fmt.Sprintf("Right now at the place: %s turned up. Why: %s. Text %s (your boss) about it: who's here and what they want, so he knows to come.", cp.Pick.Group, cp.Pick.Purpose, playerName()),
		fmt.Sprintf("%s just showed up at %s. %s You should get over here.", capFirst(cp.Pick.Group), cp.Place, capFirst(cp.Pick.Purpose)))
}

// bizOutcomeText (2.2.18): the visit's over and you weren't there for the end: the same person texts how it went.
func bizOutcomeText(p *bizPlan, outcome string, loss int) {
	cost := "Nothing was lost."
	if loss > 0 {
		cost = fmt.Sprintf("It cost $%d of the takings.", loss)
	}
	placeStaffText(p.Place, fmt.Sprintf("Earlier %s came to the place (%s). It's over now, and %s wasn't there for the end. How it ended: %s %s Text %s (your boss) how it went: what happened, how it ended, and the money, plainly.", p.Pick.Group, p.Pick.Purpose, playerName(), outcome, cost, playerName()),
		fmt.Sprintf("%s are gone. %s %s", capFirst(p.Pick.Group), outcome, cost))
}

// placeStaffText: the manager at the place (else someone working there) texts the player about it, quietly.
func placeStaffText(place, task, fallback string) {
	var who Employee
	if m, ok := placeManager(place); ok {
		who = m
	} else {
		all, _ := staffAt(place)
		for _, e := range all {
			if e.Status == "active" {
				who = e
				break
			}
		}
	}
	if who.Key == "" {
		return
	}
	n, ok := personaByKey(who.Key)
	if !ok || n.Deceased {
		return
	}
	text := ""
	really := ""
	if pi := placeInfo(place); pi != "" {
		really = "\nWhat the place really is (not what its name says): " + truncate(pi, 400)
	}
	prompt := fmt.Sprintf("You are %s, %s at %s, which %s owns.%s\nWho you are: %s\n%s One or two short lines, the way you text. No greeting fluff. Only the text.",
		n.Name, firstNonEmpty(who.Role, "staff"), place, playerName(), really, truncate(bioText(n), 500), task)
	if out, err := chat("default", withLang([]Msg{{Role: "user", Content: prompt}}), n.Name); err == nil {
		out, _ = splitThought(out)
		out, _ = splitTone(out)
		out, _, _ = splitAction(out)
		text = strings.Trim(strings.TrimSpace(stripSpeechLabel(out)), "\"")
	}
	if text == "" {
		text = fallback
	}
	npcTextsN(who.Key, truncate(text, 400), "", "business_visit", true)
}

// (2.2.38) visits that make sense for the place (what the player wrote about it, its name, its staff): customers
// complaining only where customers come; a private event booked only at a venue; a delivery never to someone's home.
var (
	bizPublicRe = regexp.MustCompile(`(?i)\b(shop|store|bar|club|nightclub|strip|lounge|restaurant|diner|cafe|café|coffee|bakery|salon|barber|tattoo|dealership|motel|hotel|gas|station|market|liquor|pawn|gym|arcade|bowling|cinema|theater|theatre|casino|boutique|spa|car ?wash|garage|mechanic|body ?shop|food|taco|pizza|burger)\b`)
	bizVenueRe  = regexp.MustCompile(`(?i)\b(bar|club|nightclub|lounge|restaurant|hotel|venue|beach|rooftop|casino|strip|ballroom|hall|yacht|pool)\b`)
	bizHomeRe   = regexp.MustCompile(`(?i)\b(home|house|apartment|condo|residence|safehouse|safe house|stash|trailer)\b`)
)

func bizKindFits(kind, place string) bool {
	desc := place + " " + placeInfo(place)
	public := bizPublicRe.MatchString(desc)
	if !public {
		all, _ := staffAt(place)
		for _, e := range all {
			if roleCustomerFacing(e.Role) {
				public = true
				break
			}
		}
	}
	switch kind {
	case "customer_trouble":
		return public
	case "opportunity":
		return bizVenueRe.MatchString(desc)
	case "delivery", "inspector":
		return !bizHomeRe.MatchString(desc) || public
	}
	return true
}

func bizKindsFit(place string, kinds []string) []string {
	var out []string
	for _, k := range kinds {
		if bizKindFits(k, place) {
			out = append(out, k)
		}
	}
	if len(out) == 0 { // nothing in this time's pool fits: the visits any place can get
		for _, k := range []string{"business_visit", "insurance", "police_inquiry", "rival_crew"} {
			if indexOf(kinds, k) >= 0 {
				out = append(out, k)
			}
		}
	}
	if len(out) == 0 {
		return kinds
	}
	return out
}
