package main

import "testing"

func TestClothSlotConflicts(t *testing.T) {
	cases := []struct {
		add, worn string
		want      bool
	}{
		{"Hoodies", "Sweatshirts", true},   // same slot (sweater)
		{"Helmets", "Hats & caps", true},   // same slot (head)
		{"Dresses", "Pants & jeans", true}, // full body covers legs
		{"Dresses", "T-shirts & shirts", true},
		{"Skirts", "Pants & jeans", true},
		{"Skirts", "Dresses", true},
		{"Jackets", "T-shirts & shirts", false}, // a jacket goes over a shirt
		{"Jackets", "Hoodies", false},
		{"T-shirts & shirts", "Undershirts & tanks", false},
		{"Shoes", "Socks", false},
	}
	for _, c := range cases {
		if got := conflicts(c.add)[c.worn]; got != c.want {
			t.Errorf("%s over %s: conflict=%v, want %v", c.add, c.worn, got, c.want)
		}
	}
}

func TestRolePiecesForSex(t *testing.T) {
	r := StaffRole{Pieces: []string{"L"}, MalePieces: []string{"M"}, FemalePieces: []string{"F"}}
	if rolePiecesFor(r, true)[0] != "M" || rolePiecesFor(r, false)[0] != "F" {
		t.Fatal("sex-specific uniform")
	}
	r.FemalePieces = nil
	if rolePiecesFor(r, false)[0] != "M" {
		t.Fatal("falls back to the other sex's")
	}
	r.MalePieces = nil
	if rolePiecesFor(r, true)[0] != "L" {
		t.Fatal("falls back to the pre-2.2.38 one")
	}
}

func TestUniformStateOnlyAppliedWhenOn(t *testing.T) {
	setUniformState("emp-x", "the role's outfit couldn't be put on: refused")
	staffMu.Lock()
	d, st := staffDressed["emp-x"], staffUniform["emp-x"].State
	staffMu.Unlock()
	if d || st != "failed" {
		t.Fatalf("failed uniform counted as on: dressed=%v state=%s", d, st)
	}
	setUniformState("emp-x", "")
	staffMu.Lock()
	d, st = staffDressed["emp-x"], staffUniform["emp-x"].State
	delete(staffDressed, "emp-x")
	delete(staffUniform, "emp-x")
	staffMu.Unlock()
	if !d || st != "applied" {
		t.Fatalf("applied: dressed=%v state=%s", d, st)
	}
}

func TestCompanionNeverAsksForHelp(t *testing.T) {
	old := C()
	defer updateConfig(func(c *Config) { *c = old })
	updateConfig(func(c *Config) { c.CompanionCasualQuests = false })
	s := &Snapshot{}
	n := NPC{Key: "k1", ID: "p1", Following: true}
	if canAskInPerson(Ped{ID: "p1", Follower: true}, n, s) {
		t.Fatal("with Companion casual quests off, a companion never asks for help")
	}
}

func TestBizKindFitsPlace(t *testing.T) {
	if bizKindFits("customer_trouble", "Jason's safehouse") {
		t.Fatal("customers complaining at a safehouse")
	}
	if !bizKindFits("customer_trouble", "Ocean Drive Diner") {
		t.Fatal("a diner has customers")
	}
	if bizKindFits("opportunity", "Westside Garage") || !bizKindFits("opportunity", "Malibu Club") {
		t.Fatal("private events only at venues")
	}
	if k := bizKindsFit("Jason's safehouse", []string{"customer_trouble", "opportunity"}); len(k) != 2 {
		t.Fatalf("nothing fits: the pool stays as it was, got %v", k)
	}
}

// (2.2.39) companions in jobs: allowed with the setting, never on the receiving end.
func TestCompanionNeverReceivesInQuest(t *testing.T) {
	id := "cccccccccccccccccccccccccccccc77"
	s := snap(Ped{ID: id, Human: true, Follower: true, HP: 200, X: 1})
	setWorld(s)
	observeNPCs(s)
	withNPC(id, func(n *NPC) { n.Name, n.Following = "Mia", true })
	n := npcSnapshot(id)
	ref := firstNonEmpty(n.VNID, n.Key)
	mk := func(typ string) *Quest {
		return &Quest{GiverID: "someone-else", Objectives: []*QuestObjective{{Type: typ, Params: map[string]any{"actorId": ref, "item": "a bag"}}}}
	}
	if err := intelCompanionRoles(mk("SpeakToNPC"), true); err != nil {
		t.Fatalf("a companion may be part of a job: %v", err)
	}
	for _, typ := range []string{"DeliverItem", "TransferMoney", "EscortNPC", "TransportNPC", "RecruitNPC"} {
		if err := intelCompanionRoles(mk(typ), true); err == nil {
			t.Fatalf("%s with the companion receiving must be refused", typ)
		}
	}
	if err := intelCompanionRoles(mk("SpeakToNPC"), false); err == nil {
		t.Fatal("setting off: never part of a job")
	}
}
