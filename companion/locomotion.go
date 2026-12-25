package main

// (2.2.26) The locomotion controller's reports (ViceNet.asi decides how people walk: the game's route planner, one
// request per person with an owner and a priority, staged recovery). Here: its events for triggers and plugins
// (never NPC memory or prompt context), the latest state of each walk for GET /api/v1/locomotion, and a way for
// code here to wait for a walk to end (locoWait).

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

type locoState struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Req      int       `json:"req"`
	Owner    string    `json:"owner"`
	State    string    `json:"state"` // started | completed | failed | suspended | cancelled | recovery | refused
	Why      string    `json:"why,omitempty"`
	D        int       `json:"distance_m"`
	To       string    `json:"to,omitempty"`
	Prio     int       `json:"priority"`
	Re       int       `json:"reassigns"`
	X        float64   `json:"x"`
	Y        float64   `json:"y"`
	Z        float64   `json:"z"`
	At       time.Time `json:"at"`
	Started  time.Time `json:"started"`
	Recovery int       `json:"recoveries"`
	// (2.2.40) arrival (independent walks: everyone but companions)
	Independent   bool        `json:"independent,omitempty"`
	ArrivalRadius float64     `json:"arrival_radius_m,omitempty"`
	Spot          *[3]float64 `json:"standing_spot,omitempty"`
	Slot          int         `json:"slot,omitempty"`
	Speed         float64     `json:"speed,omitempty"`
	Restart       string      `json:"restart_reason,omitempty"`
	Arrived       bool        `json:"arrival_detected"`
	Acked         bool        `json:"completion_acknowledged"`
	Stale         int         `json:"stale_updates_rejected,omitempty"`
	Duplicates    int         `json:"duplicate_arrivals_ignored,omitempty"`
}

var locoStaleTotal, locoDupTotal int

var (
	locoMu    sync.Mutex
	locoLast  = map[string]*locoState{}       // ped id -> the latest
	locoWaits = map[string][]chan locoState{} // ped id -> waiting for the walk to end
)

func onLoco(line []byte) {
	var m struct {
		ID, Owner, Ev, Why, To, Rs   string
		Req, D, Type, Prio, Re, Slot int
		Indep                        int
		X, Y, Z, Arr, Dm, Sx, Sy, Sz float64
		Spd                          float64
	}
	if json.Unmarshal(line, &m) != nil || m.ID == "" {
		return
	}
	now := time.Now()
	locoMu.Lock()
	st := locoLast[m.ID]
	// (2.2.40) a report from an older walk of theirs (a newer one already started) is stale: not taken. A walk's
	// arrival reported twice counts once.
	if st != nil && m.Req < st.Req && m.Ev != "started" && now.Sub(st.Started) < 10*time.Minute {
		st.Stale++
		locoStaleTotal++
		locoMu.Unlock()
		return
	}
	if st != nil && m.Req == st.Req && m.Ev == "completed" && st.State == "completed" {
		st.Duplicates++
		locoDupTotal++
		locoMu.Unlock()
		return
	}
	if st == nil || st.Req != m.Req || m.Ev == "started" { // a new walk (ViceNet.asi numbers them from 1 again after a restart)
		old := st
		st = &locoState{ID: m.ID, Req: m.Req, Started: now}
		if old != nil {
			st.Stale, st.Duplicates = old.Stale, old.Duplicates
		}
		locoLast[m.ID] = st
	}
	st.Name, st.Owner, st.State, st.Why, st.D, st.To, st.Prio, st.Re, st.X, st.Y, st.Z, st.At = npcName(m.ID), m.Owner, m.Ev, m.Why, m.D, m.To, m.Prio, m.Re, m.X, m.Y, m.Z, now
	if m.Indep != 0 {
		st.Independent, st.ArrivalRadius, st.Slot, st.Speed = true, m.Arr, m.Slot, m.Spd
		if m.Sx != 0 || m.Sy != 0 {
			st.Spot = &[3]float64{m.Sx, m.Sy, m.Sz}
		}
		if m.Rs != "" {
			st.Restart = m.Rs
		}
	}
	if m.Ev == "completed" {
		st.Arrived, st.Acked = true, true
	}
	if m.Ev == "recovery" {
		st.Recovery++
	}
	var wake []chan locoState
	if m.Ev == "completed" || m.Ev == "failed" || m.Ev == "cancelled" || m.Ev == "suspended" {
		wake = locoWaits[m.ID]
		delete(locoWaits, m.ID)
	}
	snap := *st
	if len(locoLast) > 200 { // only recent ones are kept
		for k, v := range locoLast {
			if now.Sub(v.At) > 10*time.Minute {
				delete(locoLast, k)
			}
		}
	}
	locoMu.Unlock()
	for _, c := range wake {
		select {
		case c <- snap:
		default:
		}
	}
	navOnLoco(m.ID, m.Req, m.Owner, m.Ev, m.Why) // (2.2.38) independent trips (never a companion's)
	ev := map[string]string{"started": "locomotion_started", "completed": "locomotion_completed", "failed": "locomotion_failed",
		"suspended": "locomotion_suspended", "recovery": "locomotion_recovery_started", "refused": "locomotion_target_unreachable"}[m.Ev]
	where := "a spot"
	if m.To != "" {
		where = npcName(m.To)
	}
	text := fmt.Sprintf("%s: walk to %s (%s) %s", npcName(m.ID), where, m.Owner, m.Ev)
	if m.Why != "" {
		text += ": " + m.Why
	}
	if m.Ev == "failed" || m.Ev == "recovery" {
		docWrite("loco", text)
	}
	if ev != "" {
		emitEvent(ev, map[string]any{"owner": m.Owner, "why": m.Why, "distance": m.D}, m.ID, m.To, EmitOpts{Text: text, Importance: 1})
	}
}

// locoWait: until the walk that person is on ends (arrived, failed, taken over), or the timeout. ok=false: timed out.
func locoWait(id string, timeout time.Duration) (locoState, bool) {
	c := make(chan locoState, 1)
	locoMu.Lock()
	locoWaits[id] = append(locoWaits[id], c)
	locoMu.Unlock()
	select {
	case st := <-c:
		return st, true
	case <-time.After(timeout):
		locoMu.Lock()
		l := locoWaits[id]
		for i, x := range l {
			if x == c {
				locoWaits[id] = append(l[:i:i], l[i+1:]...)
				break
			}
		}
		locoMu.Unlock()
		return locoState{}, false
	}
}

// locoNow: the latest report on that person's walk (State "" when none).
func locoNow(id string) locoState {
	locoMu.Lock()
	defer locoMu.Unlock()
	if st := locoLast[id]; st != nil {
		return *st
	}
	return locoState{}
}

func webLocomotion(mux *http.ServeMux) {
	// (2.2.36) conversation intents (why someone came over, and whether it's been said), outfit transactions, and
	// settling a quest payment left uncertain
	mux.HandleFunc("GET /api/v1/context/reports", func(w http.ResponseWriter, r *http.Request) { // (2.2.37)
		l := ctxReportsCopy()
		var est, act []int
		for _, x := range l {
			est = append(est, x.Estimated)
			if x.ActualTokens > 0 {
				act = append(act, x.ActualTokens)
			}
		}
		writeJSON(w, map[string]any{"reports": l, "median_estimated": medianInt(est), "median_actual": medianInt(act), "optimization_on": C().CtxOptimize,
			"role_failures": roleFailures(), "by_role": callSummary(0)["by_role"]}) // (2.2.38) cost by job, IntelEngine failures
	})
	mux.HandleFunc("GET /api/v1/clothing/slots", func(w http.ResponseWriter, r *http.Request) { // (2.2.39)
		loadItemSlots()
		out := metaStatus()
		out["slot_names"] = slotNames
		if id := r.URL.Query().Get("item"); id != "" {
			out["item_slots"] = slotNamesOf(id)
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("GET /api/v1/dialogue/routing", func(w http.ResponseWriter, r *http.Request) { // (2.2.39)
		writeJSON(w, map[string]any{"routes": routeRecords(), "notes": talkRouteLog()})
	})
	mux.HandleFunc("GET /api/v1/combat", func(w http.ResponseWriter, r *http.Request) { // (2.2.39)
		var people []map[string]any
		if s := currentWorld(); s != nil {
			for _, p := range s.Peds {
				if !p.Human || p.Dead || s.distToPlayer(p) > 60 {
					continue
				}
				prot, _ := friendlyProtected(p.ID)
				if !(p.Combat || p.Flee || p.Cow || prot || vnFighting(p.ID) || hasContact(p.ID)) {
					continue
				}
				people = append(people, combatDiag(s, p))
			}
		}
		writeJSON(w, map[string]any{"people": people, "events": combatEvents()})
	})
	mux.HandleFunc("GET /api/v1/memory/attribution", func(w http.ResponseWriter, r *http.Request) { // (2.2.39)
		out := map[string]any{"fixes": attributionFixes()}
		if q := strings.TrimSpace(r.URL.Query().Get("npc")); q != "" {
			id := q
			if n, ok := apiPerson(q); ok {
				id = firstNonEmpty(n.Key, n.ID)
			}
			key := memKey(id)
			memMu.Lock()
			var ms []map[string]any
			for _, m := range memories[firstNonEmpty(key, id)] {
				if len(m.Facts) == 0 && m.Invalid == "" {
					continue
				}
				var facts []map[string]any
				for _, f := range m.Facts {
					facts = append(facts, map[string]any{"event_id": f.EventID, "type": f.Type, "initiator": actorLabelOr(f.Initiator), "recipient": actorLabelOr(f.Recipient),
						"subject": actorLabelOr(f.Subject), "executor": actorLabelOr(f.Executor), "witnesses": len(f.Witnesses), "said": f.Utterance, "text": f.Text, "outcome": f.Outcome,
						"as_given": renderFact(f, entOf(m.Actor))})
				}
				ms = append(ms, map[string]any{"id": m.ID, "time": m.Time, "summary": m.Content, "invalid": m.Invalid, "events": m.Events, "facts": facts})
			}
			memMu.Unlock()
			out["memories"] = ms
			out["context"] = recallMemories(id, "", 6) // what a line of theirs would be given
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("GET /api/v1/navigation/tasks", func(w http.ResponseWriter, r *http.Request) { // (2.2.38)
		l := navTaskList()
		sort.Slice(l, func(i, j int) bool { return l[i].LastTry.After(l[j].LastTry) })
		writeJSON(w, map[string]any{"tasks": l})
	})
	mux.HandleFunc("GET /api/v1/intents", func(w http.ResponseWriter, r *http.Request) {
		l, lg := intentSnapshot()
		sort.Slice(l, func(i, j int) bool { return l[i].Created.After(l[j].Created) })
		writeJSON(w, map[string]any{"intents": l, "log": lg})
	})
	mux.HandleFunc("GET /api/v1/outfits/transactions", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"log": outfitTxRecent()})
	})
	mux.HandleFunc("POST /api/v1/quests/{id}/transactions/{oid}", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Status string `json:"status"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.Status != "completed" && in.Status != "failed" {
			http.Error(w, "status: completed (it went through) or failed (it didn't: it can be tried again)", 400)
			return
		}
		t, ok := questTxn(r.PathValue("id"), r.PathValue("oid"))
		if !ok {
			http.Error(w, "no transaction for that step", 404)
			return
		}
		if in.Status == "failed" {
			questMu.Lock()
			if q := questByID[t.QuestID]; q != nil {
				var keep []QuestTransaction
				for _, x := range q.Transactions {
					if x.ObjectiveID != t.ObjectiveID {
						keep = append(keep, x)
					}
				}
				q.Transactions = keep
				saveQuestsLocked()
			}
			questMu.Unlock()
		} else {
			t.Status = "completed"
			putTxn(t)
		}
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /api/v1/locomotion", func(w http.ResponseWriter, r *http.Request) {
		locoMu.Lock()
		var out []locoState
		for _, v := range locoLast {
			out = append(out, *v)
		}
		stale, dup := locoStaleTotal, locoDupTotal
		locoMu.Unlock()
		sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
		// (2.2.40) live distances, why someone hasn't stopped, and whether they arrived with something still unsaid
		type walkView struct {
			locoState
			TargetDist  *float64 `json:"distance_to_target_m,omitempty"`
			SpotDist    *float64 `json:"distance_to_spot_m,omitempty"`
			NotStopped  string   `json:"not_stopped_why,omitempty"`
			Intent      string   `json:"pending_intent,omitempty"`
			ArrivedMute bool     `json:"arrived_not_said"`
		}
		var views []walkView
		ws := currentWorld()
		for _, v := range out {
			wv := walkView{locoState: v}
			if ws != nil {
				if p, ok := ws.ped(v.ID); ok {
					tx, ty, tz, have := v.X, v.Y, v.Z, true
					if v.To != "" {
						if v.To == ws.Player.ID {
							tx, ty, tz = ws.Player.X, ws.Player.Y, ws.Player.Z
						} else if t, ok := ws.ped(v.To); ok {
							tx, ty, tz = t.X, t.Y, t.Z
						} else {
							have = false
						}
					}
					if have {
						d := math.Round(math.Hypot(p.X-tx, p.Y-ty)*10) / 10
						wv.TargetDist = &d
						if v.State == "started" || v.State == "recovery" {
							switch {
							case math.Abs(p.Z-tz) > 1.6:
								wv.NotStopped = "on another floor than where they're going"
							case v.ArrivalRadius > 0 && d > v.ArrivalRadius:
								wv.NotStopped = fmt.Sprintf("still %.1f m off (arrives within %.1f m)", d, v.ArrivalRadius)
							default:
								wv.NotStopped = "within range: the arrival check runs next tick (or no clear line to them)"
							}
						}
					}
					if v.Spot != nil {
						d := math.Round(math.Hypot(p.X-v.Spot[0], p.Y-v.Spot[1])*10) / 10
						wv.SpotDist = &d
					}
				}
			}
			tgt := "player"
			if v.To != "" && (ws == nil || v.To != ws.Player.ID) {
				tgt = v.To
			}
			if ci, ok := openIntent(v.ID); ok && ci.DeliveredAt.IsZero() && (ci.Target == tgt || ci.Target == "player" && tgt == "player") {
				wv.Intent = firstNonEmpty(ci.Reason, ci.Topic, ci.Source) + " (" + ci.State + ")"
				wv.ArrivedMute = v.State == "completed" && time.Since(v.At) > 10*time.Second
			}
			views = append(views, wv)
		}
		compNavMu.Lock()
		var cn []compNavState
		for _, v := range compNav {
			if time.Since(v.At) < 2*time.Minute {
				cn = append(cn, *v)
			}
		}
		compNavMu.Unlock()
		sort.Slice(cn, func(i, j int) bool { return cn[i].Name < cn[j].Name })
		writeJSON(w, map[string]any{"walks": views, "stale_updates_rejected": stale, "duplicate_arrivals_ignored": dup, "companions": cn, "introductions": introSnapshot(), "routing": talkRouteLog(), "routes": routeRecords()})
	})
}

// (2.2.35) companions on foot: the nav mode ViceNet.asi reports for each (FormationFollow, NativeRouteFollow,
// BreadcrumbRoute, NarrowPassage, Recovering, Arrived...), how far from you and from their formation spot,
// whether something is between you, the recovery step.
type compNavState struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Mode     string    `json:"mode"`
	DistM    float64   `json:"distance_m"`
	SpotM    float64   `json:"to_spot_m"`
	Blocked  bool      `json:"separated"`
	Stuck    int       `json:"recovery_step"`
	Single   bool      `json:"single_file"`
	Trail    bool      `json:"on_your_path"`
	Since    time.Time `json:"mode_since"`
	At       time.Time `json:"at"`
	PrevMode string    `json:"previous_mode,omitempty"`
}

var (
	compNavMu sync.Mutex
	compNav   = map[string]*compNavState{}
)

func onCompNav(line []byte) {
	var m struct {
		ID, Mode                               string
		D10, Spot10, Sep, Stuck, Single, Trail int
	}
	if json.Unmarshal(line, &m) != nil || m.ID == "" {
		return
	}
	now := time.Now()
	compNavMu.Lock()
	defer compNavMu.Unlock()
	st := compNav[m.ID]
	if st == nil {
		st = &compNavState{ID: m.ID, Since: now}
		compNav[m.ID] = st
	}
	if st.Mode != m.Mode {
		st.PrevMode, st.Since = st.Mode, now
	}
	st.Name, st.Mode, st.DistM, st.SpotM, st.Blocked, st.Stuck, st.Single, st.Trail, st.At = npcName(m.ID), m.Mode, float64(m.D10)/10, float64(m.Spot10)/10, m.Sep != 0, m.Stuck, m.Single != 0, m.Trail != 0, now
}
