package main

import (
	"strings"
	"sync"
	"time"
)

// (2.1.53) Visitors' lines made before they get there. As soon as someone on a visit (a friend, a hostile one, an
// ambush, off-duty cops, a hitman) is on their way and within 300 m, their first line is written (the same quick
// line model and prompt as a reaction, with why they came) and its voice is made. The moment they're within
// earshot (15 m), it's said at once: no waiting on the AI or the voice. Not ready yet: the line is made then, as
// before.

type preppedLine struct {
	line, tone string
	at         time.Time
	intent     string // (2.2.36) the conversation intent it was made for ("" = none open then)
	target     string // who it was made to be said to
}

var (
	prepMu     sync.Mutex
	prepLines  = map[string]preppedLine{} // ped id -> their ready line
	prepBusy   = map[string]bool{}
	prepAudio  = map[string]*PCM{}      // voice + "\x00" + spoken text -> the voice, made ahead
	prepGaveUp = map[string]time.Time{} // (2.2.6) ped id -> when the caller stopped waiting and made a fresh line
)

// prepArrival: write id's first line for eventText (what they're there for) and make its voice, now.
func prepArrival(id, eventText string, fight bool) {
	prepMu.Lock()
	if prepBusy[id] {
		prepMu.Unlock()
		return
	}
	if pl, ok := prepLines[id]; ok && time.Since(pl.at) < 4*time.Minute {
		prepMu.Unlock()
		return
	}
	prepBusy[id] = true
	prepMu.Unlock()
	intentAt0 := ""
	if ci, ok := openIntent(id); ok {
		intentAt0 = ci.ID
	}
	defer func() { prepMu.Lock(); delete(prepBusy, id); prepMu.Unlock() }()
	s := currentWorld()
	if s == nil {
		return
	}
	best, ok := s.ped(id)
	if ok && best.Dead {
		return
	}
	if !ok { // (2.1.59) not in the game near you yet (still on their way): made anyway, from who they are
		best = Ped{ID: id, Human: true}
	}
	getNPC(id)
	n := npcSnapshot(id)
	scene, _ := sceneDescription()
	role := "default"
	if fight {
		role = "combat"
	}
	rd := map[string]any{
		"NpcID": id, "Setting": renderPrompt("setting.tmpl", nil), "Name": n.Name, "Bio": bioText(n), "World": worldContext(s), "Scene": scene,
		"Event": strings.Trim(eventText, "()"), "ThoughtsOn": false, "SelfNow": selfNow(best), "TraitsLens": traitsLens(n, 12), "TalkStyle": talkStyle(n),
		"SpeechStyle": speechStyleFor(n, id), "Manner": mannerFor(n, id), "Actions": "", "ActionNames": "",
	}
	t0 := time.Now()
	line, err := chat(role, withLang(maskPlayerName(id, []Msg{{Role: "user", Content: renderPrompt("reaction.tmpl", rd)}})), n.Name)
	if err != nil {
		docWrite("prep", n.Name+": the line couldn't be made ahead ("+truncate(err.Error(), 80)+"); it's made when they get there")
		return
	}
	line, _ = splitThought(line)
	line, tone := splitTone(line)
	line, _, _ = splitAction(line)
	line = stripSpeechLabel(strings.TrimSpace(line))
	if line == "" {
		return
	}
	// (2.2.6) the line counts as ready only once its voice is made too: it used to be marked ready first, so the
	// visitor said it with a voice made again on the spot while this one was still being made
	c := C()
	spoken := spokenPart(line)
	if c.TTSEngine != "off" && c.TTSEngine != "" && spoken != "" {
		voice := voiceFor(n)
		if pcm, err := synthesizeNPC(spoken, n, voice, tone); err == nil && pcm != nil {
			prepMu.Lock()
			prepAudio[voice+"\x00"+spoken] = pcm
			if len(prepAudio) > 24 {
				for k := range prepAudio {
					delete(prepAudio, k)
					break
				}
			}
			prepMu.Unlock()
		}
	}
	prepMu.Lock()
	if g, ok := prepGaveUp[id]; ok && g.After(t0) {
		// they already got there and said a line made then: this one is never said (it was said twice)
		delete(prepGaveUp, id)
		prepMu.Unlock()
		docWrite("prep", n.Name+": line made ahead came too late; dropped (they already spoke)")
		return
	}
	ciID, ciTarget := "", ""
	if ci, ok := openIntent(id); ok {
		ciID, ciTarget = ci.ID, ci.Target
	}
	if ciID != intentAt0 { // (2.2.36) a different encounter began while it was being made: never said in it
		prepMu.Unlock()
		docWrite("prep", n.Name+": line made ahead belongs to an encounter that's over; dropped")
		return
	}
	prepLines[id] = preppedLine{line, tone, time.Now(), ciID, ciTarget}
	prepMu.Unlock()
	docWrite("prep", n.Name+": first line ready ahead ("+time.Since(t0).Round(100*time.Millisecond).String()+"): "+truncate(line, 80))
}

// takePrepAudio: a voice made ahead for this line (once).
func takePrepAudio(voice, spoken string) *PCM {
	prepMu.Lock()
	defer prepMu.Unlock()
	k := voice + "\x00" + spoken
	p := prepAudio[k]
	if p != nil {
		delete(prepAudio, k)
	}
	return p
}

// speakPrepped: say id's ready line to target now; false when there's none (the caller makes one as before).
func speakPrepped(id, target string) bool {
	prepMu.Lock()
	pl, ok := prepLines[id]
	// (2.2.36) made for another encounter (another intent, or another person to say it to): not this one
	if ok {
		cur := ""
		if ci, ok2 := openIntent(id); ok2 {
			cur = ci.ID
		}
		tg := target
		if tg == "" || tg == noID {
			tg = "player"
		}
		if pl.intent != cur || (pl.target != "" && pl.target != tg) {
			delete(prepLines, id)
			ok = false
			docWrite("prep", npcName(id)+": the line made ahead was for another encounter; a fresh one is made")
		}
	}
	if ok {
		delete(prepLines, id)
	} else {
		prepGaveUp[id] = time.Now() // the caller makes the line now: one still being made ahead is dropped
		if len(prepGaveUp) > 64 {
			for k, t := range prepGaveUp {
				if time.Since(t) > 10*time.Minute {
					delete(prepGaveUp, k)
				}
			}
		}
	}
	prepMu.Unlock()
	if !ok || time.Since(pl.at) > 10*time.Minute {
		return false
	}
	n := npcSnapshot(id)
	if target == "" || target == noID {
		target = "player"
	}
	addHistory(id, n.Name, pl.line)
	addDialogue(id, target, pl.line, "visit", false, "")
	publish("speech", n.Name, pl.line, map[string]any{"prepared": true, "call": lastCallFor(n.Name)})
	u := sayTone(id, n.Name, pl.line, pl.tone, n)
	if volumeOf(pl.tone, false) == "shout" {
		go shoutHeard(id, target, pl.line)
	}
	go intentWatch(id, target, pl.line, u) // (2.2.36) the same delivery check as any line: played, and carries the reason
	docWrite("prep", n.Name+": said the line made ahead")
	return true
}

// dropPrepped (2.2.15): a line made ahead that's no longer to be said (its intro was already said in an answer).
func dropPrepped(id string) {
	prepMu.Lock()
	delete(prepLines, id)
	prepGaveUp[id] = time.Now()
	prepMu.Unlock()
}

func prepReady(id string) bool {
	prepMu.Lock()
	defer prepMu.Unlock()
	_, ok := prepLines[id]
	return ok
}

func prepBusyNow(id string) bool {
	prepMu.Lock()
	defer prepMu.Unlock()
	return prepBusy[id]
}
