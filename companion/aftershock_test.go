package main

import (
	"strings"
	"testing"
	"time"
)

const tooFast = "Jason is driving way too fast (86 mph) with you in the car"

func TestFrightWearsOff(t *testing.T) {
	now := time.Now()
	rider := Ped{ID: "t-after", Veh: true, Inpv: true}
	st := &gameMoodState{}
	st.noteFright(rider, "excited", "you're doing a burnout", now)
	if !st.frightAt.IsZero() {
		t.Fatal("a burnout is no fright")
	}
	st.noteFright(rider, "scared", tooFast, now)
	gmoodMu.Lock()
	gmoods["t-after"] = st
	gmoodMu.Unlock()
	defer func() { gmoodMu.Lock(); delete(gmoods, "t-after"); gmoodMu.Unlock() }()
	set := func(mood string, ago time.Duration) {
		gmoodMu.Lock()
		st.mood, st.why, st.since, st.frightAt = mood, tooFast, time.Now().Add(-ago), time.Now().Add(-ago)
		gmoodMu.Unlock()
	}
	note := func() string { return strings.Join(aftershockNote("t-after"), " ") }
	const view = "(You just left Vice City and are now in Vice Beach. Say something about it.)"

	set("scared", 0)
	if note() != "" || !strings.Contains(strings.Join(gameMoodNote("t-after"), ""), "RIGHT NOW") {
		t.Error("while it lasts the fright itself is what they're told")
	}
	set("", 25*time.Second) // the neon lights
	if n := note(); !strings.Contains(n, "only just") || !strings.Contains(n, "way too fast") {
		t.Error(n)
	}
	if !afraidSkip("t-after", view) || afraidSkip("t-after", "the police lost you") {
		t.Error("no remark about the view yet, but one about the danger")
	}
	set("", 90*time.Second)
	if n := note(); !strings.Contains(n, "settling down") || afraidSkip("t-after", view) {
		t.Error("calmer: ", n)
	}
	set("", 5*time.Minute)
	if n := note(); n != "" {
		t.Error("over: ", n)
	}
}

func TestRideFrightIsNotDislike(t *testing.T) {
	now := time.Now()
	rider := Ped{ID: "t-vibe", Veh: true, Inpv: true}
	defer func() { gmoodMu.Lock(); delete(gmoods, "t-vibe"); gmoodMu.Unlock() }()
	put := func(p Ped, st gameMoodState, mood, why string) {
		st.noteFright(p, mood, why, now)
		gmoodMu.Lock()
		gmoods["t-vibe"] = &st
		gmoodMu.Unlock()
	}
	const said = `Jason says to you: "shut up and hold on"`
	const idle = "(You're spending time with Jason. Say something now.)"
	want := func(what, trigger string, vibe, w int) {
		t.Helper()
		if got := vibeCounts("t-vibe", trigger, vibe); got != w {
			t.Errorf("%s: %+d counted as %+d", what, vibe, got)
		}
	}
	want("scared of the speed, first line", "*You're scared: "+tooFast+".* You're scared.", -2, 0)
	want("nothing happened", idle, -2, -2)
	put(rider, gameMoodState{}, "scared", tooFast)
	want("idle line in a wild ride", idle, -2, 0)
	want("a compliment stays one", idle, 2, 2)
	want("what the player says counts", said, -2, -2)
	put(rider, gameMoodState{}, "shaken", "the car you're in just crashed hard into something solid")
	want("a crash", idle, -1, 0)
	put(rider, gameMoodState{vcAt: now}, "hurt", "you just got hurt")
	want("hurt in the crash", idle, -2, 0)
	put(Ped{ID: "t-vibe", Ragdoll: true}, gameMoodState{movedAt: now}, "shocked", "you just got knocked off your feet")
	want("thrown off the bike", idle, -2, 0)
	// what the player does to people still counts
	put(rider, gameMoodState{vcAt: now, vcPerson: true}, "shocked", "the car you're in just ran over a man")
	want("ran a man over", idle, -2, -2)
	put(rider, gameMoodState{vcAt: now, hurtByYou: true}, "hurt", "Jason just hurt you")
	want("hurt by the player", idle, -3, -3)
	put(Ped{ID: "t-vibe"}, gameMoodState{}, "threatened", "Jason is pointing a gun at you")
	want("a gun on them", idle, -3, -3)
}
