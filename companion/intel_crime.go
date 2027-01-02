package main

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// (2.1.28) IntelEngine crime stories and the nemesis record behind them.
//
// Nemeses: people the player knocked out, beat up or attacked are written down (who, what happened, where, when)
// and made persistent, so the game can bring them back. ViceNet's own record (saves\<chain>\nemesis.json) is merged
// with the Leonida Living World script's (leonida_world_state.json, when it runs). The Director then uses them:
//   - Ambush: a nemesis comes back for the player with a crew and says why (the real reason, from the record).
//   - Police hit: the player killed a cop: off-duty cops come for them, saying so.
//   - A hit on a companion: someone who's an enemy of one of the player's companions sends a hitman, for a reason
//     that's in their own memories (no reason on record: no hit).
//   - Drive-bys and shootings: a gang member (or a nemesis) shoots from a car or on foot, at the player only for a
//     reason on record, otherwise at a rival gang's member.
//   - Fist fights, carjackings (an NPC's car) and hijackings (the player's stopped car).
// Never in any of these: the player's companions, and people who are the player's friends or closer.

type NemReason struct {
	What  string    `json:"what"`
	Where string    `json:"where"`
	At    time.Time `json:"at"`
}

type Nemesis struct {
	Key     string      `json:"key"`
	Name    string      `json:"name"`
	Score   int         `json:"score"`
	Reasons []NemReason `json:"reasons"`
	Group   string      `json:"group,omitempty"`
	Model   string      `json:"model_key,omitempty"` // their look, for their crew
	Last    time.Time   `json:"last"`
	UsedAt  time.Time   `json:"used_at,omitempty"` // the last story they were in
}

type CopKill struct {
	Name  string    `json:"name"`
	Where string    `json:"where"`
	At    time.Time `json:"at"`
	Model string    `json:"model_key,omitempty"`
	Used  bool      `json:"used,omitempty"`
}

var (
	nemMu   sync.Mutex
	nemPath string
	nemData struct {
		Nemeses  map[string]*Nemesis `json:"nemeses"`
		CopKills []CopKill           `json:"cop_kills"`
	}
)

func nemFile() string { return filepath.Join(chainDir(), "nemesis.json") }

// nemLoadLocked: the record of the current save chain (read again when the chain changed).
func nemLoadLocked() {
	f := nemFile()
	if f == nemPath && nemData.Nemeses != nil {
		return
	}
	nemPath = f
	nemData.Nemeses, nemData.CopKills = map[string]*Nemesis{}, nil
	if b, err := readSave(f); err == nil {
		_ = json.Unmarshal(b, &nemData)
	}
	if nemData.Nemeses == nil {
		nemData.Nemeses = map[string]*Nemesis{}
	}
}

func nemSaveLocked() {
	b, err := json.MarshalIndent(nemData, "", " ")
	if err != nil {
		return
	}
	_ = writeSave(nemPath, b)
}

// friendPlus: the player's friend or closer (never a target or attacker in these stories).
func friendPlus(key string) bool {
	switch relationLevel(getRelation(key, "player")) {
	case "friend", "close friend", "confidant", "partner", "lover", "family":
		return true
	}
	return false
}

// storyHostileOK: someone who may be in a hostile story (not a companion, not a friend, alive).
func storyHostileOK(n NPC) bool {
	return n.Key != "" && !n.Deceased && !isCompanionNPC(n) && !friendPlus(n.Key)
}

// recordNemesis: the player did something to p that they'd hold against them.
func recordNemesis(p Ped, what string, delta int) {
	n := npcSnapshot(p.ID)
	if n.Key == "" {
		getNPC(p.ID)
		n = npcSnapshot(p.ID)
	}
	if p.Follower || p.Guard || p.Prot || n.Police || !storyHostileOK(n) {
		return
	}
	where := describeLocation(p.X, p.Y, intOf(p))
	go func(id string) {
		_, _ = persistNPC(id, "the player "+what) // they can be brought back for what comes next
		key := memKey(id)
		if key == "" {
			return
		}
		x := npcSnapshot(id)
		nemMu.Lock()
		defer nemMu.Unlock()
		nemLoadLocked()
		nm := nemData.Nemeses[key]
		if nm == nil {
			// (2.5.5) not everyone holds a grudge: a new one starts only this often (Settings, default 50%)
			if rand.Intn(100) >= nemesisChancePct() {
				docWrite("nemesis", fmt.Sprintf("%s lets it go (%s): no grudge this time (%d%% chance)", x.Name, what, nemesisChancePct()))
				return
			}
			nm = &Nemesis{Key: key}
			nemData.Nemeses[key] = nm
		}
		nm.Name, nm.Group, nm.Model, nm.Last = x.Name, x.Group, x.ModelKey, time.Now()
		nm.Score += delta
		if nm.Score > 100 {
			nm.Score = 100
		}
		if len(nm.Reasons) == 0 || nm.Reasons[len(nm.Reasons)-1].What != what || time.Since(nm.Reasons[len(nm.Reasons)-1].At) > 10*time.Minute {
			nm.Reasons = append(nm.Reasons, NemReason{What: what, Where: where, At: time.Now()})
			if len(nm.Reasons) > 8 {
				nm.Reasons = nm.Reasons[len(nm.Reasons)-8:]
			}
		}
		nemSaveLocked()
		docWrite("nemesis", fmt.Sprintf("%s holds it against %s: %s at %s (score %d)", x.Name, playerName(), what, where, nm.Score))
	}(p.ID)
}

// recordCopKill: the player killed a police officer.
func recordCopKill(p Ped) {
	n := npcSnapshot(p.ID)
	name := n.Name
	if name == "" {
		name = "a police officer"
	}
	nemMu.Lock()
	defer nemMu.Unlock()
	nemLoadLocked()
	nemData.CopKills = append(nemData.CopKills, CopKill{Name: name, Where: describeLocation(p.X, p.Y, intOf(p)), At: time.Now(), Model: firstNonEmpty(n.ModelKey, p.MK)})
	if len(nemData.CopKills) > 20 {
		nemData.CopKills = nemData.CopKills[len(nemData.CopKills)-20:]
	}
	nemSaveLocked()
}

// nemesisReason: their grudge in words, from the record ("you knocked them out cold at X, 2 hours ago").
func nemesisReason(nm *Nemesis) string {
	var l []string
	for i := len(nm.Reasons) - 1; i >= 0 && len(l) < 2; i-- {
		r := nm.Reasons[i]
		l = append(l, fmt.Sprintf("%s %s %s, %s", playerName(), r.What, atPlace(r.Where), humanAgo(r.At)))
	}
	return strings.Join(l, "; and before that ")
}

// llwNemeses: the Leonida Living World script's nemeses (name -> id, tier, reason), merged in when it runs.
func llwNemeses() []*Nemesis {
	b, err := os.ReadFile(filepath.Join(baseDir, "leonida_world_state.json"))
	if err != nil {
		return nil
	}
	var st struct {
		Nemeses map[string]struct {
			ID       string `json:"id"`
			Score    int    `json:"score"`
			Tier     string `json:"tier"`
			Reason   string `json:"reason"`
			District string `json:"district"`
		} `json:"nemeses"`
	}
	if json.Unmarshal(b, &st) != nil {
		return nil
	}
	var out []*Nemesis
	for name, v := range st.Nemeses {
		if v.ID == "" {
			continue
		}
		key := memKey(v.ID)
		if key == "" {
			continue
		}
		what := map[string]string{"fight": "got into a fight with them", "assault": "attacked them", "robbery": "robbed them"}[v.Reason]
		if what == "" {
			what = v.Reason
		}
		out = append(out, &Nemesis{Key: key, Name: name, Score: v.Score, Reasons: []NemReason{{What: what, Where: v.District}}})
	}
	return out
}

// pickNemesis: one who'd come back now (score, not seen or used lately), weighted by score.
func pickNemesis(s *Snapshot) (*Nemesis, NPC, bool) {
	nemMu.Lock()
	nemLoadLocked()
	var list []*Nemesis
	for _, nm := range nemData.Nemeses {
		c := *nm
		list = append(list, &c)
	}
	nemMu.Unlock()
	for _, x := range llwNemeses() {
		dup := false
		for _, y := range list {
			if y.Key == x.Key {
				dup = true
				y.Score = int(math.Max(float64(y.Score), float64(x.Score)))
			}
		}
		if !dup {
			list = append(list, x)
		}
	}
	type cand struct {
		nm *Nemesis
		n  NPC
	}
	var cands []cand
	total := 0
	for _, nm := range list {
		n, ok := personaByKey(nm.Key)
		if !ok || nm.Score < 12 || !storyHostileOK(n) || time.Since(nm.UsedAt) < 45*time.Minute {
			continue
		}
		if n.ID != "" {
			if _, here := s.ped(n.ID); here {
				continue // around already: whatever happens, happens
			}
		}
		if len(nm.Reasons) > 0 && time.Since(nm.Reasons[len(nm.Reasons)-1].At) < 10*time.Minute {
			continue // not straight away
		}
		w := pickWeight(n, s)
		if w == 0 {
			continue
		}
		nm2 := *nm
		nm2.Score = int(float64(nm.Score) * w)
		cands = append(cands, cand{&nm2, n})
		total += nm2.Score
	}
	if len(cands) == 0 {
		return nil, NPC{}, false
	}
	r := rand.Intn(total)
	for _, c := range cands {
		if r < c.nm.Score {
			return c.nm, c.n, true
		}
		r -= c.nm.Score
	}
	return cands[0].nm, cands[0].n, true
}

func markNemesisUsed(key string) {
	nemMu.Lock()
	defer nemMu.Unlock()
	nemLoadLocked()
	if nm := nemData.Nemeses[key]; nm != nil {
		nm.UsedAt = time.Now()
		nemSaveLocked()
	}
}

func nemStatus() []map[string]any {
	nemMu.Lock()
	nemLoadLocked()
	out := []map[string]any{}
	for _, nm := range nemData.Nemeses {
		out = append(out, map[string]any{"key": nm.Key, "name": nm.Name, "score": nm.Score, "why": nemesisReason(nm)})
	}
	nemMu.Unlock()
	npcMu.Lock()
	for _, m := range out {
		n := npcs[m["key"].(string)]
		m["dead"], m["known"] = n != nil && n.Deceased, n != nil
	}
	npcMu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i]["score"].(int) != out[j]["score"].(int) {
			return out[i]["score"].(int) > out[j]["score"].(int)
		}
		return out[i]["name"].(string)+out[i]["key"].(string) < out[j]["name"].(string)+out[j]["key"].(string)
	})
	return out
}

// nemTop: the strongest ten, for the plugin's own summary.
func nemTop() []map[string]any {
	l := nemStatus()
	if len(l) > 10 {
		l = l[:10]
	}
	return l
}

// nemCounts (2.2.65): how many hold something against the player, and how many of them are alive.
func nemCounts() map[string]int {
	c := map[string]int{"total": 0, "alive": 0, "dead": 0}
	for _, m := range nemStatus() {
		c["total"]++
		if m["dead"].(bool) {
			c["dead"]++
		} else {
			c["alive"]++
		}
	}
	return c
}

// nemRemove (2.2.65): off the nemesis record (mode keys, dead or all). peace: whoever still disliked the player
// is neutral to them again (otherwise the grudge stories would bring them back as an enemy). What they remember
// stays; doing something to them again puts them back on the record.
func nemRemove(mode string, keys []string, peace bool) int {
	want := map[string]bool{}
	for _, k := range keys {
		want[k] = true
	}
	dead := map[string]bool{}
	if mode == "dead" {
		for _, m := range nemStatus() {
			if m["dead"].(bool) {
				dead[m["key"].(string)] = true
			}
		}
	}
	var gone []string
	nemMu.Lock()
	nemLoadLocked()
	for k := range nemData.Nemeses {
		if mode == "all" || (mode == "dead" && dead[k]) || (mode == "keys" && want[k]) {
			delete(nemData.Nemeses, k)
			gone = append(gone, k)
		}
	}
	if len(gone) > 0 {
		nemSaveLocked()
	}
	nemMu.Unlock()
	if peace && len(gone) > 0 {
		relMu.Lock()
		for _, k := range gone {
			pk, _, _ := pairKey(k, "player")
			if r := rels[pk]; r != nil && r.Affinity < 0 {
				r.Affinity = 0
			}
		}
		relMu.Unlock()
		saveRelations()
	}
	if len(gone) > 0 {
		docWrite("nemesis", fmt.Sprintf("%d taken off the nemesis record on the dashboard", len(gone)))
	}
	return len(gone)
}

// ---- the stories

// storyAbout: background the player gave for a story started from the dashboard ("" = none).
var (
	storyAboutMu sync.Mutex
	storyAboutV  string
)

func storyAbout() string {
	storyAboutMu.Lock()
	defer storyAboutMu.Unlock()
	return storyAboutV
}

func setStoryAbout(s string) {
	storyAboutMu.Lock()
	storyAboutV = strings.TrimSpace(s)
	storyAboutMu.Unlock()
}

func aboutNote() string {
	if a := storyAbout(); a != "" {
		return " What it's about (the player's brief for this story): " + a + "."
	}
	return ""
}

// inNemesisAmbush: a nemesis comes back for the player with a crew, saying why.
func inNemesisAmbush(s *Snapshot, crew int) bool {
	nm, n, ok := pickNemesis(s)
	if !ok {
		return false
	}
	why := nemesisReason(nm)
	if why == "" {
		return false
	}
	why = "payback: " + why + aboutNote()
	by := hostileBy() // (2.1.31) mostly by car (IntelEngine setting)
	if _, err := startHostileVisit(n, by, why); err != nil {
		inDirNote(n.Name + " couldn't come after you (" + err.Error() + ")")
		return false
	}
	if crew > 0 {
		visitMu.Lock()
		if v := visits[n.Key]; v != nil {
			v.Crew = crew
		}
		visitMu.Unlock()
	}
	markNemesisUsed(nm.Key)
	storyStart("ambush", n.Name, n.Key, playerName(), why, fmt.Sprintf("hostile: they attack when they reach you, with %d more; %s", crew, map[bool]string{true: "mostly by car", false: "on foot"}[by == "car"]), true)
	return true
}

// spawnCrew: a hostile visitor's crew turns up with them (people of their kind) and goes for the target.
// (2.1.65) Came by car: the crew carpools, at most 4 to a car, in as many cars as it takes (up to 3), driven up from
// out of sight behind you; they pile out and go for you when they get there. On foot (or no road for a car): they
// turn up around the leader spread out, draw on you while the leader has their say, open fire when the leader does
// (or after 20 s), and one or two of them speak up too, instead of standing in a row saying nothing.
func spawnCrew(v *Visit, leader Ped) {
	if v.Crew <= 0 {
		return
	}
	n := npcSnapshot(v.Key)
	models := crewModels(n)
	if len(models) == 0 {
		return
	}
	target := v.Target
	tgt := target
	if tgt == "player" {
		tgt = noID
	}
	style := firstNonEmpty(v.Style, "gun")
	onSpawn := func(id string) {
		visitMu.Lock()
		v.CrewIDs = append(v.CrewIDs, id) // (2.2.18) the leader waits for these
		visitMu.Unlock()
		addMemory(id, "You came with "+n.Name+" to settle a score with "+v.TargetName+": "+v.Why)
		markAggressor(id, v.Target, "you came with "+n.Name+" to settle a score: "+v.Why) // (2.1.50)
		armForStyle(id, style)                                                            // (2.2.6) the way their leader came
	}
	left := v.Crew
	if v.outOfCar || v.By == "car" {
		if s := currentWorld(); s != nil {
			for cars := 0; left > 0 && cars < 3; cars++ {
				k := left
				if k > 4 {
					k = 4
				}
				mk := crewCarModel(n)
				if cars > 0 || mk == "" {
					mk = bizCarModel([]string{"rival_crew", "protection_racket"}[rand.Intn(2)])
				}
				if _, err := spawnCrewCar(s, mk, models, k, target, onSpawn); err != nil {
					docWrite("nemesis", n.Name+"'s crew: no car ("+err.Error()+"); the rest come on foot")
					break
				}
				left -= k
				docWrite("nemesis", fmt.Sprintf("%s's crew: a car of %d driving up", n.Name, k))
			}
		}
	}
	var foot []string
	for i := 0; i < left; i++ {
		// (2.1.74) out of sight behind you, 45-70 m off, and they come running: spawned 4-8 m round the leader,
		// right in your face, they were easy to drop the moment they appeared
		x, y, z := leader.X+3, leader.Y+3, leader.Z
		if w := currentWorld(); w != nil {
			x, y, z = spawnBehindTurn(w, 45+rand.Float64()*25, float64(rand.Intn(70)-35))
		}
		id, err := spawnPedAt(models[rand.Intn(len(models))], x, y, z+0.3, 0)
		if err != nil {
			continue
		}
		keepAlive(id)
		getNPC(id)
		onSpawn(id)
		foot = append(foot, id)
	}
	if len(foot) > 0 {
		go func() {
			for _, id := range foot {
				waitSeen(id, 3*time.Second)
				sendCmd("ACT", "approach", id, tgt, "run") // running in, then guns on them while the leader talks
			}
			aimed := map[string]bool{}
			for t0 := time.Now(); time.Since(t0) < 25*time.Second && len(aimed) < len(foot); time.Sleep(500 * time.Millisecond) {
				w := currentWorld()
				if w == nil {
					continue
				}
				for _, id := range foot {
					if aimed[id] {
						continue
					}
					p, ok := w.ped(id)
					if !ok || p.Dead {
						aimed[id] = true
						continue
					}
					d := w.distToPlayer(p)
					if target != "player" {
						if q, ok := w.ped(target); ok {
							d = pedDist(p, q)
						}
					}
					if d < 16 {
						aimed[id] = true
						if style == "fists" {
							sendCmd("ACT", "brawl", id, tgt, "") // (2.2.6) fists first
						} else {
							sendCmd("ACT", "aim_at", id, tgt, "20,0")
						}
					}
				}
			}
			for _, id := range foot {
				if !aimed[id] {
					if style == "fists" {
						sendCmd("ACT", "brawl", id, tgt, "")
					} else {
						sendCmd("ACT", "aim_at", id, tgt, "20,0")
					}
				}
			}
			// one or two of them have something to say as well
			for i, id := range foot {
				if i >= 2 {
					break
				}
				who, line := id, fmt.Sprintf("(You came with %s to settle a score with %s: %s. Back %s up with one short, hard line of your own, in your own words.)", n.Name, v.TargetName, v.Why, n.Name)
				go func(d time.Duration) {
					time.Sleep(d)
					requestSpeak(P3Reaction, "crew-bark", line, 0, func(t *SpeechTurn) { npcRespondT(who, target, line, 0, t) })
				}(time.Duration(4+i*3) * time.Second)
			}
			// they open fire when the leader does
			for t0 := time.Now(); time.Since(t0) < 20*time.Second; time.Sleep(500 * time.Millisecond) {
				if s := currentWorld(); s != nil {
					if lp, ok := s.ped(v.Ent); !ok || lp.Dead || lp.Combat {
						break
					}
				}
			}
			for _, id := range foot {
				sendCmd("ACT", "attack", id, tgt, "")
			}
		}()
	}
	docWrite("nemesis", fmt.Sprintf("%s brought %d with them (%d people in all; %d on foot)", n.Name, v.Crew, v.Crew+1, len(foot)))
}

// crewModels: looks for a crew: people of the leader's relationship group seen before, else the leader's own model.
func crewModels(n NPC) []string {
	var out []string
	if n.Group != "" {
		for _, x := range personas() {
			if x.Group == n.Group && x.ModelKey != "" && x.Key != n.Key && !x.Police {
				out = append(out, x.ModelKey)
			}
			if len(out) >= 12 {
				break
			}
		}
	}
	if len(out) == 0 && n.ModelKey != "" {
		out = append(out, n.ModelKey)
	}
	return out
}

// inPoliceHit: the player killed a cop: off-duty officers come for them, out of sight first, and say why.
func inPoliceHit(s *Snapshot, max int) bool {
	nemMu.Lock()
	nemLoadLocked()
	idx := -1
	for i := len(nemData.CopKills) - 1; i >= 0; i-- {
		k := nemData.CopKills[i]
		if !k.Used && time.Since(k.At) > 10*time.Minute && time.Since(k.At) < 6*time.Hour {
			idx = i
			break
		}
	}
	var kill CopKill
	if idx >= 0 {
		nemData.CopKills[idx].Used = true
		kill = nemData.CopKills[idx]
		nemSaveLocked()
	}
	nemMu.Unlock()
	if idx < 0 || s.Player.Interior != 0 || s.Player.Veh {
		return false
	}
	models := policeModels()
	if kill.Model != "" {
		models = append(models, kill.Model)
	}
	if len(models) == 0 {
		return false
	}
	n := 2
	if max > 2 {
		n = 2 + rand.Intn(max-1)
	}
	why := fmt.Sprintf("%s killed %s %s, %s: one of yours", playerName(), kill.Name, atPlace(kill.Where), humanAgo(kill.At))
	var first string
	if hostileByCar() { // (2.1.31) mostly they drive up, in an unmarked car
		if id, err := spawnCrewCars(s, crewCarModel(NPC{}), models, n, "player", func(id string) { // (2.1.65) 4 to a car
			addMemory(id, "You came after "+playerName()+" off the books, because "+why+".")
			// (2.1.96) the ones who came by car are the attackers too (only the ones on foot were marked: those
			// by car got out and chatted, in scenes about "gunfire this afternoon")
			markAggressor(id, "player", strings.Replace(why, ": one of yours", ": one of yours, a cop", 1))
		}); err == nil {
			first = id
		} else {
			docWrite("intel", "police hit by car: "+err.Error()+"; on foot")
		}
	}
	for i := 0; i < n && first == ""; i++ {
		bx, by, bz := spawnBehindTurn(s, 70+float64(i)*4, float64(rand.Intn(60)-30))
		if rx, ry, rz, _, ok := roadNode(bx, by, bz); ok {
			bx, by, bz = rx+3, ry, rz
		}
		id, err := spawnPedAt(models[rand.Intn(len(models))], bx, by, bz+0.5, 0)
		if err != nil {
			continue
		}
		keepAlive(id)
		getNPC(id)
		addMemory(id, "You came after "+playerName()+" off the books, because "+why+".")
		markAggressor(id, "player", strings.Replace(why, ": one of yours", ": one of yours, a cop", 1))
		go aimThenAttack(id, "player") // (2.1.50)
		if first == "" {
			first = id
		}
	}
	if first == "" {
		return false
	}
	trig := "(You're a cop and you came after " + playerName() + " off the books, because " + why + ". One short, cold line as you close in that makes it clear that's why.)" + aboutNote()
	speakWhenClose(first, "player", trig, "intel-copHit")
	go companionsLearnWhy(fmt.Sprintf("%d off-duty cops", n), playerName(), strings.Replace(why, ": one of yours", ": one of theirs", 1)) // (2.1.49)
	storyStart("police_hit", fmt.Sprintf("%d off-duty cops", n), "", playerName(), why, "hostile: they attack on sight, one says why as they close in", true)
	return true
}

func policeModels() []string {
	var out []string
	for _, x := range personas() {
		if x.Police && x.ModelKey != "" {
			out = append(out, x.ModelKey)
			if len(out) >= 8 {
				break
			}
		}
	}
	return out
}

// inCompanionHit: someone who's an enemy of one of the player's companions, for a reason in their own memories,
// sends a hitman after that companion.
func inCompanionHit(s *Snapshot) bool {
	if s.Player.Interior != 0 {
		return false
	}
	for _, c := range s.Peds {
		if !c.Follower && !c.Guard {
			continue
		}
		cn := npcSnapshot(c.ID)
		if cn.Key == "" {
			continue
		}
		for _, x := range personas() {
			if x.Key == cn.Key || !storyHostileOK(x) || inUsed("hit|"+x.Key+"|"+cn.Key) || pickWeight(x, s) == 0 {
				continue
			}
			r := getRelation(x.Key, cn.Key)
			if relationLevel(r) != "enemy" && r.Affinity > -40 {
				continue
			}
			ms := recallMemories(x.Key, cn.Name, 3)
			reason := ""
			for _, m := range ms {
				if strings.Contains(strings.ToLower(m.Content), strings.ToLower(firstNonEmpty(cn.First, cn.Name))) {
					reason = m.Content
					break
				}
			}
			if reason == "" {
				continue // no known reason: no hit
			}
			models := crewModels(x)
			if len(models) == 0 {
				continue
			}
			why := x.Name + " paid you to hurt " + cn.Name + ", because of this (what " + x.Name + " remembers): " + truncate(reason, 220)
			id := ""
			if hostileByCar() { // (2.1.31) mostly the hitman drives up
				if cid, err := spawnCrewCar(s, crewCarModel(x), models, 1, c.ID, func(id string) { addMemory(id, why); markAggressor(id, c.ID, why) }); err == nil {
					id = cid
				}
			}
			if id == "" {
				bx, by, bz := spawnBehindTurn(s, 60, float64(rand.Intn(80)-40))
				if rx, ry, rz, _, ok := roadNode(bx, by, bz); ok {
					bx, by, bz = rx+3, ry, rz
				}
				fid, err := spawnPedAt(models[rand.Intn(len(models))], bx, by, bz+0.5, 0)
				if err != nil {
					continue
				}
				id = fid
				keepAlive(id)
				getNPC(id)
				addMemory(id, why)
				markAggressor(id, c.ID, why)
				go aimThenAttack(id, c.ID) // (2.1.50)
			}
			inMarkUsed("hit|" + x.Key + "|" + cn.Key)
			trig := "(" + why + ". You've found " + cn.Name + ". One short line, to them, that says who sent you and why.)" + aboutNote()
			speakWhenClose(id, c.ID, trig, "intel-hit")
			go companionsLearnWhy("a hitman sent by "+x.Name, cn.Name, strings.Replace(why, " paid you to hurt ", " paid a hitman to hurt ", 1)) // (2.1.49)
			storyStart("companion_hit", "a hitman sent by "+x.Name, "", cn.Name, why, "hostile: goes for "+cn.Name+", says who sent them", true)
			return true
		}
	}
	return false
}

var gangRe = regexp.MustCompile(`(?i)gang|dealer|^g_`)

// gangOf: a person's gang (their relationship group / model), "" for nobody's.
func gangOf(p Ped) string {
	g := strings.ToUpper(groupName(uint32(p.Grp)))
	if gangRe.MatchString(g) {
		return g
	}
	n := npcSnapshot(p.ID)
	if strings.HasPrefix(strings.ToLower(n.ModelName), "g_") {
		return firstNonEmpty(g, n.ModelName)
	}
	return ""
}

// playerCrossedGang: the player's own recent violence near this gang's people, in words ("" = nothing on record).
func playerCrossedGang(s *Snapshot, gang string) string {
	for _, e := range recentEvents("", 40) {
		if time.Since(e.Time) > 45*time.Minute || (e.Type != "assault" && e.Type != "death" && e.Type != "downed") {
			continue
		}
		if !strings.Contains(strings.ToLower(e.Text), "player") && !containsStr(e.Actors, "player") {
			continue
		}
		for _, a := range e.Actors {
			if a == "player" {
				continue
			}
			if p, ok := s.ped(a); ok && gangOf(p) == gang {
				return e.Text + " (" + humanAgo(e.Time) + ")"
			}
			if n := npcSnapshot(a); strings.EqualFold(n.Group, gang) {
				return e.Text + " (" + humanAgo(e.Time) + ")"
			}
		}
	}
	return ""
}

// inGangAmbush: gang members nearby jump the player, only for something the player did to their people.
func inGangAmbush(s *Snapshot, max int) bool {
	byGang := map[string][]Ped{}
	for _, p := range s.Peds {
		if p.Dead || !p.Human || p.Prot || p.Follower || p.Guard || p.PC != 0 || s.distToPlayer(p) > 45 {
			continue
		}
		if g := gangOf(p); g != "" && storyHostileOK(npcSnapshot(p.ID)) {
			byGang[g] = append(byGang[g], p)
		}
	}
	for g, list := range byGang {
		why := playerCrossedGang(s, g)
		if why == "" {
			continue
		}
		sort.Slice(list, func(i, j int) bool { return s.distToPlayer(list[i]) < s.distToPlayer(list[j]) })
		if len(list) > max {
			list = list[:max]
		}
		for i, p := range list {
			markAggressor(p.ID, "player", why)
			aimThenAttack(p.ID, "player") // (2.1.50) guns on them first, the reason said, then they open fire
			if i == 0 {
				trig := "(You and your people are holding your guns on " + playerName() + " right now and are about to open fire, because of this: " + why + ". One or two lines, to them, that say exactly what this is about (the actual thing they did) before the shooting starts.)" + aboutNote()
				speakWhenClose(p.ID, "player", trig, "intel-ambush")
			}
		}
		go companionsLearnWhy(fmt.Sprintf("%d people from %s", len(list), g), playerName(), why) // (2.1.49)
		inDirNote(fmt.Sprintf("ambush by %d of %s: %s", len(list), g, why))
		return true
	}
	return false
}

// inDriveBy: a gang member in a car shoots out of it: at the player for something on record, else at a rival
// gang's member nearby.
func inDriveBy(s *Snapshot) bool {
	for _, p := range s.Peds {
		if !p.Veh || p.Dead || p.Prot || p.Follower || p.Guard || s.distToPlayer(p) > 80 {
			continue
		}
		g := gangOf(p)
		if g == "" || !storyHostileOK(npcSnapshot(p.ID)) {
			continue
		}
		if why := playerCrossedGang(s, g); why != "" && !s.Player.Veh {
			sendCmd("ACT", "driveby", p.ID, noID, "")
			trig := "(You're shooting at " + playerName() + " out of the car, because of this: " + why + ". One short shouted line.)" + aboutNote()
			id := p.ID
			requestSpeak(P2Urgent, "intel-driveby", trig, 0, func(ts *SpeechTurn) { npcRespondT(id, "player", trig, 1, ts) })
			inDirNote(npcName(p.ID) + " does a drive-by on you: " + why)
			return true
		}
		for _, q := range s.Peds {
			if q.ID == p.ID || q.Dead || q.Veh || q.Follower || q.Guard || q.Prot || pedDist(p, q) > 50 {
				continue
			}
			if rg := gangOf(q); rg != "" && rg != g && storyHostileOK(npcSnapshot(q.ID)) {
				sendCmd("ACT", "driveby", p.ID, q.ID, "")
				emitEvent("director_story", map[string]any{"story": "driveby"}, p.ID, q.ID, EmitOpts{Text: npcName(p.ID) + " (" + g + ") shoots at " + npcName(q.ID) + " (" + rg + ") from a car", Importance: 4})
				inDirNote(npcName(p.ID) + " does a drive-by on a rival (" + rg + ")")
				return true
			}
		}
	}
	return false
}

// inShooting: a gang member on foot opens fire on a rival gang's member nearby (gang beef, not random).
func inShooting(s *Snapshot) bool {
	for _, p := range storyPeds(s, 70) {
		if p.Veh || !p.Armed {
			continue
		}
		g := gangOf(p)
		if g == "" {
			continue
		}
		for _, q := range s.Peds {
			if q.ID == p.ID || q.Dead || q.Follower || q.Guard || q.Prot || pedDist(p, q) > 40 {
				continue
			}
			if rg := gangOf(q); rg != "" && rg != g && storyHostileOK(npcSnapshot(q.ID)) {
				act("attack", npcSnapshot(p.ID), q.ID, "")
				trig := "(You just spotted " + npcName(q.ID) + " from " + rg + " (your rivals) on your turf and you're opening fire. One short shouted line.)" + aboutNote()
				id, qid := p.ID, q.ID
				requestSpeak(P2Urgent, "intel-shooting", trig, 0, func(ts *SpeechTurn) { npcRespondT(id, qid, trig, 1, ts) })
				inDirNote(npcName(p.ID) + " (" + g + ") opens fire on " + npcName(q.ID) + " (" + rg + ")")
				return true
			}
		}
	}
	return false
}

// inFistFight: two strangers near the player get into it and it comes to blows.
func inFistFight(s *Snapshot) bool {
	ps := storyPeds(s, nearbyR())
	for i := range ps {
		for j := i + 1; j < len(ps); j++ {
			a, b := ps[i], ps[j]
			if a.Veh || b.Veh || a.Armed || b.Armed || pedDist(a, b) > 8 || isolatedFromPed(a, b) || familiarity(a.ID, b.ID) >= 0.5 {
				continue
			}
			getNPC(a.ID)
			getNPC(b.ID)
			topic := "an argument that turns into a fist fight: " + firstNonEmpty(storyAbout(), argueTopics[rand.Intn(len(argueTopics))]) + ". By the last line one of them swings."
			triggerGameMasterTopic(topic, a.ID, b.ID)
			aid, bid := a.ID, b.ID
			go func() {
				time.Sleep(18 * time.Second)
				w := currentWorld()
				if w == nil {
					return
				}
				pa, ok1 := w.ped(aid)
				pb, ok2 := w.ped(bid)
				if !ok1 || !ok2 || pa.Dead || pb.Dead || pedDist(pa, pb) > 12 {
					return
				}
				act("brawl", npcSnapshot(aid), bid, "")
				emitEvent("director_story", map[string]any{"story": "fistfight"}, aid, bid, EmitOpts{Text: npcName(aid) + " and " + npcName(bid) + " started a fist fight", ShortLived: true, Importance: 3})
			}()
			inDirNote(npcName(a.ID) + " and " + npcName(b.ID) + " are about to fight")
			return true
		}
	}
	return false
}

var crookGroups = regexp.MustCompile(`(?i)gang|dealer|tweaker|shabby|homeless|hustler`)

// crook: someone who'd jack a car (gang, dealers, tweakers, the desperate), not a companion or friend.
func crook(p Ped) bool {
	n := npcSnapshot(p.ID)
	if !storyHostileOK(n) && n.Key != "" {
		return false
	}
	if gangOf(p) != "" || crookGroups.MatchString(groupName(uint32(p.Grp))) || crookGroups.MatchString(n.Group) {
		return true
	}
	o := strings.ToLower(n.Occupation)
	return strings.Contains(o, "thief") || strings.Contains(o, "dealer") || strings.Contains(o, "hustler") || strings.Contains(o, "gang")
}

// inHijack: the player sits in a stopped car: a crook nearby pulls them out of it and takes it.
func inHijack(s *Snapshot) bool {
	if !s.Player.Veh || !s.Player.Drv || s.Player.Speed > 1 || s.Player.Wanted > 0 {
		return false
	}
	car := ""
	for _, v := range s.Vehs {
		if v.Mine && v.Driver == "player" {
			car = v.ID
		}
	}
	if car == "" && s.Player.VInfo != nil {
		car = s.Player.VInfo.ID
	}
	if car == "" {
		return false
	}
	for _, p := range storyPeds(s, 25) {
		if p.Veh || !crook(p) {
			continue
		}
		n := npcSnapshot(p.ID)
		if n.Key == "" {
			getNPC(p.ID)
			n = npcSnapshot(p.ID)
		}
		act("jack_car", n, car, "run")
		trig := "(You're jacking " + playerName() + "'s car right now: they're stopped and you want it." + aboutNote() + " Shout at them to get out.)"
		id := p.ID
		requestSpeak(P2Urgent, "intel-hijack", trig, 0, func(ts *SpeechTurn) { npcRespondT(id, "player", trig, 1, ts) })
		emitEvent("director_story", map[string]any{"story": "hijack"}, p.ID, "player", EmitOpts{Text: n.Name + " is trying to jack " + playerName() + "'s car", Importance: 4})
		inDirNote(n.Name + " tries to jack your car")
		return true
	}
	return false
}

// inFriendVisit: a persistent friend of the player comes over to see them (a real visit, with a reason from their
// texts or their last time together).
func inFriendVisit(s *Snapshot) bool {
	ask := visitAskOn() // they text first, and come on a yes
	if ask && visitAskBusy() {
		return false
	}
	var cands []NPC
	var ws []float64
	total := 0.0
	for _, n := range personas() {
		lv := relationLevel(getRelation(n.Key, "player"))
		base := map[string]float64{"close friend": 3, "confidant": 3, "partner": 3, "lover": 3, "family": 3, "friend": 2, "acquaintance": 0.7}[lv]
		if base == 0 || isCompanionNPC(n) || n.Deceased || inUsed("fvisit|"+n.Key) || hostileToPlayer(n) || (ask && !canAskToVisit(n)) {
			continue
		}
		if n.ID != "" {
			if _, here := s.ped(n.ID); here {
				continue
			}
		}
		if time.Since(lastWithPlayer(n)) < 30*time.Minute {
			continue
		}
		w := base * pickWeight(n, s)
		if w == 0 {
			continue
		}
		cands = append(cands, n)
		ws = append(ws, w)
		total += w
	}
	if len(cands) == 0 {
		return false
	}
	n := cands[len(cands)-1]
	r := rand.Float64() * total
	for i, c := range cands {
		if r < ws[i] {
			n = c
			break
		}
		r -= ws[i]
	}
	inMarkUsed("fvisit|" + n.Key)
	about := storyAbout()
	// (2.1.31) a concrete reason (the AI picks it from what's on record), worked out before they set off
	go func() {
		reason, expect := about, ""
		if reason == "" {
			reason, expect = visitPurpose(n, playerName(), currentWorld())
		}
		if ask {
			askToVisit(n, visitAsk{Reason: reason, Expect: expect, Target: "player", TName: playerName(), Story: "friend_visit"})
			return
		}
		markBriefVisit(n.Key) // (2.1.32) a short visit: nobody becomes your companion from it
		if _, err := startVisitPrep(n, "player", false, reason, "", "", false, visitBrief(n.Key, reason, expect)); err != nil {
			inDirNote(n.Name + " couldn't come to see you (" + err.Error() + ")")
			return
		}
		storyStart("friend_visit", n.Name, n.Key, playerName(), reason, expect, false)
	}()
	return true
}

// visitBrief: the visit's reason and what to expect, on the visit and for their prompt. It goes on before the visit
// starts: their first line is made as they set off, so a reason added once the visit was under way came too late
// for it, and that line had to guess why they were there.
func visitBrief(key, reason, expect string) func(*Visit) {
	return func(v *Visit) {
		v.Reason, v.Expect = reason, expect
		setVisitIntent(key, reason, expect)
	}
}

// inCompanionVisit: someone who's a friend of one of the player's companions comes to see that companion.
func inCompanionVisit(s *Snapshot) bool {
	ask := visitAskOn() // they text the player first, and come on a yes
	if ask && visitAskBusy() {
		return false
	}
	for _, c := range s.Peds {
		if !c.Follower && !c.Guard {
			continue
		}
		cn := npcSnapshot(c.ID)
		for _, x := range personas() {
			if x.Key == cn.Key || isCompanionNPC(x) || x.Deceased || inUsed("cvisit|"+x.Key) || (ask && !canAskToVisit(x)) {
				continue
			}
			lv := relationLevel(getRelation(x.Key, cn.Key))
			if lv != "friend" && lv != "close friend" {
				continue
			}
			if x.ID != "" {
				if _, here := s.ped(x.ID); here {
					continue
				}
			}
			inMarkUsed("cvisit|" + x.Key)
			about, cid, cname := storyAbout(), c.ID, cn.Name
			go func(x NPC) { // (2.1.31) a concrete reason first
				reason, expect := about, ""
				if reason == "" {
					reason, expect = visitPurpose(x, cname, currentWorld())
				}
				if ask {
					askToVisit(x, visitAsk{Reason: reason, Expect: expect, Target: cid, TName: cname, Story: "companion_visit"})
					return
				}
				markBriefVisit(x.Key) // (2.1.32) a short visit: nobody becomes your companion from it
				if _, err := startVisitPrep(x, cid, false, reason, "", "", false, visitBrief(x.Key, reason, expect)); err != nil {
					inDirNote(x.Name + " couldn't come to see " + cname + " (" + err.Error() + ")")
					return
				}
				storyStart("companion_visit", x.Name, x.Key, cname, reason, expect, false)
			}(x)
			return true
		}
	}
	return false
}

// inTextPlayer: someone the player has the number of texts them.
func inTextPlayer(s *Snapshot) bool {
	if _, err := gmText(true); err != nil {
		return false
	}
	inDirNote("someone texted you")
	return true
}

// inGroupStir: a group chat comes alive (someone starts something, the others take it up).
func inGroupStir(s *Snapshot) bool {
	gs := groupList()
	if len(gs) == 0 {
		return false
	}
	g := gs[rand.Intn(len(gs))]
	if len(g.Members) == 0 {
		return false
	}
	gp := groupByKey(groupPrefix + g.ID)
	if gp == nil {
		return false
	}
	k := g.Members[rand.Intn(len(g.Members))]
	go func() {
		if !groupReplyU(gp, k, false, true) {
			return
		}
		last := k
		for i := 0; i < 2; i++ {
			time.Sleep(time.Duration(5000+rand.Intn(8000)) * time.Millisecond)
			o := others(gp.Members, last)
			if len(o) == 0 {
				return
			}
			last = o[rand.Intn(len(o))]
			groupReply(gp, last, false)
		}
	}()
	inDirNote("the group chat \"" + g.Name + "\" comes alive")
	return true
}

// speakWhenClose (2.1.28): someone coming after the player (or a companion) says their piece the first time they
// get within the Intel setting's distance (10 m by default), at most a minute after it's started. A line started from 27 m away was dropped ("too far: no line") and they stood there quiet.
func speakWhenClose(id, target, trig, tag string) {
	go prepArrival(id, trig, true) // (2.1.53) the line and its voice made now, on their way
	go func() {
		for i := 0; i < 120; i++ {
			time.Sleep(500 * time.Millisecond)
			s := currentWorld()
			if s == nil {
				continue
			}
			p, ok := s.ped(id)
			if !ok || p.Dead {
				return
			}
			var d float64
			if target == "player" || target == "" || target == noID {
				d = s.distToPlayer(p)
			} else if t, ok := s.ped(target); ok {
				d = pedDist(p, t)
			} else {
				return
			}
			if d <= hostileLineM() {
				tgt := target
				if tgt == "" || tgt == noID {
					tgt = "player"
				}
				// (2.1.59) the line being made ahead isn't ready yet: wait for it (up to 10 s more) rather than
				// asking again, which a fight then dropped (Damian Reyes said nothing; his line came 4 s late)
				for w := 0; w < 25 && !prepReady(id) && prepBusyNow(id); w++ {
					time.Sleep(400 * time.Millisecond)
				}
				if speakPrepped(id, tgt) { // (2.1.53) ready ahead: said the moment they're close
					return
				}
				// already fighting: the fight model says it (a dialogue line in a fight was dropped: Jen said nothing)
				if combatSkipsDialogue(id) {
					go combatReactAs(s, p, combatStateText(id)+" "+strings.Trim(trig, "()")+" Say it at them now, so they know why.", "", true)
					return
				}
				requestSpeak(P2Urgent, tag, trig, 0, func(ts *SpeechTurn) { npcRespondT(id, tgt, trig, 0, ts) })
				return
			}
		}
	}()
}

// ---- who is picked (2.1.28): per kind of person, anywhere / preferred near their home or work / only there

func intelPlugin() *Plugin { return pluginByID("intel") }

// pickCat: which pick setting applies to n.
func pickCat(n NPC) string {
	if gangRe.MatchString(n.Group) || strings.HasPrefix(strings.ToLower(n.ModelName), "g_") {
		if !friendPlus(n.Key) {
			return "pick_gang"
		}
	}
	switch relationLevel(getRelation(n.Key, "player")) {
	case "close friend", "confidant", "partner", "lover", "family":
		return "pick_close"
	case "friend":
		return "pick_friends"
	case "acquaintance", "met once":
		return "pick_acq"
	case "enemy":
		return "pick_enemies"
	}
	if hostileToPlayer(n) {
		return "pick_enemies"
	}
	return "pick_acq"
}

// pickWeight: how likely n is picked where the player is now: 0 = not at all (only near home/work, and away).
func pickWeight(n NPC, s *Snapshot) float64 {
	p := intelPlugin()
	if p == nil || s == nil {
		return 1
	}
	mode := strings.ToLower(p.str(pickCat(n)))
	near := nearHomeOrWork(n, s.Player.X, s.Player.Y, 300)
	switch {
	case strings.HasPrefix(mode, "only"):
		if near {
			return 1
		}
		return 0
	case strings.HasPrefix(mode, "prefer"):
		if near {
			return 4
		}
		return 1
	}
	return 1
}

func hostileLineM() float64 {
	if p := intelPlugin(); p != nil {
		if v := p.num("hostile_line_m"); v >= 3 {
			return v
		}
	}
	return 10
}

var hostileMemRe = regexp.MustCompile(`(?i)\b(hit|punch|punched|beat|beaten|attack|attacked|shot|shoot|stab|robbed|rob|stole|threaten|threatened|pointed a gun|knocked|kicked|slapped|insulted|humiliated|cheated|betrayed|screwed me|owes me|ripped me off|hurt me|ran me over|killed)\b`)

// grudgeReason (2.1.28): why someone would come after the player, from the nemesis record or a memory of the
// player doing something to them; "" when nothing real happened (they just don't like the player much).
func grudgeReason(n NPC) string {
	nemMu.Lock()
	nemLoadLocked()
	nm := nemData.Nemeses[n.Key]
	var reason string
	if nm != nil && len(nm.Reasons) > 0 {
		reason = nemesisReason(nm)
	}
	nemMu.Unlock()
	if reason != "" {
		return reason
	}
	first := strings.ToLower(strings.Fields(playerName() + " x")[0])
	for _, m := range recallMemories(n.Key, playerName()+" hit attacked robbed threatened", 6) {
		low := strings.ToLower(m.Content)
		if strings.Contains(low, first) && hostileMemRe.MatchString(m.Content) && !strings.HasPrefix(m.Content, "I thought:") {
			return "of this (what you remember): " + truncate(m.Content, 200)
		}
	}
	return ""
}

// companionsLearnWhy (2.1.49): the moment an IntelEngine attack starts (an ambush, a hostile visitor, off-duty
// cops, a hitman), every companion near you remembers why it's happening, from the record that started it. You
// might not have heard the attacker's line; they know what it's about anyway.
func companionsLearnWhy(attacker, target, why string) {
	why = strings.TrimSpace(why)
	if i := strings.Index(why, " What it's about (the player's brief"); i >= 0 {
		why = strings.TrimSpace(why[:i])
	}
	if why == "" {
		return
	}
	s := currentWorld()
	if s == nil {
		return
	}
	tn := target
	if tn == "" || tn == "player" {
		tn = playerName()
	}
	why = strings.TrimSuffix(why, ".")
	for _, p := range s.Peds {
		if !(p.Follower || p.Guard) || p.Dead || s.distToPlayer(p) > 80 {
			continue
		}
		n := npcSnapshot(p.ID)
		if n.Key == "" {
			continue
		}
		addMemory(p.ID, attacker+" came after "+tn+", and why: "+why+".")
	}
}

// atPlace (2.1.95): "at <where>", without doubling an "at" the place already starts with ("at at Drug spot").
func atPlace(where string) string {
	w := strings.TrimSpace(where)
	if lw := strings.ToLower(w); strings.HasPrefix(lw, "at ") || strings.HasPrefix(lw, "in ") || strings.HasPrefix(lw, "near ") || strings.HasPrefix(lw, "on ") {
		return w
	}
	return "at " + w
}

// isNemesis (2.2.61): someone who holds enough against the player to come after them (the same bar as the stories).
func isNemesis(key string) bool {
	nemMu.Lock()
	defer nemMu.Unlock()
	nemLoadLocked()
	nm, ok := nemData.Nemeses[key]
	return ok && nm.Score >= 12
}

// nemesisGotPlayer (2.4.5): the player went down (wasted) and a nemesis, or someone who came with one, was among
// those fighting them: they got their revenge. That nemesis comes off the record, and so does every other nemesis
// who was there in the fight with them.
func nemesisGotPlayer(prev *Snapshot) {
	if prev == nil {
		return
	}
	nemMu.Lock()
	nemLoadLocked()
	isNem := map[string]bool{}
	for k := range nemData.Nemeses {
		isNem[k] = true
	}
	nemMu.Unlock()
	if len(isNem) == 0 {
		return
	}
	// who came with whom: a hostile visitor's crew belong to them
	crewOf := map[string]string{}
	visitMu.Lock()
	for _, v := range visits {
		if !v.Hostile || !isNem[v.Key] {
			continue
		}
		for _, id := range v.CrewIDs {
			crewOf[id] = v.Key
		}
		if v.Ent != "" {
			crewOf[v.Ent] = v.Key
		}
	}
	visitMu.Unlock()
	responsible, there := map[string]bool{}, map[string]bool{}
	for _, q := range prev.Peds {
		if q.Dead || !q.Human || q.Follower || q.Guard || prev.distToPlayer(q) > 80 {
			continue
		}
		k := npcKeyFor(q.ID)
		fighting := (q.Combat || q.Shoot) && (q.Tgt == "player" || isCompanionID(q.Tgt))
		if isNem[k] {
			there[k] = true
			if fighting {
				responsible[k] = true
			}
		}
		if lead := crewOf[q.ID]; lead != "" && fighting {
			responsible[lead] = true
		}
	}
	if len(responsible) == 0 {
		return
	}
	var keys []string
	for k := range there {
		keys = append(keys, k)
	}
	for k := range responsible {
		if !there[k] {
			keys = append(keys, k)
		}
	}
	n := nemRemove("keys", keys, false)
	for _, k := range keys {
		addMemory(k, "You got even with "+playerName()+": they went down. As far as you're concerned, the score is settled.")
	}
	docWrite("nemesis", fmt.Sprintf("%s went down in a fight with a nemesis (or their people): %d off the nemesis record (score settled)", playerName(), n))
}

// nemesisChancePct (2.5.5): how often something done to someone starts a grudge (0-100; default 50).
func nemesisChancePct() int {
	v := C().NemesisChancePct
	if v < 0 {
		return 0
	}
	return min(v, 100)
}
