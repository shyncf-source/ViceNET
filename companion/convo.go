package main

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// The conversation log: everything said near the player, by anyone, AI or vanilla. NPCs get the lines said
// within earshot of them as "what was said around you"; the dashboard's Conversations page and the
// session's -dialogue.log show it all.

type DLine struct {
	ID        int64     `json:"id"`
	Time      time.Time `json:"time"`
	SpeakerID string    `json:"speaker_id"`
	Speaker   string    `json:"speaker"`
	TargetID  string    `json:"target_id,omitempty"`
	Target    string    `json:"target,omitempty"`
	Text      string    `json:"text"`
	Vanilla   bool      `json:"vanilla"`           // the game's own line
	Context   string    `json:"context,omitempty"` // vanilla: the speech context (hash or name)
	Source    string    `json:"source"`            // typed, voice, ai, gm, reaction, vanilla
	Whisper   bool      `json:"whisper,omitempty"` // (2.2.31) heard only within 4 m
	X, Y, Z   float64   `json:"-"`
}

var (
	dlgMu  sync.Mutex
	dlg    []DLine
	dlgID  int64
	lastEx struct {
		speaker, target string
		at              time.Time
	}
)

func addDialogue(speakerID, targetID, text, source string, vanilla bool, ctx string) DLine {
	s := currentWorld()
	d := DLine{Time: time.Now(), SpeakerID: speakerID, Speaker: npcName(speakerID), TargetID: targetID, Text: text, Vanilla: vanilla, Context: ctx, Source: source, Whisper: ctx == "whisper"}
	if speakerID != "" && speakerID != "player" && strings.TrimSpace(text) != "" {
		defer noteSpoke(speakerID) // 1.18: the second line shows their full name
	}
	if speakerID != "" && targetID != "" && speakerID != targetID {
		go hrtDesireFromLine(speakerID, targetID, text) // (2.1.28) flirting raises attraction
	}
	if !vanilla {
		go questHeard(speakerID, targetID, text) // (2.2.6) quest steps that need a conversation
	}
	if speakerID == "player" && targetID != "" {
		go intentHeardReply("player", targetID) // (2.2.36) the answer an opening was waiting for
		notePlayerLineTo(targetID, text)        // (2.2.36) what you really said (a decision an NPC reports is checked against it)
	}
	go noteNameHeard(speakerID, text)
	if ctx != "whisper" { // (2.2.31) a whisper names nobody to the people around
		go noteNPCNamesHeard(speakerID, text) // (2.1.29)
	}
	if targetID == "phone" {
		d.Target = "someone on the phone"
	} else if targetID == "self" {
		d.Target = "themselves (muttering)"
	} else if targetID != "" {
		d.Target = npcName(targetID)
	}
	if s != nil {
		d.X, d.Y, d.Z = s.Player.X, s.Player.Y, s.Player.Z
		if p, ok := s.ped(speakerID); ok {
			d.X, d.Y, d.Z = p.X, p.Y, p.Z
		}
		// (2.1.90) you or a companion talking: hostiles in earshot who can't see you come to look
		if !vanilla && strings.TrimSpace(text) != "" && targetID != "phone" && (speakerID == "player" || isCompanionNPC(npcSnapshot(speakerID))) {
			r := nearbyR()
			if speakerID == "player" || crouching() {
				r = speechRadius()
			}
			if ctx == "whisper" {
				r = 4
			}
			go hostilesHear(speakerID, d.X, d.Y, d.Z, r)
		}
	}
	dlgMu.Lock()
	dlgID++
	d.ID = dlgID
	dlg = append(dlg, d)
	if len(dlg) > 1000 {
		dlg = dlg[len(dlg)-1000:]
	}
	if !vanilla && targetID != "self" && targetID != "phone" {
		lastEx.speaker, lastEx.target, lastEx.at = speakerID, targetID, d.Time
	}
	dlgMu.Unlock()
	to := ""
	if d.Target != "" {
		to = " → " + d.Target
	}
	tag := ""
	if vanilla {
		tag = " [vanilla]"
	}
	docDialogue(fmt.Sprintf("%s%s%s: %s", d.Speaker, to, tag, text))
	broadcast("dialogue", d)
	typ := "dialogue"
	switch {
	case vanilla:
		typ = "dialogue_npc"
	case speakerID == "player":
		typ = "dialogue_player"
	case source == "gm" || (targetID != "" && targetID != "player"):
		typ = "dialogue_background"
	case source == "thought":
		typ = ""
	}
	if typ != "" {
		listener := d.Target
		if listener == "" {
			listener = "everyone nearby"
		}
		said, etext := text, d.Speaker+to+": "+text
		if ctx == "whisper" && speakerID != "player" { // (2.2.31) the words of a whisper don't travel
			said, etext = "(whispering)", d.Speaker+" whispers"+to
		}
		emitEvent(typ, map[string]any{"speaker": d.Speaker, "dialogue": said, "listener": listener, "source": source, "context": ctx},
			speakerID, targetID, EmitOpts{Text: etext, Importance: 1})
	}
	return d
}

func dialogueLog() []DLine {
	dlgMu.Lock()
	defer dlgMu.Unlock()
	out := make([]DLine, len(dlg))
	copy(out, dlg)
	return out
}

// heardAround: the recent lines said within earshot of a position (newest last).
func heardAround(x, y, z float64, max int, within time.Duration) []DLine {
	r := C().HearingRadius
	if r < 10 {
		r = 10
	}
	dlgMu.Lock()
	defer dlgMu.Unlock()
	var out []DLine
	for i := len(dlg) - 1; i >= 0 && len(out) < max; i-- {
		d := dlg[i]
		if time.Since(d.Time) > within {
			break
		}
		rr := r * 1.5
		if d.Whisper {
			rr = 4 // (2.2.31) a whisper is heard within 4 m
		}
		if dist(d.X, d.Y, d.Z, x, y, z) <= rr {
			out = append(out, d)
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func dialogueText(lines []DLine) string {
	if len(lines) == 0 {
		return "(nothing said nearby recently)"
	}
	var b strings.Builder
	for _, d := range lines {
		to := ""
		if d.Target != "" {
			to = " (to " + d.Target + ")"
		}
		fmt.Fprintf(&b, "[%s] %s%s: %s\n", ago(d.Time), d.Speaker, to, d.Text)
	}
	return strings.TrimSpace(b.String())
}

// heardBy: lines said within earshot of an NPC.
func heardBy(id string, max int) string {
	s := currentWorld()
	if s == nil {
		return dialogueText(nil)
	}
	x, y, z := s.Player.X, s.Player.Y, s.Player.Z
	if p, ok := s.ped(id); ok {
		x, y, z = p.X, p.Y, p.Z
	}
	return dialogueText(heardAround(x, y, z, max, 10*time.Minute))
}

// ---------------------------------------------------------------- vanilla lines

// The game reports the speech it starts (_GET_LAST_PLAYED_SPEECH_FOR_PED). Only its context is known, not
// the words. GTA V's context names hash the same way; GTA VI may use other names, which show as hex.
var speechContexts = map[string]string{
	"GENERIC_HI": "says hi", "GENERIC_HOWS_IT_GOING": "asks how it's going", "GENERIC_BYE": "says bye",
	"GENERIC_THANKS": "says thanks", "GENERIC_YES": "says yes", "GENERIC_NO": "says no", "GENERIC_WHATEVER": "says whatever",
	"GENERIC_INSULT_HIGH": "hurls an insult", "GENERIC_INSULT_MED": "insults someone", "GENERIC_CURSE_HIGH": "curses loudly",
	"GENERIC_CURSE_MED": "curses", "GENERIC_FUCK_YOU": "swears at someone", "GENERIC_SHOCKED_HIGH": "shouts in shock",
	"GENERIC_SHOCKED_MED": "sounds shocked", "GENERIC_FRIGHTENED_HIGH": "screams in fear", "GENERIC_FRIGHTENED_MED": "sounds scared",
	"GENERIC_WAR_CRY": "yells a war cry", "GENERIC_BUMP": "complains about being bumped", "BUMP": "complains about being bumped",
	"CHAT_STATE": "makes small talk", "CHAT_RESP": "answers in small talk", "CHAT_ACROSS_STREET_STATE": "calls across the street",
	"PROVOKE_GENERIC": "provokes someone", "PROVOKE_TRESPASS": "warns off a trespasser", "PROVOKE_STARING": "asks what you're staring at",
	"GUN_BEG": "begs not to be shot", "GUN_COOL": "admires a gun", "SHOOT": "shouts during a shootout", "GET_HIM": "yells to get him",
	"COVER_ME": "shouts for cover", "CRASH_GENERIC": "reacts to a crash", "CRASH_CAR": "yells about a car crash",
	"BLOCKED_GENERIC": "complains about being blocked", "BLOCKED_IN_PURSUIT": "yells to get out of the way", "JACKED_GENERIC": "yells about being carjacked",
	"JACKING_GENERIC": "carjacks someone", "PHONE_CONV1_INTRO": "talks on the phone", "KIFFLOM_GREET": "greets with Kifflom",
	"APOLOGY_NO_TROUBLE": "apologises", "CHALLENGE_THREATEN": "threatens someone", "FIGHT": "talks trash in a fight",
	"DYING_HELP": "begs for help, dying", "DYING_MOAN": "moans in pain", "PAIN_RAPIDS": "groans in pain",
	"SHOP_GREET": "greets a customer", "SHOP_GOODBYE": "says goodbye to a customer", "STAY_DOWN": "shouts stay down",
	"SURROUNDED": "shouts we're surrounded", "TAKE_COVER": "shouts take cover", "WON_DISPUTE": "gloats", "SOLICIT": "solicits",
	"COP_SEES_WEAPON": "spots a weapon", "COP_ARRIVAL_ANNOUNCE": "announces police arrival", "SUSPECT_SPOTTED": "spots a suspect",
	"ARREST_PLAYER": "orders an arrest", "STOP_VEHICLE_GENERIC_MEGAPHONE": "orders a vehicle to stop", "CHASE_VEHICLE_MEGAPHONE": "shouts over the megaphone",
	"REQUEST_BACKUP": "calls for backup", "MOVE_IN": "orders to move in", "SPOT_SUSPECT_CHASE": "spots the suspect",
}

var speechByHash = func() map[uint32]string {
	m := map[uint32]string{}
	for k, v := range viConvLabels { // GTA VI's ambient conversation topics and speech rule sets
		if _, ok := speechContexts[k]; !ok {
			speechContexts[k] = v
		}
	}
	for k := range speechContexts {
		m[joaat(k)] = k
	}
	return m
}()

func onVanillaSpeech(id string, h uint32, isPlayer bool) {
	if n, ok := speechByHash[h]; ok && n == "PROVOKE_TRESPASS" && !isPlayer { // (2.1.90) the game warned you off
		go noteTrespass(id)
	}
	if n, ok := speechByHash[h]; ok && !isPlayer {
		noteGameCrowded(id, n) // (2.2.10) the game's own "too close" reaction
	}
	if isPlayer {
		go onPlayerSpeech(h) // (2.2.9) the player's interaction lines are events, whether or not game lines are logged
	}
	if !C().LogVanillaSpeech {
		return
	}
	name, desc := "", "says something (game line)"
	if n, ok := speechByHash[h]; ok {
		name, desc = n, speechContexts[n]
	} else if h != 0 {
		name = fmt.Sprintf("0x%08X", h)
	}
	speaker := id
	if isPlayer {
		speaker = "player"
	}
	text := "(" + desc + ")"
	p := vanillaPending{speaker: speaker, text: text, ctx: name, player: isPlayer, at: time.Now()}
	// (1.18) the line shows over their head right away: what kind of line it is, replaced by its real words once
	// they're written down from the audio
	if C().OverheadVanilla && !isPlayer && name != "" && !strings.HasPrefix(name, "0x") && !wasGameLine(id) {
		showSubtitleFor(id, npcName(id), text, 0xBFBFBFFF)
	}
	noteVanillaTextStatus()
	if transcribeWanted() {
		// the actual words come from the game's audio when the line ends; the placeholder is only logged if they don't
		vanMu.Lock()
		if old, ok := vanPending[id]; ok {
			vanMu.Unlock()
			logVanillaPlaceholder(id, old)
			vanMu.Lock()
		}
		vanPending[id] = p
		vanMu.Unlock()
		return
	}
	logVanillaPlaceholder(id, p)
}
