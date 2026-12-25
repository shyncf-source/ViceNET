package main

import (
	"fmt"
	"regexp"
	"time"
)

// A fright wears off, it isn't switched off. A companion hurt in a crash was admiring the neon
// lights 25 seconds later: 20 quiet seconds put the old mood back and nothing in the prompt said what had just happened. In one session, 24
// of 71 frightened lines were followed by a cheerful one within five minutes.

const (
	shakenFor = time.Minute                 // still in it: no cheer, no remarks about something else
	settleFor = 2*time.Minute + shakenFor/2 // calmer, but it shows
)

var frightMoods = map[string]bool{"threatened": true, "terrified": true, "in pain": true, "hurt": true, "shocked": true, "panicked": true,
	"scared": true, "shaken": true, "alarmed": true, "startled": true}

// brightMoods: what the game shows them doing that would have them cheerful right after a fright.
var brightMoods = map[string]bool{"excited": true, "reckless": true, "relaxed": true, "friendly": true}

var rideWreckRe = regexp.MustCompile(`(?i)(?:rolled|crashed) the car with you|your car just rolled`)

// rideFright: the fright came from how the ride went (speed, a crash), not from somebody being run over or anything done to them.
func rideFright(why string) bool {
	kind, _ := rideHappened(why)
	return kind == "speed" || kind == "small" || kind == "big" || rideWreckRe.MatchString(why)
}

// noteFright (gmoodMu held): called with what the game shows this moment.
func (st *gameMoodState) noteFright(p Ped, mood, why string, now time.Time) {
	if !frightMoods[mood] {
		return
	}
	ride := rideFright(why)
	if (mood == "hurt" || p.Ragdoll) && !st.hurtByYou && !st.vcPerson { // the crash that hurt them or threw them off the bike
		crashed := !st.vcAt.IsZero() && now.Sub(st.vcAt) < 15*time.Second
		thrown := !p.Inpv && !st.movedAt.IsZero() && now.Sub(st.movedAt) < 8*time.Second
		ride = ride || crashed || thrown
	}
	st.frightAt, st.fright, st.frightWhy, st.frightRide = now, mood, why, ride
}

// frightOf: their last fright and how long ago it ended; false when it's over.
func frightOf(id string) (st gameMoodState, ago time.Duration, ok bool) {
	gmoodMu.Lock()
	defer gmoodMu.Unlock()
	x := gmoods[id]
	if x == nil || x.frightAt.IsZero() {
		return
	}
	ago = time.Since(x.frightAt)
	return gameMoodState{fright: x.fright, frightWhy: x.frightWhy, frightRide: x.frightRide}, ago, ago < settleFor
}

func stillShaken(id string) bool {
	_, ago, ok := frightOf(id)
	return ok && ago < shakenFor
}

// aftershockNote: for their prompt once the fright itself is over.
func aftershockNote(id string) []string {
	if m, _ := gameMoodOf(id); m != "" && !quietMoods[m] {
		return nil // still going on, or something else is: gameMoodNote says so
	}
	f, ago, ok := frightOf(id)
	if !ok {
		return nil
	}
	if ago < shakenFor {
		return []string{fmt.Sprintf("It's over, but only just: moments ago you were %s (%s). You haven't shaken it off: your heart's still going and your voice is tighter. You can answer about something else, and relief is fine, but you don't go straight to giggling, flirting or admiring the view, and something nice only lifts you a little. Keep it in how you say things: don't go over what happened again, and don't ask for something that has already stopped.", f.fright, f.frightWhy)}
	}
	return []string{fmt.Sprintf("You're settling down after a fright a couple of minutes ago (you were %s: %s). You're nearly yourself again and can talk, joke or be warm, easing into it: a trace of it may still show once. Don't bring it up again yourself.", f.fright, f.frightWhy)}
}

// vibeCounts: what a line's VIBE does to how much they like the player. Being scared of the speed, or shaken by a crash, came out as -2 every
// time, though the player had said nothing: in three hours a companion went from 100 (a confidant) to -30 (an enemy).
func vibeCounts(id, trigger string, vibe int) int {
	if vibe >= 0 || saysToYou(trigger) {
		return vibe
	}
	f, _, ok := frightOf(id)
	if !rideFright(trigger) && !(ok && f.frightRide) {
		return vibe
	}
	docWrite("mood", fmt.Sprintf("%s: %+d after a fright on the road, nothing the player said: not held against them", npcName(id), vibe))
	return 0
}
