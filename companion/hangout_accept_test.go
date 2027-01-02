package main

import (
	"errors"
	"testing"
	"time"
)

func TestHangoutAcceptVerdict(t *testing.T) {
	for out, want := range map[string]int{
		"YES": acceptYes, "Yes.": acceptYes, "**YES**": acceptYes, "yes, they said they're on their way": acceptYes, "<think>omw to it</think>\nYES": acceptYes,
		"NO": acceptNo, "No.": acceptNo,
		"UNCLEAR": acceptUnclear, "": acceptUnclear, "Maybe yes": acceptUnclear, "YESTERDAY": acceptUnclear, "I think YES": acceptUnclear, "ACTION: CreateHangoutQuest": acceptUnclear,
	} {
		if got := hangoutAcceptVerdict(out); got != want {
			t.Errorf("%q: got %d, want %d", out, got, want)
		}
	}
}

// acceptJudge: the model call replaced; counts the calls.
func acceptJudge(t *testing.T, answer string, err error, delay time.Duration) *int {
	t.Helper()
	calls := 0
	oldAsk, oldStart, oldWait := hangoutAcceptAsk, hangoutStart, acceptWait
	hangoutAcceptAsk = func(n NPC, p hangoutPlan, last string) (string, error) {
		calls++
		time.Sleep(delay)
		return answer, err
	}
	t.Cleanup(func() { hangoutAcceptAsk, hangoutStart, acceptWait = oldAsk, oldStart, oldWait })
	return &calls
}

func acceptThread(plan *hangoutPlan, last string) []PhoneMsg {
	hgMu.Lock()
	at := plan.Created
	hgMu.Unlock()
	return []PhoneMsg{
		{From: "player", Text: "what we doing today", Time: at.Add(-time.Minute)},
		{From: "npc", Text: plan.Text, Time: at.Add(time.Second)},
		{From: "player", Text: last, Time: at.Add(2 * time.Second)},
	}
}

func TestPlanCheckOnlyWhenItCanMatter(t *testing.T) {
	_, n := questTestWorld(t)
	calls := acceptJudge(t, "YES", nil, 0)
	none := func(why string, th []PhoneMsg) {
		t.Helper()
		if p, yes := startAcceptCheck(n, th)(); p != nil || yes || *calls != 0 {
			t.Fatalf("%s: no plan check (plan %v, yes %v, calls %d)", why, p != nil, yes, *calls)
		}
	}
	none("no plan at all", []PhoneMsg{{From: "player", Text: "Day's wide open, omw", Time: time.Now()}})
	p := newHangoutPlan(n, "Beach at 5, then tacos. You in?", "beach", "", nil)
	none("the stock yes is hangoutHeardKey's", acceptThread(p, "sounds good"))
	none("so is the stock no", acceptThread(p, "nah, not today"))
	none("and the yes given in advance", acceptThread(p, "you pick, I'll say yes"))
	none("their own text is the last one", acceptThread(p, "omw")[:2])
	none("a text from before the plan", acceptThread(p, "omw")[:1])
	none("an empty thread", nil)
	hgMu.Lock()
	p.Status = "planning" // already agreed
	hgMu.Unlock()
	none("the plan is no longer waiting", acceptThread(p, "Day's wide open, omw"))
}

// A plan waiting on a yes, "Day's wide open, omw", and a reply with VisitPlayer.
func TestYesFromContextStartsTheOuting(t *testing.T) {
	_, n := questTestWorld(t)
	const last = "Day's wide open, omw"
	for _, c := range []struct {
		name, answer string
		err          error
		action, want string
		direct       int
	}{
		{"yes, over her own trip", "YES", nil, "VisitPlayer", "CreateHangoutQuest", 0},
		{"yes, no action on the reply", "Yes.", nil, "", "CreateHangoutQuest", 0},
		{"yes, a meet-up on the reply", "YES", nil, "MeetPlayer", "CreateHangoutQuest", 0},
		{"yes, she said it herself", "YES", nil, "CreateHangoutQuest", "CreateHangoutQuest", 0},
		{"yes, but she wrote a new plan", "YES", nil, "PlanHangout", "PlanHangout", 0},
		{"yes, another action stands and the outing starts", "YES", nil, "BuckPlayer", "BuckPlayer", 1},
		{"no: as it was", "NO", nil, "VisitPlayer", "VisitPlayer", 0},
		{"unclear: as it was", "UNCLEAR", nil, "VisitPlayer", "VisitPlayer", 0},
		{"something else: as it was", "They seem keen.", nil, "", "", 0},
		{"the call failed: as it was", "", errors.New("AI is off"), "VisitPlayer", "VisitPlayer", 0},
	} {
		calls := acceptJudge(t, c.answer, c.err, 0)
		direct := 0
		hangoutStart = func(string) { direct++ }
		p := newHangoutPlan(n, "Beach at 5, then tacos. You in?", "beach", "", nil)
		got, _ := phoneAcceptedPlan(n, c.action, map[string]string{"time": "now"}, startAcceptCheck(n, acceptThread(p, last)))
		if got != c.want || direct != c.direct || *calls != 1 {
			t.Errorf("%s: action %q (want %q), direct starts %d (want %d), calls %d (want 1)", c.name, got, c.want, direct, c.direct, *calls)
		}
		if lp := latestPlan(n.Key); lp == nil || lp.ID != p.ID {
			t.Errorf("%s: the plan itself is only changed by the action that follows", c.name)
		}
	}
	// the whole of that reply: unclear leaves her VisitPlayer to the direction check, which drops it
	acceptJudge(t, "UNCLEAR", nil, 0)
	p := newHangoutPlan(n, "Beach at 5, then tacos. You in?", "beach", "", nil)
	a, prm := phoneAcceptedPlan(n, "VisitPlayer", map[string]string{"time": "now"}, startAcceptCheck(n, acceptThread(p, last)))
	if a, _ = phoneOwnTripDropped(n, last, a, prm); a != "" {
		t.Errorf("no yes read, and the player is the one coming: no trip of hers, got %q", a)
	}
}

func TestPlanCheckTooSlowChangesNothing(t *testing.T) {
	_, n := questTestWorld(t)
	acceptJudge(t, "YES", nil, 300*time.Millisecond)
	acceptWait = 20 * time.Millisecond
	direct := 0
	hangoutStart = func(string) { direct++ }
	p := newHangoutPlan(n, "Beach at 5, then tacos. You in?", "beach", "", nil)
	since := time.Now()
	got, _ := phoneAcceptedPlan(n, "BuckPlayer", nil, startAcceptCheck(n, acceptThread(p, "see u there")))
	if got != "BuckPlayer" || direct != 0 || time.Since(since) > 250*time.Millisecond {
		t.Fatalf("a late answer is not waited for: action %q, direct starts %d, waited %v", got, direct, time.Since(since))
	}
	time.Sleep(350 * time.Millisecond) // the late answer lands in its buffer; nothing more happens
	if direct != 0 {
		t.Fatal("a late yes started the outing")
	}
}
