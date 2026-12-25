package main

import (
	"strings"
	"testing"
)

func TestCtxProfiles(t *testing.T) {
	cases := []struct {
		trig, target string
		combat, self bool
		want         ctxProfile
	}{
		{`Jason says to you: "hey"`, "player", false, false, profSimple},
		{`Jason says to you: "how's your day been, anything good happen?"`, "player", false, false, profStandard},
		{`Jason says to you: "put on a skirt for me"`, "player", false, false, profTask},
		{`Jason says to you: "remember what happened at the pier last week?"`, "player", false, false, profComplex},
		{`Mia says to you: "nice weather"`, "ped-x", false, false, profAmbient},
		{`(you're being shot at)`, "player", true, false, profSimple},
	}
	for _, c := range cases {
		if got := classifyDialogue("ped-none", c.target, c.trig, c.combat, c.self, nil); got != c.want {
			t.Errorf("%q: got %s want %s", c.trig, got, c.want)
		}
	}
}

func testActs() []*ActionDef {
	return []*ActionDef{
		{Name: "FollowPlayer", Category: "Companion", Description: "Follow the player around."},
		{Name: "GetInCar", Category: "Rides", Description: "Get into a car.", Params: `{"car": "an ID from Cars around"}`},
		{Name: "WearClothes", Category: "Social", Description: "Put on a piece of clothing.", Params: `{"what": "the piece(s)", "who": "optional: someone else"}`},
		{Name: "AttackPlayer", Category: "Fear & fight", Description: "Attack the player."},
		{Name: "GiveContactToPlayer", Category: "Social", Description: "Give the player your number."},
		{Name: "TM_Juggle", Category: "Mods", Description: "Juggle three balls for a crowd.", Source: "api:TestMod"},
	}
}

func TestRankActionsRelevance(t *testing.T) {
	sel, _ := rankActions(testActs(), "hey", nil, profSimple)
	if len(sel) > 2 {
		t.Fatalf("a greeting doesn't get a pile of actions: %v", names(sel))
	}
	sel, _ = rankActions(testActs(), "come on, follow me", nil, profStandard)
	if !hasAct(sel, "FollowPlayer") || hasAct(sel, "TM_Juggle") {
		t.Fatalf("follow me: %v", names(sel))
	}
	sel, _ = rankActions(testActs(), "put on that red bandana", nil, profTask)
	if !hasAct(sel, "WearClothes") {
		t.Fatalf("clothing: %v", names(sel))
	}
	// a mod's action: ranked the same way, found when it's relevant
	sel, _ = rankActions(testActs(), "can you juggle something for us", nil, profStandard)
	if !hasAct(sel, "TM_Juggle") {
		t.Fatalf("a mod action by its own words: %v", names(sel))
	}
}

func TestModActionMetadata(t *testing.T) {
	acts := testActs()
	setActionMetaFull("TM_Juggle", apiActionMeta{IntentTags: []string{"show off", "entertain"}, Compact: "TM_Juggle(): juggle for the crowd"})
	defer dropActionMetaFromMod("TM_Juggle")
	sel, _ := rankActions(acts, "entertain us, show off a little", nil, profStandard)
	if !hasAct(sel, "TM_Juggle") {
		t.Fatalf("intent tags: %v", names(sel))
	}
	if c := actMetaOf(acts[5]).compact; c != "TM_Juggle(): juggle for the crowd" {
		t.Fatalf("compact description: %q", c)
	}
	setActionMetaFull("TM_Juggle", apiActionMeta{AlwaysInclude: true, RequiredContext: []string{"party"}})
	if sel, _ := rankActions(acts, "hey", nil, profSimple); hasAct(sel, "TM_Juggle") {
		t.Fatal("alwaysInclude still needs its required context")
	}
	if sel, _ := rankActions(acts, "great party, huh", nil, profSimple); !hasAct(sel, "TM_Juggle") {
		t.Fatal("alwaysInclude with its context: offered")
	}
}

func TestCompactActionSchema(t *testing.T) {
	c := compactAction(&ActionDef{Name: "WearClothes", Description: "Put on a piece of clothing. More text.", Params: `{"what": "the piece(s) to put on", "who": "optional: someone else"}`})
	if !strings.HasPrefix(c, "WearClothes(what=") || !strings.Contains(c, "who?") || strings.Contains(c, "More text") {
		t.Fatalf("compact: %q", c)
	}
}

func TestTrimSentencesWhole(t *testing.T) {
	s := "One fact here. Two facts here. Three facts here."
	if got := trimSentences(s, 6); got != "One fact here." {
		t.Fatalf("whole sentences only: %q", got)
	}
}

func TestActionIndexInvalidated(t *testing.T) {
	a := &ActionDef{Name: "TM_Temp", Category: "Mods", Description: "Wave a flag."}
	m1 := actMetaOf(a)
	a.Description = "Light a firework."
	if m2 := actMetaOf(a); m2 == m1 || !m2.words["firewo"] {
		t.Fatal("a changed action is indexed again")
	}
}

func names(l []*ActionDef) []string {
	var o []string
	for _, a := range l {
		o = append(o, a.Name)
	}
	return o
}

func hasAct(l []*ActionDef, n string) bool {
	for _, a := range l {
		if a.Name == n {
			return true
		}
	}
	return false
}
