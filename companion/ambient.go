package main

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"time"
)

// 1.17 ambient talk:
//   shoutHeard     a shout reaches ShoutRadius: the closest people who can hear it react (not necessarily to the
//                  shouter: to who's next to them, or to themselves), strangers included; everyone in range
//                  remembers hearing it
//   selfTalk       someone on their own mutters to themselves now and then; people near them know it, and one may
//                  remark on it
//   staff          people at work start conversations with customers (the player) instead of waiting
//   weather        a change of weather gets comments, more when it gets worse or starts raining

var playerLineAt time.Time

func setPlayerLineAt() { ambMu.Lock(); playerLineAt = time.Now(); ambMu.Unlock() }
func lastPlayerLineAt() time.Time {
	ambMu.Lock()
	defer ambMu.Unlock()
	return playerLineAt
}

var (
	ambMu          sync.Mutex
	lastSelf       time.Time
	lastStaff      time.Time
	staffSpoke     = map[string]time.Time{}
	lastWeather    time.Time
	lastShoutReact time.Time
)

// reactorsAround: people who could hear a line said by `from` at that spot, closest first: alive, human, not the
// speaker or `except`, within r, and not shut away from it (a car with the windows up, another building).
func reactorsAround(s *Snapshot, from Ped, r float64, except ...string) []Ped {
	var out []Ped
	for _, p := range s.Peds {
		if p.ID == from.ID || p.Dead || !p.Human || p.Prot || containsStr(except, p.ID) {
			continue
		}
		if pedDist(p, from) > r || s.distToPlayer(p) > nearbyR()+5 {
			continue
		}
		if isolatedFromPed(p, from) && pedDist(p, from) > 8 {
			continue
		}
		out = append(out, p)
	}
	// (2.0.13) the speaker's company first, people on another floor last
	rank := func(p Ped) float64 {
		d := pedDist(p, from)
		if from.ID != "" && isTogether(p.ID, from.ID) {
			d -= 100
		}
		if otherFloorPed(p, from) {
			d += 500
		}
		return d
	}
	sort.Slice(out, func(i, j int) bool { return rank(out[i]) < rank(out[j]) })
	return out
}

// reactTarget: who someone reacting to something says it to: the speaker if they know them (or it was meant for
// them), else someone they're out with, else themselves.
func reactTarget(s *Snapshot, p Ped, speaker string) string {
	if speaker != "" && (speaker == "player" || familiarity(p.ID, speaker) >= 0.5) {
		return speaker
	}
	for _, c := range companionsOf(s, p.ID) {
		return c.ID
	}
	return "self"
}

func shoutHeard(speaker, target, line string) {
	s := currentWorld()
	if s == nil {
		return
	}
	sp, ok := s.ped(speaker)
	if !ok {
		return
	}
	name := npcName(speaker)
	cands := reactorsAround(s, sp, C().ShoutRadius, target)
	for _, p := range cands { // (2.2.39) a name only if they know it
		addMemory(p.ID, fmt.Sprintf("heard %s shout: \"%s\"", factName(speaker, p.ID), truncate(line, 100)))
	}
	emitEvent("npc_shout", map[string]any{"line": line, "speaker": name}, speaker, target,
		EmitOpts{Text: name + " shouted: \"" + truncate(line, 120) + "\"", ShortLived: true, Importance: 2})
	// a shout answered by a shout doesn't set off a chain: reactions at most every 10 s
	ambMu.Lock()
	if time.Since(lastShoutReact) < 10*time.Second {
		ambMu.Unlock()
		return
	}
	lastShoutReact = time.Now()
	ambMu.Unlock()
	n := 0
	for _, p := range cands {
		if n >= 2 || p.Combat {
			break
		}
		n++
		id, d := p.ID, pedDist(p, sp)
		to := reactTarget(s, p, speaker)
		trig := fmt.Sprintf("%s just SHOUTED %.0f m from you: \"%s\". React to what you heard, the way you would: you don't have to answer them (you might say something to who's next to you, mutter, shout back, get nervous, or do something about it).", name, d, line)
		if to == speaker {
			trig = fmt.Sprintf("%s just SHOUTED %.0f m from you: \"%s\". React.", name, d, line)
		}
		delay := time.Duration(n) * 700 * time.Millisecond
		go func() {
			time.Sleep(delay)
			requestSpeak(P3Reaction, "", line, 1, func(t *SpeechTurn) { getNPC(id); npcRespondT(id, to, trig, 1, t) })
		}()
	}
}

func selfTalkHeard(speaker, line string) {
	s := currentWorld()
	if s == nil {
		return
	}
	sp, ok := s.ped(speaker)
	if !ok {
		return
	}
	name := npcName(speaker)
	cands := reactorsAround(s, sp, 6)
	for _, p := range cands {
		addMemory(p.ID, fmt.Sprintf("heard %s muttering to themselves: \"%s\"", factName(speaker, p.ID), truncate(line, 100)))
	}
	if len(cands) == 0 {
		return
	}
	p := cands[0]
	chance := 0.15 + 0.5*familiarity(p.ID, speaker)
	if rand.Float64() > chance*math.Min(2, chattiness(p)) {
		return
	}
	id := p.ID
	to := speaker
	if familiarity(p.ID, speaker) < 0.5 {
		to = reactTarget(s, p, "")
	}
	trig := fmt.Sprintf("%s is talking to themselves next to you: \"%s\". Say something about it if you would (to them, to who you're with, or to yourself).", name, line)
	requestSpeak(P4Continuation, "", line, 1, func(t *SpeechTurn) { npcRespondT(id, to, trig, 1, t) })
}

// runAmbient: muttering to oneself and staff starting conversations.
func runAmbient() {
	t := time.NewTicker(3 * time.Second)
	for range t.C {
		c := C()
		s := currentWorld()
		if s == nil || !c.GameMaster || !gameActive() || speechBusy() || p0Active.Load() > 0 || storyTalking() || s.Player.Combat || s.Player.Wanted > 0 {
			continue
		}
		if c.StaffInitiative && time.Since(lastStaff) > 40*time.Second && !s.Player.Veh && time.Since(lastPlayerLineAt()) > 15*time.Second {
			if staffApproach(s) {
				continue
			}
		}
		if c.SelfTalk {
			gap := time.Duration(c.SelfTalkS) * time.Second
			if time.Since(lastSelf) > gap {
				selfTalk(s)
			}
		}
	}
}

func staffApproach(s *Snapshot) bool {
	var best Ped
	bd := 1e9
	for _, p := range s.Peds {
		if p.Dead || !p.Human || p.Prot || p.Combat || p.Flee || p.Veh || p.Follower || p.Guard {
			continue
		}
		d := s.distToPlayer(p)
		if d > 7 || d >= bd {
			continue
		}
		ambMu.Lock()
		recent := time.Since(staffSpoke[p.ID]) < 3*time.Minute
		ambMu.Unlock()
		if recent || !atWork(p) {
			continue
		}
		if _, af := afraidState(p.ID); af { // (2.2.11)
			continue
		}
		// (2.2.11) a business visitor or a walk-in customer isn't staff here, whatever the place makes them look
		// like (Natasha, who'd come to inspect the tanks, "at work" greeting the owner like his employee)
		if bizVisitorOf(p.ID) != nil || customerOf(p.ID) != nil {
			continue
		}
		if _, live := bizLive.Load(p.ID); live {
			continue
		}
		if p.Int != nil && *p.Int >= 0 && *p.Int != s.Player.Interior {
			continue
		}
		best, bd = p, d
	}
	if bd >= 1e9 || rand.Float64() > 0.6 {
		return false
	}
	ambMu.Lock()
	staffSpoke[best.ID] = time.Now()
	ambMu.Unlock()
	lastStaff = time.Now()
	id := best.ID
	trig := fmt.Sprintf("(You're at work. %s is right here, %.0f m from you, a customer or someone walking in. You speak first, like staff do: greet them, ask what they need, offer something, or make small talk about the place.)", playerName(), bd)
	publish("gm", "Game Master", npcName(id)+" (at work) talks to "+playerName(), nil)
	requestSpeak(P3Reaction, "staff", trig, 0, func(t *SpeechTurn) { getNPC(id); npcRespondT(id, "player", trig, 1, t) })
	return true
}

func selfTalk(s *Snapshot) {
	type cand struct {
		p Ped
		w float64
	}
	var cs []cand
	tot := 0.0
	for _, p := range s.Peds {
		if p.Dead || !p.Human || p.Prot || p.Combat || p.Flee || p.Ragdoll || p.Conv || p.Follower || p.Guard {
			continue
		}
		if _, af := afraidState(p.ID); af { // (2.2.11) scared: no musing about other things
			continue
		}
		d := s.distToPlayer(p)
		if d < 3.5 || d > 16 {
			continue // too close: they'd talk to the player; too far: nobody hears it
		}
		if p.Veh && !(p.Open != nil && *p.Open) {
			continue
		}
		alone := true
		for _, q := range s.Peds {
			if q.ID != p.ID && q.Human && !q.Dead && pedDist(p, q) < 5 {
				alone = false
				break
			}
		}
		if !alone {
			continue
		}
		w := chattiness(p)
		cs = append(cs, cand{p, w})
		tot += w
	}
	if len(cs) == 0 {
		return
	}
	lastSelf = time.Now().Add(time.Duration(rand.Intn(20)) * time.Second)
	r := rand.Float64() * tot
	pick := cs[0].p
	for _, c := range cs {
		if r -= c.w; r <= 0 {
			pick = c.p
			break
		}
	}
	id := pick.ID
	trig := "(You're on your own right now. Mutter something to yourself: what's on your mind, something you see, a complaint, a reminder.)"
	requestSpeak(P4Continuation, "", trig, 0, func(t *SpeechTurn) { getNPC(id); npcRespondT(id, "self", trig, 1, t) })
}

// ---------------------------------------------------------------- weather

// weatherSeverity: 0 fine .. 5 storm.
func weatherSeverity(name string) int {
	l := strings.ToLower(name)
	switch {
	case strings.Contains(l, "hurricane") || strings.Contains(l, "thunder") || strings.Contains(l, "storm"):
		return 5
	case strings.Contains(l, "heavy rain") || strings.Contains(l, "downpour"):
		return 4
	case strings.Contains(l, "rain") || strings.Contains(l, "shower") || strings.Contains(l, "drizzle"):
		return 3
	case strings.Contains(l, "fog") || strings.Contains(l, "overcast") || strings.Contains(l, "heavy clouds") || strings.Contains(l, "mist"):
		return 2
	case strings.Contains(l, "cloud") || strings.Contains(l, "haze"):
		return 1
	}
	return 0
}

func runWeatherReactions() {
	ch := subscribeEvents()
	for e := range ch {
		if e.Type != "weather_change" || !C().WeatherReactions || !C().GameMaster || !gameActive() {
			continue
		}
		from, to := fmt.Sprint(e.Data["from"]), fmt.Sprint(e.Data["to"])
		sf, st := weatherSeverity(from), weatherSeverity(to)
		worse, wet := st > sf, st >= 3
		if !worse && !wet && rand.Float64() > 0.5 {
			continue
		}
		if time.Since(lastWeather) < 45*time.Second {
			continue
		}
		s := currentWorld()
		if s == nil {
			continue
		}
		var cands []Ped
		for _, p := range s.Peds {
			if p.Dead || !p.Human || p.Prot || p.Combat || p.Flee || s.distToPlayer(p) > nearbyR() {
				continue
			}
			cands = append(cands, p)
		}
		// outside first (they're the ones getting wet), closest to the player first
		sort.Slice(cands, func(i, j int) bool {
			oi, oj := intOf(cands[i]) == 0 && !cands[i].Veh, intOf(cands[j]) == 0 && !cands[j].Veh
			if oi != oj {
				return oi
			}
			return s.distToPlayer(cands[i]) < s.distToPlayer(cands[j])
		})
		max := 1
		if wet || worse {
			max = 2
		}
		if st >= 4 {
			max = 3
		}
		lastWeather = time.Now()
		for i, p := range cands {
			if i >= max {
				break
			}
			id := p.ID
			where := "outside"
			if intOf(p) > 0 {
				where = "inside, looking out"
			} else if p.Veh {
				where = "in a vehicle"
			}
			how := "changed"
			switch {
			case st >= 3 && sf < 3:
				how = "just started raining"
			case worse:
				how = "just got worse"
			case st < sf:
				how = "just cleared up a bit"
			}
			to2 := reactTarget(s, p, "")
			if s.distToPlayer(p) < 5 && rand.Intn(2) == 0 {
				to2 = "player"
			}
			trig := fmt.Sprintf("(The weather %s: from %s to %s. You're %s. React to it out loud, like people do.)", how, strings.ToLower(from), strings.ToLower(to), where)
			if weatherShelter(p) != "" {
				// (1.23) indoors or in a car: it doesn't touch them; a remark about what they see, not a complaint
				trig = fmt.Sprintf("(Outside, the weather %s: from %s to %s. You're %s, so it doesn't touch you; you can see it. Say something about it only if it matters to you, no complaining about being hot or wet.)", how, strings.ToLower(from), strings.ToLower(to), where)
			}
			delay := time.Duration(i) * 2 * time.Second
			go func() {
				time.Sleep(delay)
				requestSpeak(P3Reaction, "", trig, 1, func(t *SpeechTurn) { getNPC(id); npcRespondT(id, to2, trig, 1, t) })
			}()
		}
	}
}
