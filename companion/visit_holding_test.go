package main

import (
	"strings"
	"testing"
	"time"
)

// Someone came over after texts ("texted"), spoke in the car, and their answer to the
// player's My Group line 50 s later was "held back a line before their arrival line": the visit's intent had the
// topic "texted", which no spoken line carries, and the group wording didn't count as the player speaking to them.
func heldVisit(t *testing.T, why, reason string) (*Visit, NPC) {
	t.Helper()
	resetIntents()
	_, n := questTestWorld(t)
	v := &Visit{Key: n.Key, Ent: n.ID, Name: n.Name, Target: "player", TargetName: "Jason", Why: why, Reason: reason, State: "arrived", Started: time.Now()}
	visitMu.Lock()
	visits[n.Key] = v
	visitMu.Unlock()
	t.Cleanup(func() { visitMu.Lock(); delete(visits, n.Key); visitMu.Unlock(); resetIntents() })
	visitConvIntent(v)
	return v, n
}

func arrivalLineSaid(v *Visit) bool {
	for i := 0; i < 100; i++ { // onDelivered runs on its own goroutine
		visitMu.Lock()
		ok := v.arrivalSaid
		visitMu.Unlock()
		if ok {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func TestGroupLineReachesVisitor(t *testing.T) {
	_, n := heldVisit(t, "texted", "")
	group := `Jason says to all of you (the whole group: ` + n.Name + `): "So who said that". Answer for yourself; the others hear it too.`
	others := `(Jason says to the whole group (` + n.Name + `, Kev): "So who said that". It was said to you too: answer briefly, in your own words.)`
	for _, tr := range []string{group, others, `Jason says to you: "hey"`, `Jason whispers to you: "hey"`} {
		if visitorHolding(n.ID, tr) {
			t.Errorf("the player spoke to them and the answer was held back: %q", tr)
		}
	}
	for _, tr := range []string{"(You're scared: the car is doing 111 mph.)", `Kev says to Jason: "nice car"`} {
		if !visitorHolding(n.ID, tr) {
			t.Errorf("an unprompted line before the arrival line still waits: %q", tr)
		}
	}
}

func TestTextedVisitAnyLineIsArrival(t *testing.T) {
	v, n := heldVisit(t, "texted", "")
	ci, ok := openIntent(n.ID)
	if !ok || ci.Topic != "" || !ci.anyLine() {
		t.Fatalf("a visit set up by texts has no set topic: ok=%v topic=%q any=%v", ok, ci.Topic, ci.AnyLine)
	}
	if note := introNote(n.ID); note != nil {
		t.Fatalf("nothing to bring up when the player speaks first: %q", note)
	}
	if tr := intentRetryTrig(ci); strings.Contains(tr, "texted") {
		t.Fatalf("the retry names the bare label: %q", tr)
	}
	said := `*pulls the seatbelt on* Okay so you said "omw" like you was orderin' off a menu`
	intentWatch(n.ID, "player", said, deliveredUtterance())
	if !arrivalLineSaid(v) {
		t.Fatal("her first line to the player is the arrival line")
	}
	if visitorHolding(n.ID, "(You're scared: the car is doing 111 mph.)") {
		t.Fatal("after the arrival line nothing is held back")
	}
}

func TestVisitWithReasonStillOwesIt(t *testing.T) {
	for _, c := range [][2]string{{"", "the money missing from the car wash"}, {"the money missing from the car wash", ""}} {
		v, n := heldVisit(t, c[0], c[1])
		ci, _ := openIntent(n.ID)
		if ci.Topic == "" || ci.anyLine() {
			t.Fatalf("a visit with a stated reason keeps its topic: %+v", c)
		}
		intentWatch(n.ID, "player", "Hey, how are you doing?", deliveredUtterance())
		time.Sleep(50 * time.Millisecond)
		visitMu.Lock()
		early := v.arrivalSaid
		visitMu.Unlock()
		if early || !introOwed(n.ID) {
			t.Fatalf("a greeting doesn't count as why they came: %+v", c)
		}
		intentWatch(n.ID, "player", "It's about the money missing from the car wash.", deliveredUtterance())
		if !arrivalLineSaid(v) {
			t.Fatalf("the line that carries the reason delivers it: %+v", c)
		}
	}
}

// a quest step that takes the visit's intent over gives it a topic: "any line" stops applying
func TestRetaggedIntentNeedsItsTopic(t *testing.T) {
	_, n := heldVisit(t, "invited", "")
	retagIntent(n.ID, func(ci *convIntent) { ci.Reason, ci.Topic = "the shipment at the docks", "the shipment at the docks" })
	intentWatch(n.ID, "player", "Hey, how are you doing?", deliveredUtterance())
	if !introOwed(n.ID) {
		t.Fatal("with a topic set, a greeting doesn't deliver it")
	}
}
