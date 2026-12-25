package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func carWith(hits ...CarHit) *Snapshot {
	if hits == nil {
		hits = []CarHit{}
	}
	return &Snapshot{Player: Player{Veh: true, Drv: true, Speed: 12, Chits: hits},
		Peds: []Ped{{ID: "man", Human: true, Male: true, HP: 77, X: 3}, {ID: "rider", Human: true, Veh: true, Inpv: true, HP: 200}}}
}

// The hits measured in game on 25 December (mod-work/carhit-probe).
func TestCarHitFeltAndTold(t *testing.T) {
	o := func(name string, sp, f float64) CarHit {
		return CarHit{N: 1, K: "o", MK: strings.ToLower(modelKeyOf(name)), Sp: sp, F: f}
	}
	rider := Ped{ID: "rider", Veh: true, Inpv: true}
	for what, c := range map[string]struct {
		h    CarHit
		want string // "" = nobody says a word
	}{
		"a parked car, gently":    {CarHit{N: 1, K: "v", Sp: 4.9, F: 7482}, "the car you're in just bumped into another vehicle"},
		"a car leaning on a car":  {CarHit{N: 1, K: "v", Sp: 0.1, F: 40}, ""},
		"rammed while parked":     {CarHit{N: 1, K: "v", Sp: 0, F: 6000}, "another vehicle just ran into the car you're in"},
		"the barrier at 38 m/s":   {CarHit{N: 1, K: "f", Sp: 38, F: 14978}, "the car you're in just crashed hard into something solid"},
		"brushing a wall":         {CarHit{N: 1, K: "f", Sp: 3, F: 90}, ""},
		"plastic chair":           {o("prop_am_rub_chair_plastic_01a", 6, 53), ""},
		"trash can":               {o("prop_am_bin_15a", 8, 503), "the car you're in just hit a trash can"},
		"cone":                    {o("prop_am_roadcone_02a", 8, 1), ""},
		"barrel, lightly":         {o("prop_am_barrel_metal_01a", 8, 129), ""},
		"dumpster":                {CarHit{N: 1, K: "o", MK: "27BB776002B3A4F6", Sp: 8, F: 2107}, "the car you're in just hit a dumpster"},
		"a fence not in the list": {CarHit{N: 1, K: "o", MK: "97A34D8C4C875426", Sp: 8, F: 9312}, "the car you're in just hit some object"},
		"a cigarette end":         {o("prop_am_cigarette_01a", 15.7, 85), ""},
		"a man, slowly, unhurt":   {CarHit{N: 1, K: "p", ID: "man", Sp: 4, F: 33}, "the car you're in just bumped into a man"},
		"a man, run over":         {CarHit{N: 1, K: "p", ID: "man", Sp: 4.9, Hurt: true}, "the car you're in just hit a man"},
		"a man at 22 m/s":         {CarHit{N: 1, K: "p", ID: "man", Sp: 22, Hurt: true}, "the car you're in just hit a man hard"},
		"someone gone since":      {CarHit{N: 1, K: "p", ID: "x", Sp: 22, Hurt: true}, "the car you're in just hit a person hard"},
		"a body in the road":      {CarHit{N: 1, K: "p", ID: "man", Sp: 9, Dead: true}, "the car you're in just ran over a man who was already lying dead"},
		"somebody leaning on it":  {CarHit{N: 1, K: "p", ID: "man", Sp: 0.2}, ""},
		"a kind nobody has yet":   {CarHit{N: 1, K: "z", Sp: 22, F: 9999}, ""},
	} {
		s := carWith(c.h)
		got := ""
		if h, _, ok := carHitNow(s, 0); ok {
			got = carHitInside(s, rider, h)
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", what, got, c.want)
		}
		if carTouched(s, rider) != (c.want != "") {
			t.Errorf("%s: carTouched", what)
		}
	}
}

func TestCarHitProps(t *testing.T) {
	m := carHitProps()
	if len(m) < 3500 {
		t.Fatal(len(m))
	}
	if (CarHit{K: "o", MK: "27bb776002b3a4f6"}).unnamed() != "" || (CarHit{K: "o", MK: "97a34d8c4c875426"}).unnamed() != "97A34D8C4C875426" || (CarHit{K: "f"}).unnamed() != "" {
		t.Fatal("unnamed")
	}
	if p := m["27BB776002B3A4F6"]; p.noun != "a dumpster" || p.light { // read in game: prop_am_dumpster_02c
		t.Fatal(p)
	}
}

func TestCarHitPersonFirst(t *testing.T) {
	s := carWith(CarHit{N: 5, K: "f", Sp: 20, F: 15000}, CarHit{N: 3, K: "p", ID: "man", Sp: 20, Hurt: true}, CarHit{N: 4, K: "v", Sp: 20, F: 9000})
	h, last, ok := carHitNow(s, 0)
	if !ok || h.K != "p" || last != 5 {
		t.Fatal(h, last, ok)
	}
	if _, _, ok := carHitNow(s, last); ok {
		t.Fatal("told twice")
	}
	if got := crashInto(s); got != " into a man" {
		t.Fatal(got)
	}
}

func TestCarHitMood(t *testing.T) {
	now := time.Now()
	run := func(s *Snapshot, p Ped, st *gameMoodState) string {
		st.noteCarHits(s, p, now)
		m, why := readGameMood(s, p, st, nil, nil)
		return m + "|" + why
	}
	rider := carWith().Peds[1]
	rider.Vc = true // the game's bare flag: a curb
	if got := run(carWith(), rider, &gameMoodState{}); strings.Contains(got, "car") {
		t.Error("a curb:", got)
	}
	run1 := CarHit{N: 9, K: "p", ID: "man", Sp: 9, Hurt: true}
	if got := run(carWith(run1), rider, &gameMoodState{}); got != "shocked|the car you're in just hit a man" {
		t.Error(got)
	}
	if got := run(carWith(CarHit{N: 9, K: "v", Sp: 9, F: 7000}), rider, &gameMoodState{}); got != "shaken|the car you're in just hit another vehicle" {
		t.Error(got)
	}
	man := carWith().Peds[0]
	if got := run(carWith(run1), man, &gameMoodState{}); got != "shocked|"+playerName()+"'s car just hit you" {
		t.Error(got)
	}
	// already told
	if got := run(carWith(run1), man, &gameMoodState{hitN: 9}); strings.Contains(got, "hit you") {
		t.Error(got)
	}
	// "a car just hit you" to someone sitting in one
	if got := run(carWith(), rider, &gameMoodState{hitvAt: now}); strings.Contains(got, "hit you") {
		t.Error(got)
	}
	// an older plugin: as before
	old := carWith()
	old.Player.Chits = nil
	if got := run(old, rider, &gameMoodState{vcAt: now}); got != "shaken|your car just hit something" {
		t.Error(got)
	}
	if !carTouched(old, rider) {
		t.Error("older plugin: the flag")
	}
}

func TestPlayerCarHit(t *testing.T) {
	touch := CarHit{N: 9, K: "p", ID: "man", Sp: 9}
	hurt := touch
	hurt.Hurt = true
	again := hurt
	again.N = 12
	man := carWith().Peds[0] // Dmg never set
	for what, c := range map[string]struct {
		prev, cur      *Snapshot
		touched, first bool
	}{
		"nothing":            {carWith(), carWith(), false, false},
		"touched, not hurt":  {carWith(), carWith(touch), false, false},
		"hurt at once":       {carWith(), carWith(hurt), true, true},
		"hurt a moment on":   {carWith(touch), carWith(hurt), true, true},
		"still the same one": {carWith(hurt), carWith(hurt), true, false},
		"a second run-over":  {carWith(hurt), carWith(hurt, again), true, true},
	} {
		touched, first := playerCarHit(c.prev, c.cur, man)
		if touched != c.touched || first != c.first {
			t.Error(what, touched, first)
		}
		if got := playerRanOver(c.prev, c.cur, man, man); got != c.touched {
			t.Error(what, "ran over:", got)
		}
	}
	riding := carWith(hurt)
	riding.Player.Drv = false
	if playerRanOver(carWith(), riding, man, man) || !strings.Contains(hitByCar(riding, man), "is riding in") {
		t.Error("riding along:", hitByCar(riding, man))
	}
	if !runOverNew("t-ro") || runOverNew("t-ro") {
		t.Error("the same run-over twice")
	}
}

func TestCarHitsJSON(t *testing.T) {
	var s Snapshot
	if err := json.Unmarshal([]byte(`{"player":{"veh":true,"chits":[]}}`), &s); err != nil || !carHitsKnown(&s) {
		t.Fatal(err, "an empty list is a plugin that knows")
	}
	s = Snapshot{}
	if json.Unmarshal([]byte(`{"player":{"veh":true}}`), &s); carHitsKnown(&s) {
		t.Fatal("no list: an older plugin")
	}
	raw := `{"player":{"chits":[{"n":812345678,"k":"p","id":"00ab","sp":15.70,"f":33.00,"hurt":true},{"n":812345679,"k":"o","mk":"27bb776002b3a4f6","sp":8.00,"f":2107.00}]}}`
	if err := json.Unmarshal([]byte(raw), &s); err != nil || len(s.Player.Chits) != 2 || !s.Player.Chits[0].Hurt || s.Player.Chits[1].what(&s) != "a dumpster" {
		t.Fatal(err, s.Player.Chits)
	}
}

// Someone on the back of the player's bike: told of "the car you're in", and "What the hell was that?!".
func TestCarHitOnBike(t *testing.T) {
	hit := CarHit{N: 1, K: "v", Sp: 22, F: 9000}
	s := carWith(hit)
	rider := s.Peds[1]
	if playerOnBike(s) || playerRide(s) != "car" {
		t.Fatal("a car")
	}
	for _, cls := range []int{8, 13} {
		c := cls
		s.Player.VInfo = &VehInfo{Cls: &c}
		got := carHitInside(s, rider, hit)
		if got != "the bike you're on just crashed hard into another vehicle" {
			t.Error(cls, got)
		}
	}
	if got := carHitVictim(s); got != playerName()+"'s bike just hit you" {
		t.Error(got)
	}
	s.Player.Drv = false
	if got := carHitVictim(s); got != "the bike "+playerName()+" is riding on just hit you" {
		t.Error(got)
	}
	rider.Drv = true
	if got := carHitInside(s, rider, hit); got != "the bike you're riding just crashed hard into another vehicle" {
		t.Error(got)
	}
	s.Player.VInfo = nil
	s.Peds[1].Bike = true
	if !playerOnBike(s) {
		t.Error("a rider on it says so too")
	}
}

func TestCrashSeenNote(t *testing.T) {
	s := carWith(CarHit{N: 1, K: "v", Sp: 22, F: 9000})
	if n := crashSeenNote(s, "Jason smashed their vehicle into another vehicle at 49 mph"); !strings.Contains(n, "(another vehicle)") || !strings.Contains(n, "don't ask") {
		t.Error(n)
	}
	if n := crashSeenNote(s, "Jason did a burnout, tires screaming"); n != "" {
		t.Error("nothing to do with it:", n)
	}
	if n := crashSeenNote(carWith(), "Jason crashed their vehicle into something at 30 mph"); n != "" {
		t.Error("not known what it was:", n)
	}
}

// A trash can hit on the bike: gasping for breath, told she was frightened.
func TestSmallCarHit(t *testing.T) {
	can := strings.ToLower(modelKeyOf("prop_am_bin_15a"))
	for what, c := range map[string]struct {
		h         CarHit
		car, bike bool
	}{
		"a trash can":               {CarHit{K: "o", MK: can, Sp: 12, F: 503}, true, true},
		"a trash can, fast":         {CarHit{K: "o", MK: can, Sp: 20, F: 1500}, true, false},
		"a trash can, very fast":    {CarHit{K: "o", MK: can, Sp: 30, F: 2500}, false, false},
		"a fence":                   {CarHit{K: "o", Sp: 8, F: 9312}, true, false},
		"stopped dead by something": {CarHit{K: "o", Sp: 14, F: 20000}, false, false},
		"a parked car, gently":      {CarHit{K: "v", Sp: 4.9, F: 7482}, true, true},
		"a car at speed":            {CarHit{K: "v", Sp: 12, F: 15000}, false, false},
		"rammed standing still":     {CarHit{K: "v", Sp: 0, F: 6000}, false, false},
		"a wall, parking":           {CarHit{K: "f", Sp: 3, F: 900}, true, true},
		"the barrier":               {CarHit{K: "f", Sp: 38, F: 14978}, false, false},
		"a person, however gently":  {CarHit{K: "p", Sp: 3, F: 33}, false, false},
	} {
		if c.h.small(false) != c.car || c.h.small(true) != c.bike {
			t.Error(what, c.h.small(false), c.h.small(true))
		}
	}

	now := time.Now()
	s := carWith(CarHit{N: 5, K: "o", MK: can, Sp: 12, F: 503})
	s.Peds[1].Bike = true
	st := &gameMoodState{}
	st.noteCarHits(s, s.Peds[1], now)
	m, why := readGameMood(s, s.Peds[1], st, nil, nil)
	if m != "jolted" || why != "the bike you're on just hit a trash can" {
		t.Fatal(m, why)
	}
	// a real one right after it is no small bump, and the other way round
	s.Player.Chits = append(s.Player.Chits, CarHit{N: 6, K: "v", Sp: 22, F: 9000})
	st.noteCarHits(s, s.Peds[1], now)
	if m, _ := readGameMood(s, s.Peds[1], st, nil, nil); m != "shaken" {
		t.Fatal(m)
	}
	s.Player.Chits = append(s.Player.Chits, CarHit{N: 7, K: "o", MK: can, Sp: 6, F: 503})
	st.noteCarHits(s, s.Peds[1], now.Add(time.Second))
	if m, w := readGameMood(s, s.Peds[1], st, nil, nil); m != "shaken" || !strings.Contains(w, "another vehicle") || st.hitN != 7 {
		t.Fatal("the crash is forgotten over what they bounced into:", m, w, st.hitN)
	}
	s.Player.Chits = append(s.Player.Chits, CarHit{N: 8, K: "o", MK: can, Sp: 6, F: 503})
	st.noteCarHits(s, s.Peds[1], now.Add(carHitFresh+time.Second))
	if !st.vcSmall {
		t.Fatal("long after it, a bump is a bump")
	}
	if got := (CarHit{K: "o", MK: can, Sp: 20, F: 1500}).did(carWith()); got != "hit a trash can" {
		t.Error(got)
	}

	// what the AI is told: no fear
	gmoodMu.Lock()
	gmoods["t-jolt"] = &gameMoodState{mood: "jolted", why: why, since: now}
	gmoodMu.Unlock()
	defer func() { gmoodMu.Lock(); delete(gmoods, "t-jolt"); gmoodMu.Unlock() }()
	n := strings.Join(gameMoodNote("t-jolt"), " ")
	if !strings.Contains(n, "small bump") || !strings.Contains(n, "not scared") || strings.Contains(n, "Don't act calm") {
		t.Error(n)
	}
	found := false
	for _, tr := range exampleTriggers {
		found = found || tr.Name == "vicenet_mood_jolted"
	}
	if !found {
		t.Error("no line for it")
	}
}

// Alone in the car, "some object" at 44 mph left no model in the log.
func TestUnnamedHits(t *testing.T) {
	tree := CarHit{N: 7, K: "o", MK: "97a34d8c4c875426", Sp: 19.7, F: 9000}
	at := func(hits ...CarHit) *Snapshot { // nobody else around
		return &Snapshot{Player: Player{X: 12, Y: -3.5, Z: 4, Veh: true, Drv: true, Chits: hits}}
	}
	got := unnamedHits(at(), at(tree))
	if len(got) != 1 || !strings.Contains(got[0], "model 97A34D8C4C875426, 19.7 m/s, strength 9000, near 12.0, -3.5, 4.0") {
		t.Error("alone:", got)
	}
	if got := unnamedHits(nil, at(tree)); len(got) != 1 {
		t.Error("the first reading:", got)
	}
	if got := unnamedHits(at(tree), at(tree)); got != nil {
		t.Error("the same hit twice:", got)
	}
	again := tree
	again.N = 8
	if got := unnamedHits(at(tree), at(tree, again)); len(got) != 1 {
		t.Error("another hit:", got)
	}
	litter := CarHit{N: 9, K: "o", MK: "97a34d8c4c875426", Sp: 19, F: 40}
	if got := unnamedHits(at(), at(litter, CarHit{N: 10, K: "f", Sp: 20, F: 9000}, CarHit{N: 11, K: "o", MK: "27bb776002b3a4f6", Sp: 20, F: 9000})); got != nil {
		t.Error("litter, a wall, a dumpster:", got)
	}
	if unnamedHits(at(tree), nil) != nil {
		t.Error("no reading")
	}
}

func TestCarHitFelt(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		what  string
		speed float64
		moved time.Time
		want  bool
	}{
		{"parked, never driven", 0, time.Time{}, false},
		{"parked for a minute, someone leans on it", 0.1, now.Add(-time.Minute), false},
		{"crashed to a dead stop", 0, now.Add(-time.Second), true},
		{"scraped along at speed", 14, now, true},
		{"parked and rammed", 4, time.Time{}, true},
	} {
		if got := carHitFelt(c.speed, c.moved, now); got != c.want {
			t.Errorf("%s: %v, want %v", c.what, got, c.want)
		}
	}
}
