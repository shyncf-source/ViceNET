package main

import "testing"

// Texts in which the player is the one coming.
var playerComingTexts = []string{
	"Day's wide open, omw", // the reply to this carried VisitPlayer
	"omw",
	"On my way",
	"Omw babe",
	"Nah, dont worry. I will be pulling up in the new whip",
	`I'll try, omw to the port to grab a "delivery"`,
}

func TestPlayerSaysComing(t *testing.T) {
	for _, s := range append([]string{"I'll pull up in 10", "im on the way", "be there in 5", "I'm heading over now", "gonna swing by after work"}, playerComingTexts...) {
		if !playerSaysComing(s) {
			t.Errorf("the player is the one coming: %q", s)
		}
		if playerComingNote(s) == "" {
			t.Errorf("the prompt is told so: %q", s)
		}
	}
	for _, s := range []string{
		"come over", "pull up on me", "come through tonight", "pick me up at 9", // asks them over
		"omw, meet me at the pier", "I'm outside, come get me", // both: left as it was
		"u omw?", "are you on your way?", "you coming?", // asked of them
		"I can't come tonight", "not omw yet", "don't think I'm coming", // not coming
		"what you doing tonight", "sounds good", "I'm heading home", "",
	} {
		if playerSaysComing(s) {
			t.Errorf("not the player's own trip to them: %q", s)
		}
		if playerComingNote(s) != "" {
			t.Errorf("no note for %q", s)
		}
	}
}

func TestPhoneOwnTripDropped(t *testing.T) {
	_, n := questTestWorld(t)
	for _, c := range []struct{ last, action, want string }{
		{"Day's wide open, omw", "VisitPlayer", ""},
		{"omw", "PickUpPlayer", ""},
		{"omw", "MeetPlayer", "MeetPlayer"}, // waiting at a place of theirs is the right answer
		{"omw", "ShareLocation", "ShareLocation"},
		{"come over", "VisitPlayer", "VisitPlayer"},
		{"omw, meet me at the pier", "VisitPlayer", "VisitPlayer"},
		{"u omw?", "VisitPlayer", "VisitPlayer"},
		{"what you doing", "VisitPlayer", "VisitPlayer"},
		{"omw", "", ""},
	} {
		if got, _ := phoneOwnTripDropped(n, c.last, c.action, map[string]string{"time": "now"}); got != c.want {
			t.Errorf("%q + %s: got %q, want %q", c.last, c.action, got, c.want)
		}
	}
}
