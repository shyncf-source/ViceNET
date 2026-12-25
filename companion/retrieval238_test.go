package main

import (
	"strings"
	"testing"
	"time"
)

func realActs(t *testing.T, names ...string) []*ActionDef {
	var out []*ActionDef
	for _, nm := range names {
		a := actionByName(nm)
		if a == nil {
			t.Fatalf("no action %s", nm)
		}
		out = append(out, a)
	}
	return out
}

var companionInCar = []string{"BringFriend", "StopFollowing", "GiveRideToPerson", "FollowOnFoot", "ChangeDestination", "WearClothes",
	"TakeOffClothes", "HireNPC", "AcceptItemFromPlayer", "GiveItemToPlayer", "LocalInteraction", "PairedAnimWithPlayer", "GoOver", "DriveToLocation", "StandUp", "SitDown", "FindSeat"}

func pick(t *testing.T, n NPC, said string, prof ctxProfile) ([]*ActionDef, map[string]bool, *retrievalReport) {
	sel, _, mand, rr := retrieveActions(n, n.ID, "player", said, realActs(t, companionInCar...), "riding in Jason's car; following Jason", nil, prof)
	return sel, mand, rr
}

func TestGPSRequestAndFollowUps(t *testing.T) {
	n := NPC{ID: "ped-wanda", Key: "wanda-test", Name: "Wanda Collins", History: []Line{
		{Speaker: "Jason", Text: "recommend a restaurant around here", Time: time.Now()},
		{Speaker: "Wanda Collins", Text: "La Casita is right down the road, best tacos in town.", Time: time.Now()},
	}}
	convReqMu.Lock()
	delete(convReqs, intentKeyOf(n.ID))
	convReqMu.Unlock()
	sel, mand, rr := pick(t, n, "just put it in the GPS", profStandard)
	if !mand["ChangeDestination"] || !hasAct(sel, "ChangeDestination") {
		t.Fatalf("the GPS action is required for 'put it in the GPS': %v / %+v", names(sel), rr.Scores[:3])
	}
	if hasAct(sel, "BringFriend") || hasAct(sel, "StopFollowing") {
		t.Fatalf("unrelated companion actions don't take slots: %v", names(sel))
	}
	if len(rr.References) == 0 || rr.References[0] != "La Casita" {
		t.Fatalf("'it' resolves to La Casita: %v", rr.References)
	}
	// follow-ups keep the same request
	for _, f := range []string{"did you set it?", "where are the directions on GPS?", "do it now", "HELLO?"} {
		sel, mand, _ := pick(t, n, f, profStandard)
		if !mand["ChangeDestination"] || !hasAct(sel, "ChangeDestination") {
			t.Fatalf("%q: still the GPS request: %v", f, names(sel))
		}
	}
	// saying it's done without doing it is caught; doing it closes the request
	noteReplyClaim(n.ID, "There, done.", false)
	if !strings.Contains(requestNote(n.ID), "ISN'T") {
		t.Fatalf("a false claim is told: %q", requestNote(n.ID))
	}
	noteActionOutcome(n.ID, "ChangeDestination", "")
	if requestNote(n.ID) != "" {
		t.Fatal("executed: the request is closed")
	}
}

func TestRetrievalFollowsTheRequestNotTheState(t *testing.T) {
	n := NPC{ID: "ped-dulce", Key: "dulce-test", Name: "Dulce"}
	cases := map[string]string{
		"change into a skirt for me":       "WearClothes",
		"can I have that bottle":           "GiveItemToPlayer",
		"you want a job? come work for me": "HireNPC",
		"take your jacket off":             "TakeOffClothes",
	}
	for said, want := range cases {
		convReqMu.Lock()
		delete(convReqs, intentKeyOf(n.ID))
		convReqMu.Unlock()
		sel, _, rr := pick(t, n, said, profStandard)
		if !hasAct(sel, want) {
			t.Errorf("%q: wants %s, got %v (%+v)", said, want, names(sel), rr.Scores[:3])
		}
	}
	// a greeting in the same car gets nothing forced in
	sel, _, _ := pick(t, n, "hey", profSimple)
	if len(sel) > 3 {
		t.Fatalf("a greeting: %v", names(sel))
	}
}

func TestExternalActionSameRanking(t *testing.T) {
	mod := &ActionDef{Name: "TM_SetRadio", Category: "Mods", Source: "api:TestMod", Description: "Change the car radio station to the one asked for.", Params: `{"station": "the station name"}`}
	acts := append(realActs(t, companionInCar...), mod)
	sel, _, mand, _ := retrieveActions(NPC{ID: "ped-x"}, "ped-x", "player", "switch the radio station to something better", acts, "riding in Jason's car", nil, profStandard)
	if !hasAct(sel, "TM_SetRadio") || !mand["TM_SetRadio"] {
		t.Fatalf("a mod action matching the request is required like a built-in one: %v", names(sel))
	}
}

func TestChangeDestinationOnFoot(t *testing.T) {
	if !strings.Contains(builtinRules["ChangeDestination"], "is_follower == true") {
		t.Fatal("setting your GPS is possible with you on foot too")
	}
}

// (2.2.39) the retrieval settings change the list: a negative lean keeps an action out, a big one puts it in.
func TestRetrievalSettingsApply(t *testing.T) {
	old := C()
	defer updateConfig(func(c *Config) { *c = old })
	r := retrSettings()
	if r.explicit != 3.5 || r.caps[profStandard] != 6 || r.relCut != 0.4 {
		t.Fatalf("defaults: %+v", r)
	}
	updateConfig(func(c *Config) {
		c.RetrWExplicit, c.RetrCapStandard, c.RetrRelativeCut = 5, 9, 2
		c.RetrBias = map[string]float64{"BringFriend": -3}
	})
	r = retrSettings()
	if r.explicit != 5 || r.caps[profStandard] != 9 || r.relCut != 0.4 || r.bias["BringFriend"] != -3 {
		t.Fatalf("settings: %+v (an out-of-range cut goes back to 0.4)", r)
	}
}
