package main

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// memWorld: a world where everyone given has talked before (so memories apply to them), memory summaries on.
func memWorld(t *testing.T, peds ...Ped) *Snapshot {
	t.Helper()
	old := C()
	t.Cleanup(func() { updateConfig(func(c *Config) { *c = old }) })
	updateConfig(func(c *Config) {
		c.MemorySummaries = true
		c.HearingRadius = 30
		c.MemPersistImportance = 0
		c.MemDiaryImportance = 0
	})
	s := rcptWorld(t, peds...)
	for _, p := range peds {
		withNPC(p.ID, func(n *NPC) { n.History = append(n.History, Line{Speaker: "x", Text: "y"}) })
	}
	t.Cleanup(func() {
		memMu.Lock()
		for _, p := range peds {
			delete(pending, memKey(p.ID))
		}
		memMu.Unlock()
	})
	return s
}

func pendingOf(id string) []Observation {
	memMu.Lock()
	defer memMu.Unlock()
	return append([]Observation(nil), pending[memKey(id)]...)
}

func filterStats() memFilterStats {
	mfMu.Lock()
	defer mfMu.Unlock()
	return mfStats
}

var evSeq int64 = 900000

func ev(typ, from, to, line string) Event {
	e := Event{ID: atomic.AddInt64(&evSeq, 1), Time: time.Now(), Type: typ, Originator: from, Target: to, Text: "x: " + line}
	if line != "" {
		e.Data = map[string]any{"dialogue": line}
	}
	return e
}

// the importance of single lines: greetings, thanks and acknowledgements are nothing; facts that matter aren't
// lost for being said casually
func TestLineImportance(t *testing.T) {
	zero := []string{"hello", "Hey.", "hey man", "HELLO", "Good morning!", "thanks", "Thank you so much!", "ok cool", "yeah", "bye, see you later", "what's up bro", "hi there"}
	for _, l := range zero {
		if i, why := lineImportance(l); i != 0 {
			t.Errorf("%q: %d (%s), want 0", l, i, why)
		}
	}
	low := []string{"nice weather today", "it's hot as hell out here", "where you headed?", "move, you're in the way"}
	for _, l := range low {
		if i, _ := lineImportance(l); i < 1 || i > 2 {
			t.Errorf("%q: %d, want short-term only (1-2)", l, i)
		}
	}
	high := map[string]int{"hey, my name's Carla by the way": 6, "remember this: the code is 4417": 9, "I'll kill you if you come back": 6,
		"I promise I'll pay you back Friday": 5, "here, $200 for your trouble": 5, "my brother got shot last year": 5, "I love you": 6, "you're hired": 5}
	for l, want := range high {
		if i, why := lineImportance(l); i < want {
			t.Errorf("%q: %d (%s), want at least %d", l, i, why, want)
		}
	}
}

// 1 + 3: one greeting to someone with ten people around: no memory, no witness memory, nothing queued
func TestGreetingMakesNoMemory(t *testing.T) {
	target := pid('g')
	peds := []Ped{{ID: target, Human: true, HP: 200, X: 1}}
	for i := 0; i < 10; i++ {
		peds = append(peds, Ped{ID: fmt.Sprintf("%032d", 7700+i), Human: true, HP: 200, X: float64(2 + i)})
	}
	memWorld(t, peds...)
	before := filterStats()
	for _, l := range []string{"hello", "HELLO"} {
		memoryObserve(ev("dialogue_player", "player", target, l))
	}
	memoryObserve(ev("dialogue", target, "player", "Hey."))
	memoryObserve(ev("player_said", "player", target, ""))
	for _, p := range peds {
		if o := pendingOf(p.ID); len(o) > 0 {
			t.Fatalf("%s has %d observations queued for a greeting: %+v", p.ID, len(o), o)
		}
	}
	if after := filterStats(); after.Rejected-before.Rejected != 4 {
		t.Fatalf("rejected %d, want 4", after.Rejected-before.Rejected)
	}
}

// 4 + 10: casual talk with a companion, and a long idle stretch of routine events: nothing accumulates
func TestCasualTalkAndIdleNoQueue(t *testing.T) {
	comp, other := pid('k'), pid('o')
	memWorld(t, Ped{ID: comp, Human: true, HP: 200, X: 1, Follower: true}, Ped{ID: other, Human: true, HP: 200, X: 4})
	withNPC(comp, func(n *NPC) { n.Following = true })
	for _, l := range []string{"hot out today huh", "yeah, brutal", "you hungry?", "nah I'm good", "alright"} {
		memoryObserve(ev("dialogue_player", "player", comp, l))
		memoryObserve(ev("dialogue", comp, "player", l))
	}
	for i := 0; i < 200; i++ {
		for _, ty := range []string{"standing_close", "npc_schedule_changed", "npc_arrived", "mood_change", "weather_change", "locomotion_started", "world_horn", "package_apply"} {
			memoryObserve(Event{ID: atomic.AddInt64(&evSeq, 1), Time: time.Now(), Type: ty, Originator: other, Text: "routine"})
		}
	}
	if o := pendingOf(comp); len(o) > 0 {
		t.Fatalf("companion small talk / idle queued %d observations: %+v", len(o), o[0])
	}
	if o := pendingOf(other); len(o) > 0 {
		t.Fatalf("routine events queued %d observations", len(o))
	}
}

// 5 + 11: a completed favour / quest is a memory for the one it happened to (memory writer), and a witness of a
// shooting gets the plain record of it, without a memory call
func TestSignificantEventsStillRemembered(t *testing.T) {
	giver, witness := pid('q'), pid('w')
	memWorld(t, Ped{ID: giver, Human: true, HP: 200, X: 1}, Ped{ID: witness, Human: true, HP: 200, X: 5})
	e := Event{ID: atomic.AddInt64(&evSeq, 1), Time: time.Now(), Type: "quest_completed", Originator: "player", Target: giver, Text: "Jason finished the job for them"}
	memoryObserve(e)
	o := pendingOf(giver)
	if len(o) != 1 || o[0].Importance < 8 || o[0].Role != "participant" {
		t.Fatalf("quest outcome: %+v", o)
	}
	if v, _ := segmentVerdict(o); v != "memory" {
		t.Fatalf("a quest outcome goes to the memory writer, got %s", v)
	}
	// witness side (quest_completed isn't violence: 8-2 = 6, still a memory, as a plain record)
	w := pendingOf(witness)
	if len(w) != 1 || w[0].Role != "witness" {
		t.Fatalf("witness: %+v", w)
	}
	if v, _ := segmentVerdict(w); v != "plain" {
		t.Fatalf("a witness gets the plain record, got %s", v)
	}
	before := memoryCount(witness)
	calls := filterStats().CallsAvoided
	keepPlainRecord(Segment{Actor: memKey(witness), Obs: w})
	if memoryCount(witness) != before+1 || filterStats().CallsAvoided != calls+1 {
		t.Fatal("the witness's plain record wasn't kept (or a call wasn't counted as avoided)")
	}
	// the same event again: no second memory of it
	keepPlainRecord(Segment{Actor: memKey(witness), Obs: w})
	if memoryCount(witness) != before+1 {
		t.Fatal("the same event made two memories")
	}
}

// 6: a gift: ownership kept (the player gave, they received), a memory for them, a diary note for someone who saw
func TestGiftOwnershipAndTiers(t *testing.T) {
	rec, bystander := pid('r'), pid('b')
	memWorld(t, Ped{ID: rec, Human: true, HP: 200, X: 1}, Ped{ID: bystander, Human: true, HP: 200, X: 6})
	e := Event{ID: atomic.AddInt64(&evSeq, 1), Time: time.Now(), Type: "item_given", Originator: "player", Target: rec, Text: "Jason gave them a gold watch"}
	memoryObserve(e)
	o := pendingOf(rec)
	if len(o) != 1 || o[0].Fact == nil || o[0].Fact.Initiator != "player" || o[0].Fact.Recipient != rec || !strings.Contains(o[0].Text, "[this was done to you]") {
		t.Fatalf("gift roles: %+v", o)
	}
	if v, _ := segmentVerdict(o); v != "memory" {
		t.Fatalf("a gift is a memory, got %s", v)
	}
	b := pendingOf(bystander)
	if len(b) != 1 || b[0].Importance != 4 {
		t.Fatalf("bystander: %+v", b)
	}
	if v, _ := segmentVerdict(b); v != "diary" {
		t.Fatalf("seeing someone else's gift is a diary note, got %s", v)
	}
	keepAsDiaryNotes(Segment{Actor: memKey(bystander), Obs: b})
	if len(diaryNotesOf(memKey(bystander))) != 1 {
		t.Fatal("no diary note kept")
	}
	clearDiaryNotes(memKey(bystander), time.Now())
}

// overheard small talk makes nothing; an overheard threat is a diary note, not a memory call
func TestOverheardTiers(t *testing.T) {
	a, b, ear := pid('A'), pid('B'), pid('E')
	memWorld(t, Ped{ID: a, Human: true, HP: 200, X: 1}, Ped{ID: b, Human: true, HP: 200, X: 2}, Ped{ID: ear, Human: true, HP: 200, X: 4})
	memoryObserve(ev("dialogue_npc", a, b, "you see the game last night?"))
	if len(pendingOf(ear)) != 0 || len(pendingOf(a)) != 0 {
		t.Fatal("overheard small talk was queued")
	}
	memoryObserve(ev("dialogue_npc", a, b, "I'll kill you if you talk to the cops"))
	if o := pendingOf(b); len(o) != 1 || o[0].Importance != 6 {
		t.Fatalf("the threatened one: %+v", o)
	}
	if o := pendingOf(ear); len(o) != 1 || o[0].Importance != 3 || o[0].Role != "overheard" {
		t.Fatalf("overheard threat: %+v", o)
	}
}

// 7 + 8: background calls wait while a reply to the player is being made (bounded), and go at once otherwise
func TestBackgroundWaitsForPlayerReply(t *testing.T) {
	t0 := time.Now()
	waitPlayerFirst(2 * time.Second)
	if time.Since(t0) > 100*time.Millisecond {
		t.Fatal("waited with no reply pending")
	}
	p0Active.Add(1)
	go func() { time.Sleep(400 * time.Millisecond); p0Active.Add(-1) }()
	t0 = time.Now()
	waitPlayerFirst(5 * time.Second)
	if d := time.Since(t0); d < 350*time.Millisecond || d > 2*time.Second {
		t.Fatalf("waited %v (the reply took 400 ms)", d)
	}
	p0Active.Add(1)
	t0 = time.Now()
	waitPlayerFirst(300 * time.Millisecond)
	p0Active.Add(-1)
	if d := time.Since(t0); d > time.Second {
		t.Fatalf("the wait isn't bounded: %v", d)
	}
}

// 9: the player's line runs at once even with other lines queued
func TestPlayerLineNotQueued(t *testing.T) {
	done := make(chan struct{})
	requestSpeak(P0Player, "", "hello", 0, func(t *SpeechTurn) { close(done) })
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("the player's line waited")
	}
}

// 12: a bio, once written, isn't rewritten after ordinary talk
func TestBioStableAfterTalk(t *testing.T) {
	id := pid('Z')
	memWorld(t, Ped{ID: id, Human: true, HP: 200, X: 1})
	withNPC(id, func(n *NPC) { n.Bio = &Bio{Summary: "foundational"} })
	for i := 0; i < 5; i++ {
		memoryObserve(ev("dialogue_player", "player", id, "hey"))
		ensureBio(id)
	}
	bioMu.Lock()
	p := bioPending[npcSnapshot(id).Key]
	bioMu.Unlock()
	if p || npcSnapshot(id).Bio.Summary != "foundational" {
		t.Fatal("the bio was queued for a rewrite")
	}
}

// the regression itself: the RequestAssistance check (2.2.39) built the whole list of contacts from a copy of
// every NPC, for each contact, for every rule of every action; with a big save one reply took minutes
func TestEligibleActionsFastWithBigSave(t *testing.T) {
	cfgMu.Lock()
	old := cfg
	c := *cfg
	c.QuestsEnabled, c.QuestIntel, c.QuestInPerson = true, true, true
	cfg = &c
	cfgMu.Unlock()
	keys := []string{}
	t.Cleanup(func() {
		cfgMu.Lock()
		cfg = old
		cfgMu.Unlock()
		npcMu.Lock()
		for _, k := range keys {
			delete(npcs, k)
		}
		npcMu.Unlock()
	})
	me := Ped{ID: pid('S'), Human: true, HP: 200, X: 2}
	rcptWorld(t, me)
	withNPC(me.ID, func(n *NPC) { n.VNID = "vn-9001" })
	setContact(me.ID)
	hist := make([]Line, 60)
	for i := range hist {
		hist[i] = Line{Speaker: "x", Text: strings.Repeat("words ", 20)}
	}
	for i := 0; i < 1500; i++ {
		id := fmt.Sprintf("big%029d", i)
		keys = append(keys, id)
		npcMu.Lock()
		npcs[id] = &NPC{Name: fmt.Sprintf("P%d", i), Key: id, VNID: fmt.Sprintf("vn-%05d", 20000+i), History: append([]Line(nil), hist...), Memories: make([]string, 40)}
		npcMu.Unlock()
		if i%25 == 0 {
			setContact(id)
		}
	}
	t0 := time.Now()
	eligibleFor(me.ID)
	if d := time.Since(t0); d > 2*time.Second {
		t.Fatalf("actions for one person took %v with a big save (2.2.39: ~13 s here, minutes in game)", d)
	}
	n, ok := personaByKey(keys[100])
	if !ok || n.Key != keys[100] {
		t.Fatal("personaByKey")
	}
	found := false
	for _, g := range intelGivers() {
		if g.Key == keys[100] {
			found = true
		}
	}
	if found != isIntelGiver(n) || !found {
		t.Fatalf("isIntelGiver disagrees with intelGivers (%v)", found)
	}
}

// a reply that can't come for a reason that won't pass isn't retried; it's recorded with the reason
func TestPlayerReplyTracked(t *testing.T) {
	rcptWorld(t)
	before := len(prRing)
	runPlayerReply(pid('N'), "Jason says to you: \"hello\"", "hello", &SpeechTurn{Mode: "player"})
	prMu.Lock()
	defer prMu.Unlock()
	if len(prRing) == before && len(prRing) < 60 {
		t.Fatal("not tracked")
	}
	r := prRing[len(prRing)-1]
	if r.Status != "cancelled" || r.Reason != "not there" || r.Attempts != 1 {
		t.Fatalf("%+v", *r)
	}
	if !prRetryable("an AI error") || prRetryable("chose to say nothing") {
		t.Fatal("retry rules")
	}
}
