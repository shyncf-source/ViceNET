package main

// (2.2.35) Introductions between NPCs who don't know each other's names.
//
// Per pair: Unknown → (3-5 exchanges) Ready: the next one to speak is told, as a suggestion, that they could tell
// the other their name → Introduced (a line of theirs says their own first name the way people introduce
// themselves: "I'm Tiana", "name's Tiana"): the listener learns it (heard, kept like any heard name) and
// npc_introduced_self goes on the bus. Two suggestions without an introduction: Deferred for 10 minutes; a third
// time: Declined (they just don't, for this session). The player is never part of this (the player learns names
// the usual way).

import (
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"time"
)

type introPair struct {
	State     string    `json:"state"` // unknown, ready, introduced, deferred, declined
	Exchanges int       `json:"exchanges"`
	Need      int       `json:"need"`
	Offered   int       `json:"offered"`
	Until     time.Time `json:"until,omitempty"`
	At        time.Time `json:"at"`
}

var (
	npcIntroMu sync.Mutex
	introPairs = map[string]*introPair{}
)

func introKey(a, b string) string {
	ka, kb := relKey(a), relKey(b)
	if ka > kb {
		ka, kb = kb, ka
	}
	return ka + "|" + kb
}

// npcIntroNote: a suggestion for speaker's prompt when talking to target, or "".
func npcIntroNote(speaker, target string) string {
	if speaker == "" || speaker == "player" || target == "" || target == "player" || target == "self" || target == "phone" {
		return ""
	}
	if knowsNameOf(target, speaker) {
		return ""
	}
	npcIntroMu.Lock()
	defer npcIntroMu.Unlock()
	ip := introPairs[introKey(speaker, target)]
	if ip == nil {
		return ""
	}
	if ip.State == "deferred" && time.Now().After(ip.Until) {
		ip.State = "ready"
	}
	if ip.State != "ready" {
		return ""
	}
	ip.Offered++
	switch ip.Offered {
	case 3:
		ip.State, ip.Until = "deferred", time.Now().Add(10*time.Minute)
	case 5:
		ip.State = "declined"
		return ""
	}
	return "(You've been talking a little while and they don't know your name. If it feels natural, tell them your first name in your own way, and maybe ask theirs. Not if it doesn't fit.)"
}

// noteIntroExchange: a line from speaker to target was said; counts exchanges, and catches a self-introduction.
func noteIntroExchange(speaker, target, line string) {
	if speaker == "" || speaker == "player" || target == "" || target == "player" || target == "self" || target == "phone" {
		return
	}
	npcIntroMu.Lock()
	k := introKey(speaker, target)
	ip := introPairs[k]
	if ip == nil {
		ip = &introPair{State: "unknown", Need: 3 + rand.Intn(3)}
		introPairs[k] = ip
	}
	ip.Exchanges++
	ip.At = time.Now()
	if ip.State == "unknown" && ip.Exchanges >= ip.Need {
		ip.State = "ready"
	}
	npcIntroMu.Unlock()
	n := npcSnapshot(speaker)
	first := strings.Fields(n.Name + " ")
	if len(first) == 0 || len(first[0]) < 2 || !selfIntro(line) || !nameIn(line, first[0]) {
		return
	}
	npcIntroMu.Lock()
	already := ip.State == "introduced"
	ip.State = "introduced"
	npcIntroMu.Unlock()
	if already {
		return
	}
	lk, sk := relKey(target), relKey(speaker)
	heardNameMu.Lock()
	if heardName[lk] == nil {
		heardName[lk] = map[string]time.Time{}
	}
	heardName[lk][sk] = time.Now()
	heardNameMu.Unlock()
	go setNameKnown(lk, sk)
	go noteNameLearned(lk, sk, "they introduced themselves")
	tn := npcName(target)
	docWrite("decision", fmt.Sprintf("%s introduced themselves to %s: %s knows their name now", n.Name, tn, tn))
	emitEvent("npc_introduced_self", map[string]any{"vn_id": n.VNID, "name": n.Name, "to": tn}, speaker, target,
		EmitOpts{Text: n.Name + " introduced themselves to " + tn, Importance: 1})
}

func introSnapshot() map[string]introPair {
	npcIntroMu.Lock()
	defer npcIntroMu.Unlock()
	out := map[string]introPair{}
	for k, v := range introPairs {
		out[k] = *v
	}
	return out
}

// talk routing notes (2.2.35): why a line got (or didn't get) a continuation, for Debug → Locomotion & talk
var (
	routeMu  sync.Mutex
	routeLog []string
)

func talkRouteNote(s string) {
	routeMu.Lock()
	routeLog = append(routeLog, time.Now().Format("15:04:05")+" "+s)
	if len(routeLog) > 80 {
		routeLog = routeLog[len(routeLog)-80:]
	}
	routeMu.Unlock()
}

func talkRouteLog() []string {
	routeMu.Lock()
	defer routeMu.Unlock()
	return append([]string(nil), routeLog...)
}
