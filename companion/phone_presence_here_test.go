package main

import "testing"

// Text replies written while apart; those marked "seen" are shapes that came up in play.
func TestPresenceHereElsewhere(t *testing.T) {
	const canned = "I'm not with you yet."
	keep := []string{
		"at the store, jus' got off the floor with the manager breathin down my neck about inventory come thru if you bout it, i'm here till like 2", // seen: became the canned line
		"I am literally standing here with $340 earrings and a whole sunset to catch still NOT for sale",                                             // seen: was cut
		"I'm here at the diner, come get me", // seen
		"I'm at work, I'm there until six",
		"im still here at the shop",
		"we're here at the club, come by",
		"I'm here at my place all night",
		"i'm here for another hour",
		"just clocked in, I'm here all day",
	}
	for _, line := range keep {
		if got := groundPhoneReply(line, textPresence{}); got != line {
			t.Errorf("a place of their own was cut: %q -> %q", line, got)
		}
	}
	block := []string{
		"i'm here, ya animal",    // seen
		"I'm there",              // seen
		"I'm right here outside", // seen
		"I'm right here, babe",   // seen
		"I'm here, open the door",
		"I'm here at your door",
		"I'm here at the door",
		"i'm here in the lobby",
		"I'm here with you",
		"I'm here by your car",
		"I'm right behind you",
		"I can see you",
		"I just got here",
		"I'm here in front of you",
	}
	for _, line := range block {
		if got := groundPhoneReply(line, textPresence{}); got != canned {
			t.Errorf("a claim of being with the player got through while apart: %q -> %q", line, got)
		}
	}
	// near: nothing is cut either way
	for _, line := range append(append([]string{}, keep...), block...) {
		if got := groundPhoneReply(line, textPresence{near: true}); got != line {
			t.Errorf("near the player, the text changed: %q -> %q", line, got)
		}
	}
	// a mixed reply keeps the rest and loses only the real claim
	if got := groundPhoneReply("I'm here at Podium till 2. I'm right behind you.", textPresence{}); got != "I'm here at Podium till 2." {
		t.Errorf("mixed reply: %q", got)
	}
}
