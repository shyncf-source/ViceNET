package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func locoLine(id string, req int, ev, why, to string, extra string) []byte {
	return []byte(fmt.Sprintf(`{"t":"loco","id":%q,"req":%d,"owner":"approach","ev":%q,"why":%q,"d":2,"type":1,"prio":50,"re":1,"to":%q,"x":1,"y":2,"z":3%s}`, id, req, ev, why, to, extra))
}

// 14 + 15: a report from an older walk is stale (not taken over the newer one); a walk's arrival reported twice
// is one arrival event
func TestLocoStaleAndDuplicateArrival(t *testing.T) {
	id := pid('L')
	defer func() { locoMu.Lock(); delete(locoLast, id); locoMu.Unlock() }()
	onLoco(locoLine(id, 5, "started", "", "", `,"indep":1,"arr":1.8,"sx":4,"sy":5,"sz":3,"slot":1`))
	onLoco(locoLine(id, 4, "completed", "", "", ""))
	st := locoNow(id)
	if st.Req != 5 || st.State != "started" || st.Stale != 1 {
		t.Fatalf("a stale report replaced the walk: %+v", st)
	}
	if !st.Independent || st.ArrivalRadius != 1.8 || st.Spot == nil || st.Slot != 1 {
		t.Fatalf("arrival fields: %+v", st)
	}
	ch := subscribeEvents()
	defer unsubscribeEvents(ch)
	onLoco(locoLine(id, 5, "completed", "", "", `,"indep":1,"arr":1.8`))
	onLoco(locoLine(id, 5, "completed", "already there", "", `,"indep":1,"arr":1.8`))
	n := 0
	for done := false; !done; {
		select {
		case e := <-ch:
			if e.Type == "locomotion_completed" && e.Originator == id {
				n++
			}
		case <-time.After(150 * time.Millisecond):
			done = true
		}
	}
	st = locoNow(id)
	if !st.Arrived || !st.Acked || st.Duplicates != 1 {
		t.Fatalf("arrival: %+v", st)
	}
	if n != 1 {
		t.Fatalf("%d arrival events, want 1", n)
	}
	// an ASI restart numbers walks from 1 again: a new "started" is always taken
	onLoco(locoLine(id, 1, "started", "", "", ""))
	if st = locoNow(id); st.Req != 1 || st.State != "started" {
		t.Fatalf("restart: %+v", st)
	}
}

// 16 (diagnostics side): someone who arrived with something still to say shows up as arrived-not-said
func TestLocoDiagnosticsArrivedNotSaid(t *testing.T) {
	id := pid('V')
	s := rcptWorld(t, Ped{ID: id, Human: true, HP: 200, X: 1.5})
	withNPC(id, func(n *NPC) { n.Name = "Vera" })
	key := registerIntent(convIntent{Live: id, Target: "player", Source: "approach", Reason: "warn you about the cops", Required: true, Opening: "(say it)"})
	defer endIntent(id, "cancelled", "test")
	_ = key
	defer func() { locoMu.Lock(); delete(locoLast, id); locoMu.Unlock() }()
	onLoco(locoLine(id, 9, "started", "", s.Player.ID, `,"indep":1,"arr":1.8`))
	onLoco(locoLine(id, 9, "completed", "", s.Player.ID, `,"indep":1,"arr":1.8`))
	locoMu.Lock()
	locoLast[id].At = time.Now().Add(-20 * time.Second)
	locoMu.Unlock()
	mux := http.NewServeMux()
	webLocomotion(mux)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("GET", "/api/v1/locomotion", nil))
	var out struct {
		Walks []struct {
			ID         string   `json:"id"`
			Arrived    bool     `json:"arrival_detected"`
			Acked      bool     `json:"completion_acknowledged"`
			Intent     string   `json:"pending_intent"`
			Mute       bool     `json:"arrived_not_said"`
			TargetDist *float64 `json:"distance_to_target_m"`
			Radius     float64  `json:"arrival_radius_m"`
		} `json:"walks"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err, rr.Body.String())
	}
	for _, w := range out.Walks {
		if w.ID != id {
			continue
		}
		if !w.Arrived || !w.Acked || w.Intent == "" || !w.Mute || w.TargetDist == nil || w.Radius != 1.8 {
			t.Fatalf("%+v", w)
		}
		return
	}
	t.Fatal("walk not listed")
}

// the intent recovery's "standing with you" clock: starts when they're within 4 m, resets when they leave
func TestStandingWithSince(t *testing.T) {
	ci := &convIntent{Live: pid('W')}
	intentMu.Lock()
	defer intentMu.Unlock()
	a := standingWithSince(ci, 3)
	time.Sleep(20 * time.Millisecond)
	if b := standingWithSince(ci, 2); !b.Equal(a) {
		t.Fatal("the clock restarted while they stayed close")
	}
	standingWithSince(ci, 9)
	if c := standingWithSince(ci, 3); !c.After(a) {
		t.Fatal("the clock didn't reset after they left")
	}
	delete(intentNearSince, intentKeyOf(ci.Live))
}
