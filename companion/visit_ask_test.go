package main

import (
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// askLLM: a model that answers by what it's asked: the request, the judge, the reply, a first line.
type askLLM struct {
	mu                   sync.Mutex
	ask, verdict, reply  string
	judged               int
	replyPrompt, arrival string
}

func (a *askLLM) set(f func()) { a.mu.Lock(); f(); a.mu.Unlock() }

func (a *askLLM) start(t *testing.T) {
	t.Helper()
	visitModel(t, func(p string) string {
		a.mu.Lock()
		defer a.mu.Unlock()
		switch {
		case strings.Contains(p, "Did ") && strings.Contains(p, "agree to the visit?"):
			a.judged++
			return a.verdict
		case strings.Contains(p, "You haven't left: you only go if"):
			return a.ask
		case strings.Contains(p, "You just walked up to"):
			a.arrival = p
			return "hey there"
		case strings.Contains(p, "[VISIT REQUEST]"):
			a.replyPrompt = p
			return a.reply
		}
		return "ok"
	})
}

// askNPC: a friend with the player's number, 60 m off in the loaded world, and nothing asked yet.
func askNPC(t *testing.T) NPC {
	t.Helper()
	n := visitFriend(t)
	t.Cleanup(func() {
		visitAskMu.Lock()
		delete(visitAsks, n.Key)
		visitAskMu.Unlock()
	})
	return n
}

func standingAsk(n NPC, ago time.Duration) visitAsk {
	a := visitAsk{Reason: "return your jacket", Expect: "a short chat", Target: "player", TName: playerName(), Story: "friend_visit", At: time.Now().Add(-ago)}
	visitAskMu.Lock()
	visitAsks[n.Key] = a
	visitAskMu.Unlock()
	phoneMu.Lock()
	phoneData.Threads[n.Key] = []PhoneMsg{{From: "npc", Text: "can I come by and give you your jacket?", Source: "visit_ask", Time: a.At}}
	phoneMu.Unlock()
	return a
}

func says(n NPC, from, source, text string) {
	phoneMu.Lock()
	phoneData.Threads[n.Key] = append(phoneData.Threads[n.Key], PhoneMsg{From: from, Source: source, Text: text, Time: time.Now()})
	phoneMu.Unlock()
}

func TestVisitAskTextsFirstAndNobodyComes(t *testing.T) {
	m := &askLLM{ask: "hey, can I come by and give you your jacket back?"}
	m.start(t)
	n := askNPC(t)
	askToVisit(n, visitAsk{Reason: "return your jacket", Target: "player", TName: playerName(), Story: "friend_visit"})
	th := thread(n.Key)
	if len(th) != 1 || th[0].From != "npc" || th[0].Source != "visit_ask" || !strings.Contains(th[0].Text, "jacket") {
		t.Fatalf("the request: %+v", th)
	}
	if visitOf(n.Key) != nil {
		t.Fatal("set off without a yes")
	}
	if _, ok := visitAskOf(n.Key); !ok {
		t.Fatal("no request standing")
	}
	// while it stands, and once it's ignored: no second text
	askToVisit(n, visitAsk{Reason: "again", Target: "player", TName: playerName()})
	visitAskMu.Lock()
	a := visitAsks[n.Key]
	a.At = time.Now().Add(-visitAskLife - time.Minute)
	visitAsks[n.Key] = a
	visitAskMu.Unlock()
	if _, ok := visitAskOf(n.Key); ok {
		t.Fatal("still standing after its time")
	}
	askToVisit(n, visitAsk{Reason: "again", Target: "player", TName: playerName()})
	if len(thread(n.Key)) != 1 || visitOf(n.Key) != nil {
		t.Fatalf("ignored, and asked again or came: %+v", thread(n.Key))
	}
}

// A request that claims they're coming already, asks two things, or never arrives becomes the plain one.
func TestVisitAskCannedWhenTheTextIsWrong(t *testing.T) {
	m := &askLLM{}
	m.start(t)
	n := askNPC(t)
	a := visitAsk{Reason: "return your jacket", Target: "player", TName: playerName()}
	for _, bad := range []string{"omw, be there in 5?", "you busy? can I come over?", "I'm coming over.", ""} {
		m.set(func() { m.ask = bad })
		got := visitAskText(n, a)
		if got == bad || strings.Count(got, "?") != 1 {
			t.Errorf("%q became %q", bad, got)
		}
	}
}

func TestVisitAskOnlyPeopleWithTheNumber(t *testing.T) {
	n := askNPC(t)
	if !canAskToVisit(n) {
		t.Fatal("a friend with the number can ask")
	}
	rk, _, _ := pairKey(n.Key, "player")
	relMu.Lock()
	rels[rk].Contact = false
	relMu.Unlock()
	if canAskToVisit(n) {
		t.Fatal("no number: can't text, so doesn't come")
	}
	relMu.Lock()
	rels[rk].Contact = true
	relMu.Unlock()
	says(n, "npc", "gamemaster", "you there?")
	if canAskToVisit(n) {
		t.Fatal("left unanswered: doesn't ask")
	}
}

func TestVisitAskPlainAnswers(t *testing.T) {
	for s, want := range map[string]string{
		"yes": askYes, "Yeah sure": askYes, "ok come over": askYes, "sim": askYes, "pode vir": askYes, "bet, pull up": askYes, "sí, dale": askYes,
		"no": askNo, "nah man": askNo, "not now": askNo, "don't come": askNo, "não": askNo, "agora não": askNo, "no, sorry": askNo,
		"no problem, come": "", "yeah but not today": "", "why?": "", "who is this": "", "come tomorrow": "", "": "", "ok no": "", "yes?? why": "",
	} {
		if got := plainVisitAnswer(s); got != want {
			t.Errorf("%q: %q, want %q", s, got, want)
		}
	}
}

func TestVisitAskYesSendsThemOnce(t *testing.T) {
	m := &askLLM{}
	m.start(t)
	n := askNPC(t)
	standingAsk(n, time.Minute)
	says(n, "player", "phone", "yeah come over")
	var wg sync.WaitGroup
	notes, done := make([]string, 4), make([]bool, 4)
	for i := range notes {
		wg.Add(1)
		go func() { defer wg.Done(); notes[i], done[i] = visitAskAnswered(n) }()
	}
	wg.Wait()
	yes := 0
	for i := range notes {
		if done[i] {
			yes++
			if !strings.Contains(notes[i], "setting off now") {
				t.Errorf("note: %q", notes[i])
			}
		}
	}
	v := visitOf(n.Key)
	if yes != 1 || v == nil {
		t.Fatalf("%d starts, visit %+v", yes, v)
	}
	if !v.Asked || v.Reason != "return your jacket" || v.Hostile || v.Target != "player" {
		t.Fatalf("visit: %+v", v)
	}
	if _, ok := visitAskOf(n.Key); ok {
		t.Fatal("the request is over")
	}
	// the first line, made as they set off, knows why they came and who texted whom
	var got string
	for i := 0; i < 200 && got == ""; i++ {
		time.Sleep(20 * time.Millisecond)
		m.set(func() { got = m.arrival })
	}
	for _, want := range []string{"return your jacket", "You texted to ask if you could come", "they didn't text you first"} {
		if !strings.Contains(got, want) {
			t.Errorf("first line's prompt lacks %q", want)
		}
	}
	if strings.Contains(got, "nobody called or invited you") {
		t.Error("first line's prompt says nobody agreed to it")
	}
	if w := visitWhyWords(v); !strings.Contains(w, "said yes") || !strings.Contains(w, "return your jacket") {
		t.Errorf("why: %q", w)
	}
}

func TestVisitAskNoAndUnclearKeepThemAway(t *testing.T) {
	m := &askLLM{verdict: askUnclear}
	m.start(t)
	n := askNPC(t)
	act := func(said string) string {
		return runPhoneAction(n, "VisitPlayer", map[string]string{"time": "now", "_player": said, "_reply": "omw"})
	}
	standingAsk(n, time.Minute)
	says(n, "player", "phone", "what jacket lol")
	if note, done := visitAskAnswered(n); done || !strings.Contains(note, "haven't said yes or no") {
		t.Fatalf("unclear: %v %q", done, note)
	}
	if got := act("what jacket lol"); got != "" || visitOf(n.Key) != nil {
		t.Fatalf("the model sent them without a yes: %q", got)
	}
	m.set(func() { m.verdict = "" }) // the AI is away: still nobody comes
	if visitAskAnswered(n); visitOf(n.Key) != nil {
		t.Fatal("came without an answer")
	}
	says(n, "player", "phone", "no")
	if note, _ := visitAskAnswered(n); !strings.Contains(note, "They said no") {
		t.Fatalf("no: %q", note)
	}
	if got := act("no"); got != "" || visitOf(n.Key) != nil {
		t.Fatalf("came after a no: %q", got)
	}
	// changed their mind, in so many words: an ordinary plan again
	m.set(func() { m.verdict = askYes })
	time.Sleep(40 * time.Millisecond) // Windows' clock moves in steps
	says(n, "player", "phone", "actually you can come through now")
	if got := act("actually you can come through now"); got == "" {
		t.Fatal("asked over after all, and held back")
	}
}

func TestVisitAskLaterIsAnOrdinaryPlan(t *testing.T) {
	m := &askLLM{verdict: askLater}
	m.start(t)
	n := askNPC(t)
	standingAsk(n, time.Minute)
	says(n, "player", "phone", "tomorrow at noon works")
	note, done := visitAskAnswered(n)
	if done || !strings.Contains(note, "another time or place") || visitOf(n.Key) != nil {
		t.Fatalf("later: %v %q", done, note)
	}
	runPhoneAction(n, "VisitPlayer", map[string]string{"time": "tomorrow at noon", "_player": "tomorrow at noon works", "_reply": "cool, see you then"})
	p := pendingMeeting(n.Key)
	if p == nil || p.State != "scheduled" || visitOf(n.Key) != nil {
		t.Fatalf("plan: %+v", p)
	}
	setMeeting(p, "cancelled", "test")
}

// "yeah" to something else they wrote since isn't a yes to the visit: the AI reads it in its place.
func TestVisitAskYeahToAnotherQuestion(t *testing.T) {
	m := &askLLM{verdict: askUnclear}
	m.start(t)
	n := askNPC(t)
	a := standingAsk(n, time.Minute)
	says(n, "player", "phone", "which jacket")
	says(n, "npc", "reply", "the blue one, you still want it?")
	says(n, "player", "phone", "yeah")
	if got := judgeVisitAnswer(n, a, a.At); got != askUnclear || m.judged != 1 {
		t.Fatalf("%q after %d", got, m.judged)
	}
}

// The whole way, from the player's text to the reply: one trip, though the reply carries its own action.
func TestVisitAskThroughTheTextReply(t *testing.T) {
	m := &askLLM{reply: "bet, on my way\nACTION: VisitPlayer PARAMS: {\"time\":\"tomorrow at noon\"}"}
	m.start(t)
	n := askNPC(t)
	standingAsk(n, time.Minute)
	says(n, "player", "phone", "sure")
	npcAnswersText(n.Key)
	if m.replyPrompt == "" || !strings.Contains(m.replyPrompt, "you're setting off now") {
		t.Fatal("the reply's prompt doesn't know about the yes")
	}
	if visitOf(n.Key) == nil || pendingMeeting(n.Key) != nil {
		t.Fatalf("visit %+v, meeting %+v", visitOf(n.Key), pendingMeeting(n.Key))
	}
	if th := thread(n.Key); th[len(th)-1].From != "npc" {
		t.Fatal("no reply")
	}
}

// Not theirs to hold: no request, a group's plan, a plan nobody's text asked for, another action.
func TestVisitAskHoldsNothingElse(t *testing.T) {
	n := askNPC(t)
	p := map[string]string{"_player": "lol"}
	if visitAskHolds(n, "VisitPlayer", p) {
		t.Error("held without a request")
	}
	standingAsk(n, 0)
	for _, c := range []struct {
		act string
		p   map[string]string
	}{{"VisitPlayer", map[string]string{"_player": "x", "_group": "g"}}, {"MeetPlayer", map[string]string{"_reply": "x"}}, {"PlanHangout", p}} {
		if visitAskHolds(n, c.act, c.p) {
			t.Errorf("held %s %v", c.act, c.p)
		}
	}
	if !visitAskHolds(n, "VisitPlayer", p) || !visitAskHolds(n, "PickUpPlayer", p) {
		t.Error("let them come without a yes")
	}
}

func TestVisitAskSettingDefaultsOn(t *testing.T) {
	if !visitAskOn() {
		t.Fatal("off by default")
	}
}

// directorNPC: a friend the Director can pick, out of the loaded world, with nothing else going on by phone.
func directorNPC(t *testing.T, on bool, peds ...Ped) NPC {
	t.Helper()
	n := askNPC(t)
	withNPC(n.Key, func(x *NPC) { x.VNID = "ask_" + n.Key })
	n, _ = personaByKey(n.Key)
	setWorld(snap(peds...))
	worldMu.Lock()
	connected, lastSnapAt, lastGTMove = true, time.Now().Add(time.Hour), time.Now().Add(time.Hour)
	worldMu.Unlock()
	phoneMu.Lock()
	threads := phoneData.Threads
	phoneData.Threads = map[string][]PhoneMsg{}
	phoneMu.Unlock()
	visitAskMu.Lock()
	asks := visitAsks
	visitAsks = map[string]visitAsk{}
	visitAskMu.Unlock()
	npcMu.Lock() // nobody else to pick
	others := map[string]*NPC{}
	for k, x := range npcs {
		if k != n.Key && x.VNID != "" {
			others[k] = x
			delete(npcs, k)
		}
	}
	npcMu.Unlock()
	cfgMu.Lock()
	old := cfg
	c := *cfg
	c.Plugins = maps.Clone(cfg.Plugins)
	if c.Plugins == nil {
		c.Plugins = map[string]PluginState{}
	}
	st := c.Plugins["intel"]
	st.Settings = maps.Clone(st.Settings)
	if st.Settings == nil {
		st.Settings = map[string]any{}
	}
	st.Settings["visit_ask_first"] = on
	c.Plugins["intel"] = st
	cfg = &c
	cfgMu.Unlock()
	t.Cleanup(func() {
		cfgMu.Lock()
		cfg = old
		cfgMu.Unlock()
		npcMu.Lock()
		maps.Copy(npcs, others)
		npcMu.Unlock()
		visitAskMu.Lock()
		visitAsks = asks
		visitAskMu.Unlock()
		phoneMu.Lock()
		phoneData.Threads = threads
		phoneMu.Unlock()
	})
	return n
}

func waitAsk(key string) (a visitAsk, ok bool) {
	for i := 0; i < 100; i++ {
		if a, ok = visitAskOf(key); ok && len(thread(key)) > 0 {
			return a, true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return a, false
}

func TestVisitAskDirectorFriendTexts(t *testing.T) {
	m := &askLLM{ask: "hey, can I come by for a bit?"}
	m.start(t)
	n := directorNPC(t, true)
	if !inFriendVisit(currentWorld()) {
		t.Fatal("nobody picked")
	}
	a, ok := waitAsk(n.Key)
	if !ok || a.Target != "player" || a.Story != "friend_visit" || visitOf(n.Key) != nil {
		t.Fatalf("asked %v %+v, visit %+v", ok, a, visitOf(n.Key))
	}
	if inFriendVisit(currentWorld()) {
		t.Fatal("somebody else while one request is out")
	}
}

func TestVisitAskDirectorNobodyWithoutTheNumber(t *testing.T) {
	n := directorNPC(t, true)
	rk, _, _ := pairKey(n.Key, "player")
	relMu.Lock()
	rels[rk].Contact = false
	relMu.Unlock()
	if inFriendVisit(currentWorld()) {
		t.Fatal("came without a way to ask")
	}
}

func TestVisitAskOffIsAsBefore(t *testing.T) {
	m := &askLLM{ask: "hey, can I come by for a bit?"}
	m.start(t)
	n := directorNPC(t, false)
	rk, _, _ := pairKey(n.Key, "player")
	relMu.Lock()
	rels[rk].Contact = false // the number didn't matter
	relMu.Unlock()
	if !inFriendVisit(currentWorld()) {
		t.Fatal("nobody picked")
	}
	// they set off as before. The visit and its story are waited for here and the story taken back off the record:
	// the test used to end before they started, and both turned up in whatever test was running by then
	story := func() bool {
		storyMu.Lock()
		defer storyMu.Unlock()
		return slices.ContainsFunc(storyLog, func(r *StoryRec) bool { return r.WhoKey == n.Key })
	}
	t.Cleanup(func() {
		storyMu.Lock()
		storyLog = slices.DeleteFunc(storyLog, func(r *StoryRec) bool { return r.WhoKey == n.Key })
		storyMu.Unlock()
	})
	for i := 0; i < 500 && !story(); i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if visitOf(n.Key) == nil || !story() {
		t.Fatalf("no visit with the setting off: visit %+v, story %v", visitOf(n.Key), story())
	}
	if _, ok := visitAskOf(n.Key); ok {
		t.Fatal("asked with the setting off")
	}
}

func TestVisitAskDirectorCompanionsFriendTexts(t *testing.T) {
	m := &askLLM{ask: "hey, can I come by and see them for a bit?"}
	m.start(t)
	comp := Ped{ID: pid('e'), Human: true, HP: 200, X: 2, Follower: true}
	n := directorNPC(t, true, comp)
	observeNPCs(currentWorld())
	cn := npcSnapshot(comp.ID)
	rk, a, b := pairKey(n.Key, cn.Key)
	relMu.Lock()
	rels[rk] = &Relation{A: a, B: b, Familiarity: 100, Affinity: 40}
	relMu.Unlock()
	t.Cleanup(func() {
		relMu.Lock()
		delete(rels, rk)
		relMu.Unlock()
		npcMu.Lock()
		delete(npcs, cn.Key)
		delete(byEntity, comp.ID)
		npcMu.Unlock()
	})
	if !inCompanionVisit(currentWorld()) {
		t.Fatal("nobody picked")
	}
	if q, ok := waitAsk(n.Key); !ok || q.Target != comp.ID || q.Story != "companion_visit" || visitOf(n.Key) != nil {
		t.Fatalf("asked %v %+v, visit %+v", ok, q, visitOf(n.Key))
	}
}

// A yes that comes after the player took them at gunpoint: they can't set off.
func TestVisitAskYesWhileHeld(t *testing.T) {
	n := askNPC(t)
	withNPC(n.Key, func(x *NPC) { x.Captive = true })
	if err := startAskedVisit(n, standingAsk(n, time.Minute)); err == nil || visitOf(n.Key) != nil {
		t.Fatalf("someone held at gunpoint set off on a visit (err %v)", err)
	}
}
