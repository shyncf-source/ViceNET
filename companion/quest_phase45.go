package main

// (2.2.10) Quests, phases 4 and 5: fights, cars, things and money. Each one is checked against the game (who's
// down or dead, the car you're driving and its health, the wanted level, the money that moves), and whatever
// a step needs that isn't there yet is made for it: the people to fight (out of your sight, then they come for
// you), the car (parked at the place), a person to brawl or beat (brought, then they square up).
//
// Phase 4: ProtectNPC, DefeatNPC, DefeatHostiles, SurviveEncounter, LoseWantedLevel, CompleteBrawl,
//          AcquireVehicle, DeliverVehicle, ProtectVehicle, KeepVehicleIntact.
// Phase 5: AcquireItem, DeliverItem, CollectMoney, TransferMoney.
//
// Items: the game has no way here to put an object in the world, so a quest item is handed over in person: the
// person gives it to you (or takes it from you) when you meet and talk, and ViceNet keeps it in the quest's
// inventory (shown on the card and the dashboard). Money is real: it moves in the game's wallet / bank.

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"regexp"
	"strings"
	"sync"
	"time"
)

// step4 state, per step (off the quest lock, like qSigs).
type step4 struct {
	Hostiles []string // their ped ids
	Spawned  bool
	Hostile  bool // the step's person was turned on you (DefeatNPC / CompleteBrawl)
	Veh      string
	VehX     float64
	VehY     float64
	VehZ     float64
	WantedHi bool
	ClearAt  time.Time
	Shot     bool // CompleteBrawl: you used a gun
	MinHP    float64
	Paid     bool
	Paying   bool
	PayShort bool
	Given    bool
	Started  time.Time
	spawning bool
}

var (
	st4Mu sync.Mutex
	st4   = map[string]*step4{}
	// the quest's car (AcquireVehicle -> DeliverVehicle etc.), per quest
	questVeh = map[string]struct {
		ID, MK  string
		X, Y, Z float64
	}{}
	questItems = map[string][]string{} // quest id -> the items you're carrying for it
)

func st4Of(q *Quest, o *QuestObjective) *step4 {
	st4Mu.Lock()
	defer st4Mu.Unlock()
	k := q.ID + "/" + o.ID
	if st4[k] == nil {
		st4[k] = &step4{Started: time.Now()}
	}
	return st4[k]
}

func st4Read(q *Quest, o *QuestObjective) step4 {
	x := st4Of(q, o)
	st4Mu.Lock()
	defer st4Mu.Unlock()
	return *x
}

func st4Set(q *Quest, o *QuestObjective, f func(*step4)) {
	x := st4Of(q, o)
	st4Mu.Lock()
	f(x)
	st4Mu.Unlock()
}

// stepPlace: the step's location, else where you are now.
func stepPlace(q *Quest, o *QuestObjective, s *Snapshot) (float64, float64, float64, string) {
	if l := q.Locations[pStr(o, "locationKey")]; l != nil && l.Resolved {
		return l.X, l.Y, l.Z, l.Label
	}
	return s.Player.X, s.Player.Y, s.Player.Z, "here"
}

// spawnStepHostiles: the step's enemies, made out of your sight near the place, armed (or fists up), and sent
// at their target (you, or the person you're protecting). Off the quest lock.
func spawnStepHostiles(q Quest, o QuestObjective, target string) {
	s := currentWorld()
	if s == nil {
		return
	}
	x, y, z, label := stepPlace(&q, &o, s)
	n := int(pNum(&o, "count", 3))
	if n < 1 {
		n = 1
	}
	if n > 6 {
		n = 6
	}
	style := pStr(&o, "style")
	if style != "fists" && style != "gun" {
		style = "fists"
		if rand.Intn(100) < C().HostileGunPct {
			style = "gun"
		}
	}
	models := bizModels(firstNonEmpty(pStr(&o, "kind"), "rival_crew"))
	if len(models) == 0 {
		return
	}
	who := firstNonEmpty(pStr(&o, "who"), "a crew")
	var ids []string
	for i := 0; i < n; i++ {
		px, py, pz, _, ok := spawnSpotFor(s, &QuestLocation{X: x, Y: y, Z: z, Resolved: true, Label: label})
		if !ok {
			continue
		}
		id, err := spawnPedAt(models[rand.Intn(len(models))], px, py, pz+0.3, rand.Float64()*360)
		if err != nil {
			continue
		}
		keepAlive(id)
		markAggressor(id, target, fmt.Sprintf("you're %s; %s", who, firstNonEmpty(q.Summary, q.Title)))
		armForStyle(id, style)
		t := target
		if t == "player" {
			t = noID
		}
		sendCmd("ACT", crewAttackAct(id), id, t, "")
		go pressAttack(id, target)
		addMemory(id, fmt.Sprintf("You're %s. You came for %s at %s.", who, npcName(target), label))
		ids = append(ids, id)
	}
	st4Set(&q, &o, func(x *step4) { x.Hostiles, x.Spawned, x.spawning = ids, true, false })
	docWrite("quests", fmt.Sprintf("%s: %d of %s come at %s near %s (%s)", q.Title, len(ids), who, npcName(target), label, style))
}

// hostilesDown: all of them dead, knocked out, gone from the world or fled 150 m off.
func hostilesDown(s *Snapshot, ids []string) (left int) {
	for _, id := range ids {
		p, ok := s.ped(id)
		if !ok || p.Dead || p.Down || unconscious(p) || s.distToPlayer(p) > 150 {
			continue
		}
		left++
	}
	return left
}

// startHostiles: when you're within 120 m of the place, they come (once).
func startHostiles(q *Quest, o *QuestObjective, s *Snapshot, target string) {
	st := st4Read(q, o)
	if st.Spawned || st.spawning {
		return
	}
	x, y, _, _ := stepPlace(q, o, s)
	if math.Hypot(s.Player.X-x, s.Player.Y-y) > 120 {
		return
	}
	st4Set(q, o, func(x *step4) { x.spawning = true })
	go spawnStepHostiles(copyQuest(q), *o, target)
}

// vehHP: the health (0-1) of a vehicle seen right now, -1 when it isn't seen.
func vehHP(s *Snapshot, id string) float64 {
	if pv := s.Player.VInfo; pv != nil && pv.ID == id && pv.HP != nil {
		return normHP(*pv.HP)
	}
	for _, v := range s.Vehs {
		if v.ID == id && v.HP != nil {
			return normHP(*v.HP)
		}
	}
	return -1
}

func normHP(h float64) float64 {
	if h > 1.5 {
		h /= 1000 // the game's 0-1000
	}
	if h > 1 {
		h = 1
	}
	return h
}

// questCar: the car a step is about (the quest's car from AcquireVehicle), and where it is.
func questCar(q *Quest, s *Snapshot) (string, float64, float64, float64, bool, bool) {
	st4Mu.Lock()
	v, ok := questVeh[q.ID]
	st4Mu.Unlock()
	if !ok {
		return "", 0, 0, 0, false, false
	}
	driving := inThatCar(s, v.ID, v.MK, v.X, v.Y)
	if driving {
		return v.ID, s.Player.X, s.Player.Y, s.Player.Z, true, true
	}
	for _, x := range s.Vehs {
		if x.ID == v.ID {
			return v.ID, x.X, x.Y, x.Z, false, true
		}
	}
	return v.ID, v.X, v.Y, v.Z, false, true
}

func init() {
	hostileParams := []objParam{{"count", "number", "how many (1-6, default 3)", false}, {"who", "string", "who they are, in words (e.g. 'three men from the Kingfishers')", false}, {"style", "string", "gun | fists (default: the Hostile visitors setting)", false}, {"locationKey", "string", "where it happens (default: where you are)", false}}
	regObj(&objHandler{Name: "DefeatHostiles", Phase: 4, Desc: "Beat the people who come for you (made out of sight near the place when you're within 120 m): done when they're all down, dead or run off.", Params: hostileParams,
		Validate: func(q *Quest, o *QuestObjective) error { return optLoc(q, o) },
		Start: func(q *Quest, o *QuestObjective, s *Snapshot) {
			st4Set(q, o, func(x *step4) { *x = step4{Started: time.Now()} })
		},
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			if s.Player.PDead {
				return objResult{Failed: true, Reason: "you went down"}
			}
			startHostiles(q, o, s, "player")
			st := st4Read(q, o)
			if !st.Spawned {
				_, _, _, label := stepPlace(q, o, s)
				return objResult{Progress: "get to " + label}
			}
			if left := hostilesDown(s, st.Hostiles); left > 0 {
				return objResult{Progress: fmt.Sprintf("%d of them still up", left)}
			}
			return objResult{Done: true}
		}})
	regObj(&objHandler{Name: "SurviveEncounter", Phase: 4, Desc: "Live through it: people come for you; done when they're all down or you've held out for the time (default 120 s).",
		Params:   append(hostileParams, objParam{"seconds", "number", "how long to hold out (default 120)", false}),
		Validate: func(q *Quest, o *QuestObjective) error { return optLoc(q, o) },
		Start: func(q *Quest, o *QuestObjective, s *Snapshot) {
			st4Set(q, o, func(x *step4) { *x = step4{Started: time.Now()} })
		},
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			if s.Player.PDead {
				return objResult{Failed: true, Reason: "you went down"}
			}
			startHostiles(q, o, s, "player")
			st := st4Read(q, o)
			if !st.Spawned {
				_, _, _, label := stepPlace(q, o, s)
				return objResult{Progress: "get to " + label}
			}
			hold := time.Duration(pNum(o, "seconds", 120)) * time.Second
			left := hostilesDown(s, st.Hostiles)
			if left == 0 || time.Since(st.Started) > hold+30*time.Second {
				return objResult{Done: true}
			}
			return objResult{Progress: fmt.Sprintf("hold out: %d of them still up", left)}
		}})
	regObj(&objHandler{Name: "ProtectNPC", Phase: 4, Desc: "Keep someone alive: people come for them (out of sight near the place); done when they're all down and your person is alive.",
		Params: append([]objParam{{"actorId", "string", "who you protect", true}}, hostileParams...),
		Validate: func(q *Quest, o *QuestObjective) error {
			if _, err := questActor(pStr(o, "actorId")); err != nil {
				return err
			}
			return optLoc(q, o)
		},
		Start: func(q *Quest, o *QuestObjective, s *Snapshot) {
			st4Set(q, o, func(x *step4) { *x = step4{Started: time.Now()} })
		},
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			n, p, ok := livePed(s, pStr(o, "actorId"))
			if n.Deceased || (ok && p.Dead) {
				return objResult{Failed: true, Reason: n.Name + " died"}
			}
			if !ok {
				return objResult{Progress: "get to " + n.Name}
			}
			startHostiles(q, o, s, p.ID)
			st := st4Read(q, o)
			if !st.Spawned {
				return objResult{Progress: "get to " + n.Name}
			}
			if left := hostilesDown(s, st.Hostiles); left > 0 {
				return objResult{Progress: fmt.Sprintf("keep %s alive: %d of them still up", n.Name, left)}
			}
			return objResult{Done: true}
		}})
	personFight := func(name, desc string, brawl bool) {
		regObj(&objHandler{Name: name, Phase: 4, Desc: desc,
			Params:   []objParam{{"actorId", "string", "who", true}},
			Validate: func(q *Quest, o *QuestObjective) error { _, err := questActor(pStr(o, "actorId")); return err },
			Start: func(q *Quest, o *QuestObjective, s *Snapshot) {
				st4Set(q, o, func(x *step4) { *x = step4{Started: time.Now()} })
			},
			Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
				// (2.2.11) something that's in the car you just got (a wallet in the trunk): getting in was getting it.
				// "Get the wallet out of the trunk" waited for Vy to hand it over in person, miles away.
				if name == "AcquireItem" && itemFromCar(q, o) {
					st4Mu.Lock()
					questItems[q.ID] = append(questItems[q.ID], pStr(o, "item"))
					st4Mu.Unlock()
					return objResult{Done: true}
				}
				n, p, ok := livePed(s, pStr(o, "actorId"))
				if n.Deceased || (ok && p.Dead) {
					if brawl {
						return objResult{Failed: true, Reason: n.Name + " died (it was meant to be a fistfight)"}
					}
					return objResult{Done: true}
				}
				if !ok {
					return objResult{Progress: "find " + n.Name}
				}
				st := st4Read(q, o)
				if brawl && s.Player.Shooting && s.distToPlayer(p) < 30 {
					return objResult{Failed: true, Reason: "you pulled a gun in a fistfight"}
				}
				if !st.Hostile && s.distToPlayer(p) <= 12 {
					st4Set(q, o, func(x *step4) { x.Hostile = true })
					id := p.ID
					go func() {
						markAggressor(id, "player", firstNonEmpty(q.Summary, q.Title))
						if brawl {
							hostileStyle.Store(id, "fists")
							sendCmd("ACT", "brawl", id, noID, "")
						} else {
							sendCmd("ACT", "attack", id, noID, "")
							go pressAttack(id, "player")
						}
					}()
				}
				if p.Down || unconscious(p) || (p.HP > 0 && p.HP <= 120) {
					return objResult{Done: true}
				}
				if !st.Hostile {
					return objResult{Progress: fmt.Sprintf("find %s (%s away)", n.Name, distWords(s.distToPlayer(p)))}
				}
				return objResult{Progress: "put " + n.Name + " down"}
			}})
	}
	personSteps["DefeatNPC"], personSteps["CompleteBrawl"], personSteps["ProtectNPC"] = []string{"actorId"}, []string{"actorId"}, []string{"actorId"}
	personFight("DefeatNPC", "Beat a particular person: they square up when you're within 12 m; done when they're down (or dead).", false)
	personFight("CompleteBrawl", "Win a fistfight with someone: fists only (a gun fails it); done when they're down.", true)
	regObj(&objHandler{Name: "LoseWantedLevel", Phase: 4, Desc: "Lose the cops: done when you've had no wanted level for 10 seconds.",
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			st := st4Read(q, o)
			if s.Player.Wanted > 0 {
				st4Set(q, o, func(x *step4) { x.WantedHi, x.ClearAt = true, time.Time{} })
				return objResult{Progress: fmt.Sprintf("lose the cops (%d stars)", s.Player.Wanted)}
			}
			if st.ClearAt.IsZero() {
				st4Set(q, o, func(x *step4) { x.ClearAt = time.Now() })
				return objResult{Progress: "keep your head down"}
			}
			if time.Since(st.ClearAt) >= 10*time.Second {
				return objResult{Done: true}
			}
			return objResult{Progress: "keep your head down"}
		}})

	// ---- cars
	regObj(&objHandler{Name: "AcquireVehicle", Phase: 4, Desc: "Get a particular car: it's parked at the place (made there when you're within 250 m); done when you're behind its wheel.",
		Params: []objParam{{"ownerId", "string", "whose car (their own car, as ViceNet knows it); or give model", false}, {"model", "string", "a game vehicle model name (e.g. sugoi), when it's nobody's car", false}, {"locationKey", "string", "where it's parked", true}, {"items", "string", "what's in the car, ;-separated (yours once you're in it)", false}},
		Validate: func(q *Quest, o *QuestObjective) error {
			if _, err := questLoc(q, o); err != nil {
				return err
			}
			if carModelFor(q, o) == "" {
				return errors.New("no car to get: give ownerId (someone ViceNet knows the car of) or a model the game has")
			}
			return nil
		},
		Start: func(q *Quest, o *QuestObjective, s *Snapshot) {
			st4Set(q, o, func(x *step4) { *x = step4{Started: time.Now()} })
		},
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			l, err := questLoc(q, o)
			if err != nil {
				return objResult{Failed: true, Reason: err.Error()}
			}
			st := st4Read(q, o)
			adopt := func(vid string, x, y, z float64, mk string) {
				st4Set(q, o, func(st *step4) { st.Veh, st.VehX, st.VehY, st.VehZ, st.spawning = vid, x, y, z, false })
				st4Mu.Lock()
				questVeh[q.ID] = struct {
					ID, MK  string
					X, Y, Z float64
				}{vid, mk, x, y, z}
				st4Mu.Unlock()
			}
			// (2.2.13) the owner's own car, wherever it is: you're at the wheel of it, that's the step done (this was
			// only checked after the mission's own car had been made, and that never happened at Esther's place)
			own, hasOwner := apiPerson(pStr(o, "ownerId"))
			if s.Player.Drv && s.Player.VInfo != nil && s.Player.VInfo.ID != "" && hasOwner && own.CarEnt != "" && own.CarEnt == s.Player.VInfo.ID {
				adopt(own.CarEnt, s.Player.X, s.Player.Y, s.Player.Z, s.Player.VInfo.MK)
				return carStepDone(q, o)
			}
			if st.Veh == "" {
				// (2.2.13) the owner's car is already in the world near the place (brought with them): that's the car,
				// no second copy of it
				if hasOwner && own.CarEnt != "" {
					for _, v := range s.Vehs {
						if v.ID == own.CarEnt && math.Hypot(v.X-l.X, v.Y-l.Y) <= placeR(o, 25) {
							adopt(v.ID, v.X, v.Y, v.Z, v.MK)
							docWrite("quests", fmt.Sprintf("%s: %s's own car is at %s: that's the car", q.Title, own.Name, l.Label))
							return objResult{Progress: "get in the car at " + l.Label}
						}
					}
				}
				if math.Hypot(s.Player.X-l.X, s.Player.Y-l.Y) <= 250 && !st.spawning {
					st4Set(q, o, func(x *step4) { x.spawning = true })
					go spawnQuestCar(copyQuest(q), *o, l)
				}
				return objResult{Progress: fmt.Sprintf("get to %s (%s away)", l.Label, distWords(math.Hypot(s.Player.X-l.X, s.Player.Y-l.Y)))}
			}
			if hp := vehHP(s, st.Veh); hp >= 0 && hp < 0.05 {
				return objResult{Failed: true, Reason: "the car was wrecked"}
			}
			if s.Player.Drv && inThatCar(s, st.Veh, carModelFor(q, o), st.VehX, st.VehY) {
				return carStepDone(q, o)
			}
			return objResult{Progress: "get in the car at " + l.Label}
		}})
	deliverTick := func(minHP float64) func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
		return func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			l, err := questLoc(q, o)
			if err != nil {
				return objResult{Failed: true, Reason: err.Error()}
			}
			id, x, y, _, driving, ok := questCar(q, s)
			if !ok {
				return objResult{Failed: true, Reason: "the quest has no car (an AcquireVehicle step comes first)"}
			}
			if hp := vehHP(s, id); hp >= 0 {
				if hp < 0.05 {
					return objResult{Failed: true, Reason: "the car was wrecked"}
				}
				if minHP > 0 && hp < pNum(o, "minHealth", minHP) {
					return objResult{Failed: true, Reason: fmt.Sprintf("the car's too damaged (%d%%)", int(hp*100))}
				}
			}
			d := math.Hypot(x-l.X, y-l.Y)
			if d <= placeR(o, 25) {
				return objResult{Done: true}
			}
			if !driving {
				return objResult{Progress: "get back in the car"}
			}
			return objResult{Progress: fmt.Sprintf("drive it to %s (%s away)", l.Label, distWords(d))}
		}
	}
	carDest := []objParam{{"locationKey", "string", "where it goes", true}, {"radius", "number", "metres (default 25)", false}}
	regObj(&objHandler{Name: "DeliverVehicle", Phase: 4, Desc: "Bring the quest's car (from AcquireVehicle) to a place.", Params: carDest,
		Validate: func(q *Quest, o *QuestObjective) error { return needCarStep(q, o) }, Tick: deliverTick(0)})
	regObj(&objHandler{Name: "ProtectVehicle", Phase: 4, Desc: "Get the quest's car to a place in one piece (health at least minHealth, default 0.5).",
		Params: append(carDest, objParam{"minHealth", "number", "0-1 (default 0.5)", false}), Validate: func(q *Quest, o *QuestObjective) error { return needCarStep(q, o) }, Tick: deliverTick(0.5)})
	regObj(&objHandler{Name: "KeepVehicleIntact", Phase: 4, Desc: "Keep the quest's car's health above minHealth (default 0.6) for a while (default 120 s of driving it).",
		Params:   []objParam{{"minHealth", "number", "0-1 (default 0.6)", false}, {"seconds", "number", "seconds of driving (default 120)", false}},
		Validate: func(q *Quest, o *QuestObjective) error { return needCarStep(q, o) },
		Start:    func(q *Quest, o *QuestObjective, s *Snapshot) { st4Set(q, o, func(x *step4) { *x = step4{} }) },
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			id, _, _, _, driving, ok := questCar(q, s)
			if !ok {
				return objResult{Failed: true, Reason: "the quest has no car"}
			}
			if hp := vehHP(s, id); hp >= 0 && hp < pNum(o, "minHealth", 0.6) {
				return objResult{Failed: true, Reason: fmt.Sprintf("the car got banged up (%d%%)", int(hp*100))}
			}
			st := st4Read(q, o)
			if !driving {
				return objResult{Progress: "get in the car"}
			}
			if st.Started.IsZero() {
				st4Set(q, o, func(x *step4) { x.Started = time.Now() })
				return objResult{Progress: "drive it carefully"}
			}
			if left := time.Duration(pNum(o, "seconds", 120))*time.Second - time.Since(st.Started); left > 0 {
				return objResult{Progress: fmt.Sprintf("drive it carefully (%d s)", int(left.Seconds()))}
			}
			return objResult{Done: true}
		}})

	// ---- phase 5: things and money, in person
	inPerson := func(name, desc string, params []objParam, validate func(*Quest, *QuestObjective) error, act func(q Quest, o QuestObjective, n NPC) (bool, string)) {
		regObj(&objHandler{Name: name, Phase: 5, Desc: desc, Params: params, Validate: validate,
			Start: func(q *Quest, o *QuestObjective, s *Snapshot) {
				sigReset(q, o)
				st4Set(q, o, func(x *step4) { *x = step4{} })
			},
			Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
				// (2.2.11) something that's in the car you just got (a wallet in the trunk): getting in was getting it.
				// "Get the wallet out of the trunk" waited for Vy to hand it over in person, miles away.
				if name == "AcquireItem" && itemFromCar(q, o) {
					st4Mu.Lock()
					questItems[q.ID] = append(questItems[q.ID], pStr(o, "item"))
					st4Mu.Unlock()
					return objResult{Done: true}
				}
				n, p, ok := livePed(s, pStr(o, "actorId"))
				if n.Deceased || (ok && p.Dead) {
					return objResult{Failed: true, Reason: n.Name + " died"}
				}
				st := st4Read(q, o)
				if st.Given {
					return objResult{Done: true}
				}
				// (2.2.36) a transaction already recorded for this step (before a reload, a restart): never again
				if t, ok := questTxnOn(q, o.ID); ok && txnDone(t.Status) { // (runs under the quest lock: no locking read)
					st4Set(q, o, func(x *step4) { x.Given = true })
					return objResult{Done: true}
				}
				if st.PayShort {
					st4Set(q, o, func(x *step4) { x.PayShort = false })
					return objResult{Progress: fmt.Sprintf("you need $%d on you", int(pNum(o, "amount", 0)))}
				}
				if !ok {
					return objResult{Progress: "find " + n.Name}
				}
				sg := sigRead(q, o)
				// (2.2.36) nothing changes hands on a greeting: the step's prerequisites first (quest_txn.go)
				ready, why := transactionReady(q, o, sg)
				if s.distToPlayer(p) <= 6 && sg.Replies >= 1 && !ready {
					return objResult{Progress: n.Name + ": " + why}
				}
				if s.distToPlayer(p) <= 6 && sg.Replies >= 1 && ready && !st.Paying {
					st4Set(q, o, func(x *step4) { x.Paying = true })
					cq, co := copyQuest(q), *o
					go func() {
						done, msg := act(cq, co, n)
						st4Set(&cq, &co, func(x *step4) {
							x.Paying = false
							x.Given = done
							x.PayShort = !done
						})
						if msg != "" {
							noticeInfo("", cq.Title, msg)
							docWrite("quests", cq.Title+": "+msg)
						}
					}()
				}
				return objResult{Progress: "meet " + n.Name + " and talk (it's handed over in person)"}
			}})
		personSteps[name] = []string{"actorId"}
	}
	item := []objParam{{"item", "string", "what it is, in words", true}, {"actorId", "string", "who hands it over / gets it", true}}
	validItem := func(q *Quest, o *QuestObjective) error {
		if strings.TrimSpace(pStr(o, "item")) == "" {
			return errors.New("item is needed")
		}
		_, err := questActor(pStr(o, "actorId"))
		return err
	}
	inPerson("AcquireItem", "Get something from someone: when you meet and talk, they hand it over (kept in the quest's inventory: no object appears in the world).", item, validItem,
		func(q Quest, o QuestObjective, n NPC) (bool, string) {
			st4Mu.Lock()
			questItems[q.ID] = append(questItems[q.ID], pStr(&o, "item"))
			st4Mu.Unlock()
			itemTxn(q, o, n, true) // (2.2.36) recorded, memories with names
			return true, fmt.Sprintf("%s gave you %s.", n.Name, pStr(&o, "item"))
		})
	inPerson("DeliverItem", "Hand something to someone: you need to have it (an AcquireItem step got it); when you meet and talk, it's handed over.", item, validItem,
		func(q Quest, o QuestObjective, n NPC) (bool, string) {
			have := takeQuestItem(q, pStr(&o, "item"))
			if !have && !stepBefore(q, "AcquireItem") && !stepBefore(q, "AcquireVehicle") {
				have = true // nothing in the job got it first: you had it with you
			}
			if !have {
				return false, "you don't have " + pStr(&o, "item") + " yet"
			}
			itemTxn(q, o, n, false)
			return true, fmt.Sprintf("You gave %s %s.", n.Name, pStr(&o, "item"))
		})
	money := []objParam{{"actorId", "string", "who pays / gets paid", true}, {"amount", "number", "dollars", true},
		{"topic", "string", "(2.2.36) CollectMoney: what the money is for (default: the amount owed)", false},
		{"agreement", "string", "(2.2.36) CollectMoney: \"required\" (default: they must agree to pay) or \"none\" (they pay on meeting)", false},
		{"reason", "string", "(2.2.36) why the money changes hands (debt_repayment, payment, fee...)", false},
		{"autoPay", "bool", "(2.2.36) TransferMoney: pay on meeting without you offering it (default false)", false}}
	validMoney := func(q *Quest, o *QuestObjective) error {
		if a := pNum(o, "amount", 0); a < 1 || a > 100000 {
			return errors.New("amount: $1 to $100,000")
		}
		_, err := questActor(pStr(o, "actorId"))
		return err
	}
	inPerson("CollectMoney", "Collect a payment from someone in person: when you meet and talk, they pay (into your account, for real).", money, validMoney,
		func(q Quest, o QuestObjective, n NPC) (bool, string) {
			return moneyTxn(q, o, n, true, firstNonEmpty(pStr(&o, "reason"), q.Title)) // (2.2.36) once, recorded
		})
	inPerson("TransferMoney", "Pay someone in person: when you meet and talk, the money leaves your wallet (for real; you need it on you).", money, validMoney,
		func(q Quest, o QuestObjective, n NPC) (bool, string) {
			return moneyTxn(q, o, n, false, firstNonEmpty(pStr(&o, "reason"), q.Title))
		})
}

func optLoc(q *Quest, o *QuestObjective) error {
	if pStr(o, "locationKey") == "" {
		return nil
	}
	_, err := questLoc(q, o)
	return err
}

func stepBefore(q Quest, typ string) bool {
	for _, o := range q.Objectives {
		if o.Type == typ {
			return true
		}
	}
	return false
}

func needCarStep(q *Quest, o *QuestObjective) error {
	for _, x := range q.Objectives {
		if x == o {
			break
		}
		if x.Type == "AcquireVehicle" {
			if pStr(o, "locationKey") == "" && o.Type != "KeepVehicleIntact" {
				return errors.New("locationKey is needed")
			}
			if o.Type != "KeepVehicleIntact" {
				_, err := questLoc(q, o)
				return err
			}
			return nil
		}
	}
	return errors.New("an AcquireVehicle step has to come before it (the car)")
}

// carModelFor: the model key of the step's car: the owner's own car, else the model named.
func carModelFor(q *Quest, o *QuestObjective) string {
	if id := pStr(o, "ownerId"); id != "" {
		if n, ok := apiPerson(id); ok {
			if n.Car == nil {
				c := assignCar(n)
				n.Car = c
			}
			if n.Car != nil && n.Car.MK != "" {
				return n.Car.MK
			}
		}
	}
	if m := strings.TrimSpace(pStr(o, "model")); m != "" {
		loadRuntimeData()
		mk := modelKeyOf(m)
		if len(rtVehicles) == 0 || rtHas(mk) {
			return mk
		}
	}
	return ""
}

// spawnQuestCar: the step's car, parked on the road at the place, out of your sight; it becomes the quest's car.
func spawnQuestCar(q Quest, o QuestObjective, l *QuestLocation) {
	mk := carModelFor(&q, &o)
	s := currentWorld()
	if mk == "" || s == nil {
		st4Set(&q, &o, func(x *step4) { x.spawning = false })
		return
	}
	var x, y, z, h float64
	ok := false
	// (2.2.29) through the spawn placement service: beside the road (it was 2.5 m off the node: in the lane)
	if sp, good := vehParkSpot(l.X, l.Y, l.Z, 5, 40, "job vehicle", func(px, py float64) bool {
		d := math.Hypot(px-s.Player.X, py-s.Player.Y)
		return d >= 60 || (d >= 20 && !onScreen(s, px, py))
	}); good {
		x, y, z, h, ok = sp.X, sp.Y, sp.Z, sp.H, true
	}
	if !ok {
		// (2.2.13) no kerb out of your sight (or the game answered no road node there, as at Esther's place): an
		// open spot on the ground near the place, still out of your sight, facing away from you
		for try := 0; try < 6 && !ok; try++ {
			cx, cy, good := offScreenNear(s, l.X, l.Y, 8, 45)
			if !good {
				continue
			}
			if px, py, pz, in, good := pedSafeSpot(cx, cy, l.Z); good && in == 0 && !onScreen(s, px, py) && math.Hypot(px-s.Player.X, py-s.Player.Y) >= 20 {
				x, y, z, h, ok = px, py, pz, math.Atan2(-(px-s.Player.X), py-s.Player.Y)*180/math.Pi, true
			}
		}
	}
	if !ok {
		presLog("car:"+q.ID, fmt.Sprintf("%s: no spot out of your sight for the car at %s yet: trying again", q.Title, l.Label))
		time.Sleep(5 * time.Second)
		st4Set(&q, &o, func(x *step4) { x.spawning = false })
		return
	}
	id, err := spawnVehAt(mk, x, y, z+0.3, h)
	if err != nil {
		st4Set(&q, &o, func(x *step4) { x.spawning = false })
		docWrite("quests", fmt.Sprintf("%s: the car couldn't be made at %s (%v)", q.Title, l.Label, err))
		return
	}
	// (2.2.13) someone's own car looks like theirs (colour, parts): "Esther's dark red Intruder" came out another colour
	if own, ok := apiPerson(pStr(&o, "ownerId")); ok && own.Car != nil {
		go fitOwnCar(own, id)
	}
	st4Set(&q, &o, func(st *step4) { st.Veh, st.VehX, st.VehY, st.VehZ, st.spawning = id, x, y, z, false })
	st4Mu.Lock()
	questVeh[q.ID] = struct {
		ID, MK  string
		X, Y, Z float64
	}{id, mk, x, y, z}
	st4Mu.Unlock()
	docWrite("quests", fmt.Sprintf("%s: the car is parked at %s", q.Title, l.Label))
}

// stepSpot45: where the map points for a phase 4/5 step ("" ok=false: the usual).
func stepSpot45(q Quest, o *QuestObjective, s *Snapshot) (float64, float64, float64, bool) {
	switch o.Type {
	case "AcquireVehicle":
		if st := st4Read(&q, o); st.Veh != "" {
			for _, v := range s.Vehs {
				if v.ID == st.Veh {
					return v.X, v.Y, v.Z, true
				}
			}
			return st.VehX, st.VehY, st.VehZ, true
		}
	case "DeliverVehicle", "ProtectVehicle":
		if _, x, y, z, driving, ok := questCar(&q, s); ok && !driving {
			return x, y, z, true // back to the car
		}
	case "DefeatHostiles", "SurviveEncounter", "ProtectNPC":
		if st := st4Read(&q, o); st.Spawned {
			best, bx, by, bz := 1e9, 0.0, 0.0, 0.0
			for _, id := range st.Hostiles {
				if p, ok := s.ped(id); ok && !p.Dead && !p.Down {
					if d := s.distToPlayer(p); d < best {
						best, bx, by, bz = d, p.X, p.Y, p.Z
					}
				}
			}
			if best < 1e9 {
				return bx, by, bz, true
			}
		}
	}
	return 0, 0, 0, false
}

// objWords45: the words for the phase 4/5 steps.
func objWords45(q Quest, o *QuestObjective) string {
	who := func(k string) string {
		if n, ok := apiPerson(pStr(o, k)); ok {
			return n.Name
		}
		return "them"
	}
	loc := func() string {
		if l := q.Locations[pStr(o, "locationKey")]; l != nil {
			return l.Label
		}
		return "the spot"
	}
	switch o.Type {
	case "DefeatHostiles":
		return "Deal with " + firstNonEmpty(pStr(o, "who"), "the crew") + " at " + loc()
	case "SurviveEncounter":
		return "Survive " + firstNonEmpty(pStr(o, "who"), "the crew") + " at " + loc()
	case "ProtectNPC":
		return "Keep " + who("actorId") + " alive"
	case "DefeatNPC":
		return "Put " + who("actorId") + " down"
	case "CompleteBrawl":
		return "Win a fistfight with " + who("actorId")
	case "LoseWantedLevel":
		return "Lose the cops"
	case "AcquireVehicle":
		owner := ""
		if pStr(o, "ownerId") != "" {
			owner = who("ownerId") + "'s "
		}
		return "Get " + owner + "car at " + loc()
	case "DeliverVehicle":
		return "Drive the car to " + loc()
	case "ProtectVehicle":
		return "Get the car to " + loc() + " in one piece"
	case "KeepVehicleIntact":
		return "Keep the car in one piece"
	case "AcquireItem":
		return "Get " + pStr(o, "item") + " from " + who("actorId")
	case "DeliverItem":
		return "Give " + pStr(o, "item") + " to " + who("actorId")
	case "CollectMoney":
		return fmt.Sprintf("Collect $%s from %s", commas(int(pNum(o, "amount", 0))), who("actorId"))
	case "TransferMoney":
		return fmt.Sprintf("Pay %s $%s", who("actorId"), commas(int(pNum(o, "amount", 0))))
	}
	return ""
}

// (2.2.11) A mission's hand-overs through the people's own actions: when the person an AcquireItem step is
// about hands the player something (GiveItemToPlayer), that IS the step's hand-over (it used to need a second
// meeting); when the player hands the DeliverItem step's person something, that's the delivery. Anyone else in
// a running mission can't fake a hand-over: GiveItemToPlayer isn't theirs to use while they're in a step.

// questHandover: the live hand-over step this person is in ("AcquireItem" / "DeliverItem"), and its item.
func questHandover(vn string, typ string) (Quest, QuestObjective, bool) {
	if vn == "" {
		return Quest{}, QuestObjective{}, false
	}
	for _, st := range liveSteps() {
		if st.o.Type == typ && pStr(&st.o, "actorId") == vn {
			return st.q, st.o, true
		}
	}
	return Quest{}, QuestObjective{}, false
}

// inQuestStep: this person is part of a running mission's current step.
func inQuestStep(vn string) bool {
	if vn == "" {
		return false
	}
	for _, st := range liveSteps() {
		for _, k := range []string{"actorId", "otherId"} {
			if pStr(&st.o, k) == vn {
				return true
			}
		}
	}
	return false
}

// questGaveToPlayer: n handed the player something (their action). True when it was a mission's hand-over.
func questGaveToPlayer(n NPC) bool {
	q, o, ok := questHandover(n.VNID, "AcquireItem")
	if !ok {
		return false
	}
	if st := st4Read(&q, &o); st.Given || st.Paying {
		return true // the step's own hand-over is already done / under way: no second copy
	}
	item := pStr(&o, "item")
	st4Set(&q, &o, func(x *step4) { x.Given = true })
	st4Mu.Lock()
	questItems[q.ID] = append(questItems[q.ID], item)
	st4Mu.Unlock()
	itemTxn(q, o, n, true) // (2.2.36)
	docWrite("quests", fmt.Sprintf("%s: %s handed you %s", q.Title, n.Name, item))
	return true
}

// questPlayerGave: the player handed n something (their action). True when it was a mission's delivery.
func questPlayerGave(n NPC) bool {
	q, o, ok := questHandover(n.VNID, "DeliverItem")
	if !ok {
		return false
	}
	if st := st4Read(&q, &o); st.Given || st.Paying {
		return true // the step's own hand-over is already done / under way: no second copy
	}
	st4Set(&q, &o, func(x *step4) { x.Given = true })
	takeQuestItem(q, pStr(&o, "item"))
	itemTxn(q, o, n, false) // (2.2.36)
	docWrite("quests", fmt.Sprintf("%s: you handed %s %s", q.Title, n.Name, pStr(&o, "item")))
	return true
}

// inThatCar (2.2.11): the player is in this car. By its entity (ViceNet.asi sends the car's entity since 2.2.11:
// before, it never did, and getting into a mission's car never counted), else by the same model where it was
// parked (or where the game last saw it).
func inThatCar(s *Snapshot, id, mk string, px, py float64) bool {
	v := s.Player.VInfo
	if v == nil || !s.Player.Veh {
		return false
	}
	if v.ID != "" {
		return v.ID == id
	}
	if mk == "" || !sameModel(v.MK, mk) || v.MK == "" {
		return false
	}
	for _, x := range s.Vehs {
		if x.ID == id {
			px, py = x.X, x.Y
		}
	}
	return math.Hypot(s.Player.X-px, s.Player.Y-py) < 6
}

var inCarRe = regexp.MustCompile(`(?i)\b(trunk|boot|glove ?box|glove compartment|back seat|front seat|under the seat|console|in (the|her|his|their|my) (car|ride|truck|van)|from (the|her|his|their) (car|ride|truck|van)|out of (the|her|his|their) (car|ride|truck|van))\b`)

// itemFromCar: an AcquireItem step for something kept in the car an earlier AcquireVehicle step got you.
func itemFromCar(q *Quest, o *QuestObjective) bool {
	if !inCarRe.MatchString(pStr(o, "item") + " " + o.Description) {
		return false
	}
	for i := 0; i < len(q.Objectives) && q.Objectives[i] != o; i++ {
		if x := q.Objectives[i]; x != nil && x.Type == "AcquireVehicle" && x.Status == ObjCompleted {
			return true
		}
	}
	return false
}

// questKeepsThem (2.2.11): this person gave you a mission that's under way, or is in its current step.
func questKeepsThem(vn string) bool {
	if vn == "" {
		return false
	}
	for _, q := range allQuests() {
		if q.Status == QInProgress && q.GiverID == vn {
			return true
		}
	}
	return inQuestStep(vn)
}

// placeR (2.2.13): how close counts as "at the place" for a mission step: the step's own radius, but never less
// than the setting (200 m by default). Standing at Esther's place didn't count: the step wanted 25 m.
func placeR(o *QuestObjective, def float64) float64 {
	r := pNum(o, "radius", def)
	if m := C().QuestPlaceRadius; m > r {
		r = m
	}
	return r
}

// carStepDone (2.2.13): the car's got; whatever the job says is in it (items) is yours too.
func carStepDone(q *Quest, o *QuestObjective) objResult {
	if items := strings.TrimSpace(pStr(o, "items")); items != "" {
		st4Mu.Lock()
		for _, it := range strings.Split(items, ";") {
			if it = strings.TrimSpace(it); it != "" {
				questItems[q.ID] = append(questItems[q.ID], it)
			}
		}
		st4Mu.Unlock()
	}
	return objResult{Done: true}
}

var itemStop = map[string]bool{"a": true, "an": true, "the": true, "her": true, "his": true, "their": true, "my": true, "your": true, "of": true, "in": true,
	"from": true, "with": true, "to": true, "for": true, "and": true, "it": true, "that": true, "this": true, "back": true, "trunk": true, "car": true, "seat": true}

func itemWords(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '\'') }) {
		w = strings.TrimSuffix(strings.TrimSuffix(w, "'s"), "s")
		if len(w) >= 3 && !itemStop[w] {
			out = append(out, w)
		}
	}
	return out
}

// itemMatch (2.2.15): two ways of naming the same thing ("a Cartier watch in a hotel envelope" and "the Cartier
// watch"): every word that matters in one is in the other.
func itemMatch(a, b string) bool {
	wa, wb := itemWords(a), itemWords(b)
	if len(wa) == 0 || len(wb) == 0 {
		return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
	}
	in := func(ws []string, set []string) bool {
		for _, w := range ws {
			ok := false
			for _, x := range set {
				if x == w {
					ok = true
					break
				}
			}
			if !ok {
				return false
			}
		}
		return true
	}
	return in(wa, wb) || in(wb, wa)
}

// takeQuestItem (2.2.15): you have it (and hand it over now). By its name, however it's worded; or, since what you
// carry is only kept while ViceNet runs, because a step before it that got it is done: step 1 "got the watch",
// step 2 said "you don't have the Cartier watch yet".
func takeQuestItem(q Quest, want string) bool {
	st4Mu.Lock()
	for i, it := range questItems[q.ID] {
		if itemMatch(it, want) {
			questItems[q.ID] = append(questItems[q.ID][:i], questItems[q.ID][i+1:]...)
			st4Mu.Unlock()
			return true
		}
	}
	st4Mu.Unlock()
	got := 0
	for i, o := range q.Objectives {
		if o == nil || i >= q.Current || o.Status != ObjCompleted {
			continue
		}
		switch o.Type {
		case "AcquireItem":
			if itemMatch(pStr(o, "item"), want) {
				return true
			}
			got++
		case "AcquireVehicle":
			for _, it := range strings.Split(pStr(o, "items"), ";") {
				if strings.TrimSpace(it) != "" && itemMatch(it, want) {
					return true
				}
			}
		}
	}
	return got == 1 // one thing was got in this job: that's what's handed over
}
