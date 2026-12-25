package main

import (
	"strings"
	"testing"
)

// "Jason told a man to back up; Janae overheard it" must never become "the man told Jason to back up".
func TestWitnessKeepsWhoSaidIt(t *testing.T) {
	old := C()
	defer updateConfig(func(c *Config) { *c = old })
	updateConfig(func(c *Config) { c.PlayerName = "Jason" })
	man, janae := pid('M'), pid('J')
	rcptWorld(t, Ped{ID: man, Human: true, HP: 200, X: 2, Male: true}, Ped{ID: janae, Human: true, HP: 200, X: 3})
	withNPC(man, func(n *NPC) { n.Name, n.Male = "Rick Ortega", true })
	withNPC(janae, func(n *NPC) { n.Name = "Janae Greene" })
	e := Event{ID: 77, Type: "dialogue_player", Originator: "player", Target: man, Data: map[string]any{"dialogue": "Back up."}, Text: "x"}
	f := eventFact(e)
	if f == nil || f.Initiator != "player" || f.Recipient != man || f.Outcome != "requested" {
		t.Fatalf("roles: %+v", f)
	}
	line := renderFact(*f, janae)
	pn := playerName()
	if !strings.HasPrefix(line, "[you overheard] "+pn+" said to ") || strings.Contains(line, "Rick") {
		t.Fatalf("witness line: %q", line)
	}
	if !strings.Contains(line, "whether it was done isn't known") {
		t.Fatal("a request must not read as done")
	}
	// the recipient's and the speaker's own views
	if r := renderFact(*f, man); !strings.HasPrefix(r, pn+" said to you") {
		t.Fatalf("recipient: %q", r)
	}
	first := strings.ToLower(strings.Fields(pn)[0])
	facts := []EventFact{*f}
	if bad := factConflict("A man told "+strings.Title(first)+" to back up and he looked angry.", facts, janae); bad == "" {
		t.Fatal("a reversed summary must be caught")
	}
	if bad := factConflict("I heard "+strings.Title(first)+" tell some man to back up. He sounded annoyed to me.", facts, janae); bad != "" {
		t.Fatalf("a correct summary was flagged: %s", bad)
	}
	if bad := factConflict("Somebody told me to back up.", facts, janae); bad == "" {
		t.Fatal("a witness writing it as said to them must be caught")
	}
	rec := plainRecord([]Observation{{Text: line}})
	if !strings.Contains(rec, pn+" said to") {
		t.Fatalf("plain record: %q", rec)
	}
}

// an external event with no roles keeps its own text (its uncertainty isn't filled in)
func TestUnattributedEventKeptAsIs(t *testing.T) {
	if eventFact(Event{Type: "mod_thing", Text: "something happened"}) != nil {
		t.Fatal("no originator or target: no roles are invented")
	}
}
