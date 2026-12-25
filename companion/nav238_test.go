package main

import "testing"

func TestNavIndependentRetriesAndIgnoresCompanions(t *testing.T) {
	navMu.Lock()
	navTasks = map[string]*navTask{}
	navMu.Unlock()
	// a companion's walk is never supervised (companion locomotion unchanged)
	navStart(NPC{ID: "c1", Key: "kc", Following: true}, 10, 10, 0, false, "travel")
	navStart(NPC{ID: "g1", Key: "kg", Guard: true}, 10, 10, 0, false, "travel")
	if len(navTaskList()) != 0 {
		t.Fatal("a companion's walk must not be supervised")
	}
	navStart(NPC{ID: "p1", Key: "k1", Name: "Rosa"}, 100, 0, 0, false, "travel")
	navOnLoco("p1", 3, "goto", "suspended", "approach") // an older walk of hers: not this task's
	if l := navTaskList(); len(l) != 1 || l[0].State != "walking" {
		t.Fatalf("older walk ended the task: %+v", l)
	}
	navOnLoco("p1", 4, "goto", "started", "")
	navOnLoco("p1", 4, "approach", "failed", "x") // another owner: ignored
	if l := navTaskList(); l[0].State != "walking" || l[0].Req != 4 {
		t.Fatalf("got %+v", l[0])
	}
	navOnLoco("p1", 4, "goto", "completed", "")
	if l := navTaskList(); l[0].State != "arrived" {
		t.Fatalf("arrival: %+v", l[0])
	}
}

// Companion regression (2.2.38): a companion is never sent off on a trip, and no independent-navigation task is
// made for them; their own movement (follow, formation, catch-up, car, escort) is in ViceNet.asi and untouched.
func TestCompanionTravelUnchanged(t *testing.T) {
	id := "cccccccccccccccccccccccccccccc01"
	s := snap(Ped{ID: id, Human: true, Follower: true, HP: 200, X: 1})
	setWorld(s)
	observeNPCs(s)
	withNPC(id, func(n *NPC) { n.Name, n.Following = "Comp", true })
	n := npcSnapshot(id)
	navMu.Lock()
	navTasks = map[string]*navTask{}
	navMu.Unlock()
	if got := travel(n, 50, 50, 0, false); got != "" {
		t.Fatalf("a companion was sent off: %q", got)
	}
	if len(navTaskList()) != 0 {
		t.Fatal("a navigation task was made for a companion")
	}
	navOnLoco(id, 1, "goto", "failed", "no progress for 20 s")
	if len(navTaskList()) != 0 {
		t.Fatal("a companion's failed walk was picked up")
	}
}
