package main

import (
	"regexp"
	"strings"
)

// Who travels. The player texted "omw" and the reply carried VisitPlayer, so they set off to the player while the
// player drove to them. When the player says THEY are on their way and doesn't ask the other one to come, the text
// prompt says so, and a VisitPlayer / PickUpPlayer on that reply is dropped (MeetPlayer at a place of theirs stands).

var (
	playerComingRe = regexp.MustCompile(`(?i)\b(?:(?:i'?m|i am|im|we'?re|we are)\s+(?:already\s+|just\s+|now\s+|almost\s+)?(?:omw|otw|on (?:my|the|our) way|coming|(?:headed|heading) (?:over|there|your way|ur way|to (?:you|u|ya|your|ur))|pulling up|en route)` +
		`|(?:i'?ll|i will|we'?ll|we will|i'?mma|imma|i'?m gonna|i'?m going to|i am going to|gonna|lemme|let me)\s+(?:just\s+)?(?:be (?:there|over|coming|pulling up|on my way)|come|pull up|swing by|stop by|drop by|(?:head|slide|roll) (?:over|through|by|up|there|your way|to (?:you|u|ya|your|ur)))` +
		`|be there in|omw|otw|on my way)\b`)
	// "can't come", "not omw yet", and the same words asked of the other one ("u omw?")
	playerComingNotRe = regexp.MustCompile(`(?i)\b(?:not|never|cant|wont|can'?t|won'?t|don'?t|didn'?t|ain'?t|isn'?t)\s+(?:[\w']+\s+){0,2}(?:omw|otw|on my way|coming|come|pull(?:ing)? up|be there)\b|\b(?:you|u|ya|y'?all)\s+(?:omw|otw|on (?:your|ur|the|my) way|coming|pulling up)\b`)
	// the text asks the other one over ("come through", "pick me up", a pin)
	playerAsksOverRe = regexp.MustCompile(`(?i)(📍|\b(come (quick(ly)?|fast|now|over|here|get me|pick me up|through)|get (over )?here|pull up|hurry( up)?|i'?m (at|by|right by|outside)|where (you|u) at|meet me( here| at)?|need you here|swing by|pick me up)\b)`)
)

// playerSaysComing: the player's text says THEY are on their way, and doesn't ask the other one to come.
func playerSaysComing(last string) bool {
	if !playerComingRe.MatchString(last) || playerComingNotRe.MatchString(last) {
		return false
	}
	// "I'll pull up" is the player's own trip, not the "pull up" that asks them over
	return !playerAsksOverRe.MatchString(playerComingRe.ReplaceAllString(last, " "))
}

// playerComingNote: for the text prompt, only when it applies.
func playerComingNote(last string) string {
	if !playerSaysComing(last) {
		return ""
	}
	return playerName() + " says THEY are on their way: you aren't the one travelling. Don't use VisitPlayer or PickUpPlayer for this (those send YOU to them). If they're coming to you, you stay where you are; to wait for them at a particular place, that's MeetPlayer with that place."
}

// phoneOwnTripDropped: a trip of theirs to the player, on a text where the player said THEY are the one coming, is dropped.
func phoneOwnTripDropped(n NPC, last, action string, params map[string]string) (string, map[string]string) {
	if a := strings.ToLower(action); (a == "visitplayer" || a == "pickupplayer") && playerSaysComing(last) {
		publish("action", n.Name, action+" dropped: you said you're the one on the way", nil)
		return "", nil
	}
	return action, params
}
