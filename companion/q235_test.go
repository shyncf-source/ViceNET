package main

import "testing"

func TestQuestionLine235(t *testing.T) {
	for line, want := range map[string]bool{
		"Where are you going?":          true,
		"It's hot out, right?":          false,
		"Who knows?":                    false,
		"Huh? You want a drink?":        true,
		"Nice place, you know?":         false,
		"I'm tired. Why not?":           false,
		"Can you lend me twenty bucks?": true,
		"Fine.":                         false,
	} {
		if got := isQuestionLine(line); got != want {
			t.Errorf("%q: got %v want %v", line, got, want)
		}
	}
	if questionAlreadyPut("a", "b", "Where to?") || !questionAlreadyPut("a", "b", "Where to?") {
		t.Fatal("the same question should be put once")
	}
}

func TestAddressedNameOut235(t *testing.T) {
	for in, want := range map[string]string{
		"Hey Tiana, want a drink?":     "Hey, want a drink?",
		"You okay, Tiana?":             "You okay?",
		"Tiana, come on.":              "Come on.",
		"I like Tiana's shoes.":        "I like your shoes.",
		"So Tiana is the one I heard.": "So you are the one I heard.",
	} {
		if got := addressedNameOut(in, "Tiana"); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}
