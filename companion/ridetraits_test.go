package main

import (
	"strings"
	"testing"
)

// Run over once, "hit by a car" again each time the player came back within 60 m.
func TestLateVehMark(t *testing.T) {
	defer lateVehMarks.Store(nil)
	run := func(id string, was, is Ped) bool {
		was.ID, is.ID, was.Human, is.Human = id, id, true, true
		prev, cur := &Snapshot{Peds: []Ped{was}}, &Snapshot{Peds: []Ped{is}}
		noteLateVehMarks(prev, cur)
		trackCombat(cur, map[string]Ped{id: was})
		combatMu.Lock()
		defer combatMu.Unlock()
		st := combats[id]
		delete(combats, id)
		return st != nil && st.Active
	}
	if run("t-late", Ped{HP: 200, X: 62}, Ped{HP: 200, X: 58, Hitv: true}) {
		t.Error("an old mark, read again on coming back")
	}
	if !run("t-hit", Ped{HP: 200, X: 20}, Ped{HP: 170, X: 20, Hitv: true}) {
		t.Error("run over right here")
	}
	if run("t-old", Ped{HP: 200, X: 20, Hitv: true}, Ped{HP: 200, X: 20, Hitv: true}) {
		t.Error("the mark is just there")
	}
}

func TestWhoHitThem(t *testing.T) {
	s := &Snapshot{Peds: []Ped{{ID: "a", Human: true, Hitv: true, X: 5}, {ID: "b", Human: true, Veh: true, Drv: true, Vs: 9, X: 30}}}
	if carMovingBy(s, s.Peds[0]) || hitByRide(s, s.Peds[0]) != "" {
		t.Error("no car near them")
	}
	s.Peds[1].X = 7
	if !carMovingBy(s, s.Peds[0]) {
		t.Error("a car on top of them")
	}
	s = carWith(CarHit{N: 1, K: "p", ID: "man", Sp: 12, Hurt: true})
	if got := hitByRide(s, s.Peds[0]); got != playerName()+"'s car" {
		t.Error(got)
	}
	// a cone at any speed is a jolt and never a crash
	cone := CarHit{N: 1, K: "o", MK: strings.ToLower(modelKeyOf("prop_am_roadcone_02a")), Sp: 40, F: 900}
	if !cone.small(false) || !cone.small(true) || cone.did(carWith(cone)) != "hit a traffic cone" {
		t.Error("cone:", cone.did(carWith(cone)))
	}
}

func TestRideHappened(t *testing.T) {
	for trig, want := range map[string]string{
		"*You're scared: Jason is driving way too fast (86 mph) with you in the car.* You're scared.":                                                         "speed true",
		"*You're shaken: the car you're in just crashed hard into something solid.* You're shaken up.":                                                        "big true",
		"*You're shaken: the car you're in just hit another vehicle.* You're shaken up.":                                                                      "big true",
		"*You're jolted: the car you're in just hit a fence.* It was only a small bump":                                                                       "small true",
		"*You're jolted: the bike you're on just bumped into something solid.* It was":                                                                        "small true",
		"*You're shocked: the bike you're on just hit a man hard.* You're in shock.":                                                                          "person true",
		"*You're shocked: the car you're in just ran over a man who was already lying dead.* You're":                                                          "person true",
		"*You're shaken: another vehicle just ran into the car you're in.* You're shaken up.":                                                                 "big false",
		"*You're shaken: your car just hit something.* You're shaken up.":                                                                                     "big false",
		"*You're shaken: the car you're driving just hit a tree.* You're shaken up.":                                                                          "big false",
		"You're riding in Jason's vehicle, Jason is driving, and this just happened: Jason smashed their vehicle into another vehicle at 61 mph. React to it": "big true",
		// the 20 to 40 mph crash, a run-over and rolling over, as passengersReact tells them
		"You're riding in Jason's vehicle, Jason is driving, and this just happened: Jason crashed their vehicle into another vehicle at 30 mph. React to it right now, to Jason.":                                        "big true",
		"You're riding in Jason's vehicle, Jason is driving, and this just happened: Jason crashed their vehicle into something at 30 mph. React to it right now, to Jason.":                                              "big true",
		"You're riding in Jason's vehicle, Jason is driving, and this just happened: Jason smashed their vehicle at 52 mph. React to it right now, to Jason.":                                                             "big true",
		"You're riding in Jason's vehicle, Jason is driving, and this just happened: Jason crashed their vehicle into a man at 30 mph. React to it right now, to Jason.":                                                  "person true",
		"You're riding in Jason's vehicle, Jason is driving, and this just happened: Jason hit a man with their vehicle. React to it right now, to Jason.":                                                                "person true",
		"You're riding in Jason's vehicle, Jason is driving, and this just happened: Jason's vehicle caught fire. React to it right now, to Jason.":                                                                       " false",
		"You're riding in a car Jason is NOT driving (Jason is a passenger too) and this just happened: Omar smashed the car with Jason in it into a tree at 61 mph. React to it right now. You saw what it was (a tree)": "big true",
		"You're riding in a car Jason is NOT driving (Jason is a passenger too) and this just happened: Omar crashed the car into a tree at 30 mph. React to it right now.":                                               "big true",
		"(You're with Jason and you just saw it: Jason hit a man with their vehicle (they're down). React out loud right now, to Jason.)":                                                                                 "person true",
		// somebody on the sidewalk: "you want out of this car" isn't for them
		"(You just saw it: Jason hit a man with their vehicle (they're down). React out loud right now.)": " false",
		"Jason smashed their vehicle into another vehicle at 61 mph":                                      " false",
		"Jason says to you: \"the car you're in just hit a tree\"":                                        " false",
		"(Shots are being fired right by you.)":                                                           " false",
	} {
		k, d := rideHappened(trig)
		if got := k + map[bool]string{true: " true", false: " false"}[d]; got != want && !(k == "" && want == " false") {
			t.Errorf("%q: %s, want %s", trig, got, want)
		}
	}
}

// Whoever has the wheel is the one who drives too fast.
func TestRideDriver(t *testing.T) {
	s := &Snapshot{Peds: []Ped{{ID: "zz-drv", Human: true, Inpv: true, Veh: true, Drv: true, Vs: 40}, {ID: "zz-ride", Human: true, Inpv: true, Veh: true, Vs: 40}}}
	s.Player.Veh, s.Player.Speed = true, 40
	mood := func(i int) (string, string) { return readGameMood(s, s.Peds[i], &gameMoodState{}, nil, nil) }
	if m, why := mood(0); m != "reckless" || !strings.Contains(why, "you're driving") {
		t.Errorf("at the wheel: %s, %s", m, why)
	}
	if m, why := mood(1); m != "scared" || strings.Contains(why, playerName()) || !strings.HasPrefix(why, npcName("zz-drv")+" is driving way too fast") {
		t.Errorf("beside him: %s, %s", m, why)
	}
	s.Player.Drv, s.Peds = true, s.Peds[1:]
	if m, why := mood(0); m != "scared" || !strings.HasPrefix(why, playerName()+" is driving way too fast") {
		t.Errorf("the player drives: %s, %s", m, why)
	}
	s.Player.Drv = false
	if _, why := mood(0); !strings.HasPrefix(why, "the driver is driving way too fast") {
		t.Errorf("nobody known: %s", why)
	}
}

func TestTraitRide(t *testing.T) {
	who := func(v map[string]int) NPC {
		all := map[string]int{}
		for _, d := range traitDefs {
			all[d.Key] = 0
		}
		for k, x := range v {
			all[k] = x
		}
		return NPC{Key: "vn:t-ride", Name: "Ana", TraitVals: all, TraitsByHand: true}
	}
	fast := "*You're scared: Jason is driving way too fast (86 mph) with you in the car.*"
	racer := who(map[string]int{"reckless_driver": 60, "thrill_seeker": 40})
	wild, careful := traitRideNote(racer, strings.Replace(fast, "scared: Jason is driving way too", "excited: Jason is driving really", 1)), traitRideNote(who(map[string]int{"reckless_driver": -40}), fast)
	if !likesSpeed(racer, 39) || !likesSpeed(racer, 60) || likesSpeed(who(nil), 39) || likesSpeed(who(map[string]int{"reckless_driver": 50}), 60) || likesSpeed(NPC{}, 39) {
		t.Error("who likes it")
	}
	if !strings.Contains(wild, "you love it") || strings.Contains(wild, "slow down") || !strings.Contains(careful, "slow down") {
		t.Errorf("%s\n%s", wild, careful)
	}
	bump := traitRideNote(who(map[string]int{"humorous": 50, "hot_tempered": 40, "materialistic": 30}), "*You're jolted: the car you're in just hit a fence.*")
	if strings.Count(bump, "\n- ") != 2 || !strings.Contains(bump, "small bump") {
		t.Error(bump)
	}
	// not the driver's fault, nobody to blame
	if got := traitRideNote(who(map[string]int{"reckless_driver": -60}), "*You're shaken: another vehicle just ran into the car you're in.*"); got != "" {
		t.Error(got)
	}
	if got := traitRideNote(who(nil), fast); got != "" {
		t.Error(got)
	}
	for _, a := range rideActs {
		if _, ok := traitDef(a.key); !ok || !strings.Contains(" small big person speed rush ", " "+a.on+" ") {
			t.Errorf("%s / %s", a.key, a.on)
		}
	}
}
