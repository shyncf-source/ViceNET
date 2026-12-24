package main

import "testing"

func TestAskAlong(t *testing.T) {
	for _, l := range []string{"Come with me", "you coming?", "Wanna come along?", "get in", "I need you to have my back", "follow me"} {
		if !askAlongRe.MatchString(l) {
			t.Errorf("should be an ask: %q", l)
		}
	}
	for _, l := range []string{"Are you going to move, or should I narrate this traffic jam", "nice car", "what's up"} {
		if askAlongRe.MatchString(l) {
			t.Errorf("not an ask: %q", l)
		}
	}
	if askedAlong("nobody-asked-this-ped") {
		t.Error("asked along without a line")
	}
}
