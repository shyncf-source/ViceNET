package main

import (
	"math/rand"
	"sync"
	"sync/atomic"
	"time"
)

// (2.1.9) The dead are silent and the unconscious only groan.
//   - Dead (in the game, or on record as deceased): no line is queued or played for them, a line already being
//     played is cut, and no AI call is made for them at all (llm.go chatWith).
//   - Unconscious (downed, or lying limp - playerstate.go unconscious): the same, except groans: a few local lines
//     on rotation, every 7-14 s while they're down and close enough to hear. No AI writes them; their audio is
//     made once per voice and reused.

var groanPlaying atomic.Value // the id whose groan is playing right now ("" = none)

func init() { groanPlaying.Store("") }

// speakerState: dead / unconscious right now (false, false for the player, the narrator, or someone not here).
func speakerState(id string) (dead, out bool) {
	if id == "" || id == "player" || id == noID {
		return false, false
	}
	if npcDeceased(id) { // (2.1.12) cheap: this runs for every 40 ms of audio
		return true, false
	}
	s := currentWorld()
	if s == nil {
		return false, false
	}
	p, ok := s.ped(id)
	if !ok {
		return false, false
	}
	if p.Dead {
		return true, false
	}
	return false, unconscious(p)
}

// droppedUtterance: a line that won't be said (its channels closed, so anyone waiting on it carries on).
func droppedUtterance(u *utterance) *utterance {
	u.audio = make(chan *PCM, 1)
	u.audio <- nil
	u.started = make(chan struct{})
	u.done = make(chan struct{})
	u.dropped.Store(true)
	close(u.started)
	close(u.done)
	return u
}

var groanLines = []string{"Ughh...", "Nnngh...", "Ahh... ugh...", "Mmmh...", "Hhhnn...", "Oww... ugh..."}

var (
	groanMu    sync.Mutex
	groanNext  = map[string]time.Time{}
	groanIdx   = map[string]int{}
	groanAudio = map[string]*PCM{}
	groanLast  time.Time
)

func groanCached(voice, text string) *PCM {
	groanMu.Lock()
	defer groanMu.Unlock()
	return groanAudio[voice+"|"+text]
}

func groanStore(voice, text string, p *PCM) {
	groanMu.Lock()
	defer groanMu.Unlock()
	if len(groanAudio) > 300 {
		groanAudio = map[string]*PCM{}
	}
	groanAudio[voice+"|"+text] = p
}

// groanTick (every snapshot, looks every second): who's down and close enough to hear groans now and then.
func groanTick(s *Snapshot) {
	if s == nil {
		return
	}
	now := time.Now()
	groanMu.Lock()
	if now.Sub(groanLast) < time.Second {
		groanMu.Unlock()
		return
	}
	groanLast = now
	var who []Ped
	seen := map[string]bool{}
	for _, p := range s.Peds {
		if !p.Human || p.Dead || !unconscious(p) || s.distToPlayer(p) > nearbyR() {
			continue
		}
		seen[p.ID] = true
		next, ok := groanNext[p.ID]
		if !ok {
			groanNext[p.ID] = now.Add(time.Duration(500+rand.Intn(1000)) * time.Millisecond) // soon after going down
			continue
		}
		if now.Before(next) {
			continue
		}
		groanNext[p.ID] = now.Add(time.Duration(7000+rand.Intn(7000)) * time.Millisecond)
		who = append(who, p)
	}
	for id := range groanNext {
		if !seen[id] {
			delete(groanNext, id) // up again, dead, or out of earshot
		}
	}
	type g struct {
		p    Ped
		text string
	}
	var say []g
	for _, p := range who {
		i := groanIdx[p.ID]
		groanIdx[p.ID] = i + 1
		say = append(say, g{p, groanLines[(i+int(hashStr(p.ID)))%len(groanLines)]})
	}
	if len(groanIdx) > 500 {
		groanIdx = map[string]int{}
	}
	groanMu.Unlock()
	// (2.1.31) groans are no longer voiced: every one was a text-to-speech call (each voice, each line), and that
	// cost a lot for a sound. The unconscious stay silent now.
	say = nil
	for _, x := range say {
		n := npcSnapshot(x.p.ID)
		if n.Key == "" {
			getNPC(x.p.ID)
			n = npcSnapshot(x.p.ID)
		}
		u := &utterance{id: x.p.ID, name: firstNonEmpty(n.Name, "someone"), text: x.text, voice: voiceFor(n), npc: &n, groan: true, vol: "self"}
		enqueue(u)
	}
}

func hashStr(s string) uint32 {
	h := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h
}
