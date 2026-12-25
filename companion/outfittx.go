package main

// (2.2.36) Outfit changes as one verified transaction per person.
//
// Before, clothSetMode sent CLOTHSET, started bodyRepair in the background (it waited 1.2 s), and returned; the
// caller started afterChange in the background too (its own reading, its own save) and reported the pieces it had
// PICKED as what they now wear. A skirt the game refused was announced, published and remembered as worn; a hair
// kit that went 2-3 s later was found (if at all) after the outfit had been saved as their kept one.
//
// Now an outfit operation holds the person's outfit lock from start to finish:
//
//	read what they wear → apply (CLOTHSET) → wait for the game → read → their own body (face, hair, skin,
//	hands: OrigBody) all there? if not: put it back (fixFace) → read again → check again ~3 s after (and ~5 s if
//	anything was unstable: the late hair loss respawnOwnLook documents) → a body kit still gone: the clothing just
//	put on is taken off again, remembered as clashing with their face (FaceClash), and the body put back →
//	which requested pieces are really on → save what they really wear (worn list, kept outfit only when stable)
//	→ release → report
//
// The result says what was asked for, picked, attempted, applied, rejected by the game, removed, and what they
// actually have on, with a status: applied, partially_applied, rejected, repaired (applied but their body had to be
// put back), rolled_back (taken off again to keep their face), unverified (couldn't be read back). Only applied
// pieces are ever reported as worn; an unverified change leaves what's known about their clothes as it was.
//
// Repairs inside it (fixFace) don't take the outfit lock again. Their own body always wins over an outfit.

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

type outfitResult struct {
	Status            string       `json:"status"`
	Requested         string       `json:"requested,omitempty"`
	Selected          []string     `json:"selected,omitempty"` // names
	Attempted         []string     `json:"attempted_kits,omitempty"`
	Applied           []string     `json:"applied,omitempty"` // names
	AppliedKits       []string     `json:"applied_kits,omitempty"`
	Rejected          []string     `json:"rejected,omitempty"` // names
	RejectedKits      []string     `json:"rejected_kits,omitempty"`
	Removed           []string     `json:"removed,omitempty"`
	Missing           []string     `json:"missing_body,omitempty"`
	Actual            []clothPiece `json:"actual,omitempty"`
	ActualDesc        string       `json:"actual_description"`
	IdentityPreserved bool         `json:"identity_preserved"`
	Note              string       `json:"note,omitempty"`
}

// ok: at least one asked-for piece is really on (or a take-off really came off).
func (r outfitResult) ok() bool {
	return r.Status == "applied" || r.Status == "partially_applied" || r.Status == "repaired"
}

var outfitLocks sync.Map // ped id -> *sync.Mutex: one outfit operation at a time per person

func outfitLock(pid string) *sync.Mutex {
	m, _ := outfitLocks.LoadOrStore(pid, &sync.Mutex{})
	return m.(*sync.Mutex)
}

// outfitBusy: an outfit operation is under way for them (an automatic restore never runs over it).
func outfitBusy(pid string) bool {
	m := outfitLock(pid)
	if m.TryLock() {
		m.Unlock()
		return false
	}
	return true
}

var outfitTxLog struct {
	sync.Mutex
	l []string
}

func outfitTxNote(s string) {
	outfitTxLog.Lock()
	outfitTxLog.l = append(outfitTxLog.l, time.Now().Format("15:04:05")+" "+s)
	if len(outfitTxLog.l) > 100 {
		outfitTxLog.l = outfitTxLog.l[len(outfitTxLog.l)-100:]
	}
	outfitTxLog.Unlock()
	docWrite("outfits", s)
}

func kitOf(it string) string {
	k := strings.ToUpper(strings.TrimPrefix(strings.TrimPrefix(it, "0x"), "0X"))
	if len(k) == 16 {
		k = k[8:]
	}
	return k
}

func kitsIn(items []string) map[string]bool {
	m := map[string]bool{}
	for _, it := range items {
		if len(it) >= 8 {
			m[kitOf(it)] = true
		}
	}
	return m
}

// readWornSettled: their items, read until the game answers (and, when pieces were just put on, until any of
// them shows up or ~4 s went by: never "naked" from one early reading).
func readWornSettled(pid string, expectAdd int) ([]string, error) {
	var items []string
	var err error
	for try := 0; try < 4; try++ {
		if items, err = listWorn(pid); err == nil {
			break
		}
		time.Sleep(600 * time.Millisecond)
	}
	if err != nil {
		return nil, err
	}
	if expectAdd > 0 && len(wornPieces(items)) == 0 {
		for try := 0; try < 6; try++ {
			time.Sleep(700 * time.Millisecond)
			if it2, e2 := listWorn(pid); e2 == nil {
				items = it2
				if len(wornPieces(items)) > 0 {
					break
				}
			}
		}
	}
	return items, nil
}

// bodyGone: kits of their own body not on them (rm: kits taken off on purpose, not counted). With a head piece on,
// nothing counts as gone (a hat can hide the hair) unless it's the face itself the reading lacks entirely.
//
// (2.2.38) A head piece only excuses what it can hide: before, any hat made every missing kit "fine", so a cap that
// took the face with it was never noticed. Now, with a head piece on, the reading still counts as broken when more
// is gone than a hat hides (one or two hair kits), or when hardly anything of their own body is left.
func bodyGone(pid string, items []string, rm []string) []string {
	gone := map[string]bool{}
	for _, r := range rm {
		gone[kitOf(r)] = true
	}
	own := ownBody(pid)
	var out []string
	for _, m := range bodyMissing(own, items) {
		if !gone[kitOf(m)] {
			out = append(out, m)
		}
	}
	if headCovered(items) && len(out) > 0 && len(out) <= 2 && len(own)-len(out) >= 3 {
		return nil // what a hat hides (hair): not a broken face
	}
	return out
}

// outfitTx: the one way an outfit changes (see the top of this file). names: kit -> the name it was asked for by.
func outfitTx(who, pid, requested, mode string, add, rm []string, names map[string]string, keep bool) outfitResult {
	res := outfitResult{Requested: requested, IdentityPreserved: true}
	for _, a := range add {
		res.Selected = append(res.Selected, firstNonEmpty(names[kitOf(a)], clothingName(kitOf(a))))
	}
	if pid == "" {
		res.Status, res.Note = "rejected", "they aren't around"
		return res
	}
	lk := outfitLock(pid)
	lk.Lock()
	defer lk.Unlock()
	before, err := readWornSettled(pid, 0)
	if err != nil {
		res.Status, res.Note = "unverified", err.Error()
		return res
	}
	rememberOriginal(pid, wornPieces(before))
	res.Attempted = append(res.Attempted, add...)
	bad, err := clothSetModeX(pid, mode, add, rm, false)
	if err != nil && len(bad) == 0 {
		res.Status, res.Note = "rejected", err.Error()
		res.Rejected = res.Selected
		res.RejectedKits = add
		outfitTxNote(fmt.Sprintf("%s: %q: the game refused the change (%v)", npcName(pid), requested, err))
		return res
	}
	// wait for the game, read, and check their own body
	time.Sleep(1000 * time.Millisecond)
	items, err := readWornSettled(pid, len(add))
	if err != nil {
		res.Status, res.Note = "unverified", "couldn't read what they wear after the change"
		outfitTxNote(fmt.Sprintf("%s: %q: put on, but couldn't be read back: what they wear is left as it was known", npcName(pid), requested))
		return res
	}
	repaired, unstable := false, false
	check := func(when string) {
		if miss := bodyGone(pid, items, rm); len(miss) > 0 {
			unstable = true
			outfitTxNote(fmt.Sprintf("%s: %d of their own kits (face, hair…) gone %s: putting them back", npcName(pid), len(miss), when))
			markDressBreaks(pid)
			if fixFace(pid) == nil {
				repaired = true
			}
			time.Sleep(800 * time.Millisecond)
			if it2, e2 := readWornSettled(pid, 0); e2 == nil {
				items = it2
			}
		}
	}
	check("right after the change")
	// the late loss (2-3 s after: respawnOwnLook's note): checked again at ~3 s, and ~5 s if anything was unstable
	time.Sleep(1500 * time.Millisecond)
	if it2, e2 := readWornSettled(pid, 0); e2 == nil {
		items = it2
	}
	check("about 3 s after the change")
	if unstable {
		time.Sleep(2000 * time.Millisecond)
		if it2, e2 := readWornSettled(pid, 0); e2 == nil {
			items = it2
		}
		check("about 5 s after the change")
	}
	// still gone: the clothing just put on is the culprit: off again, remembered, body back
	if miss := bodyGone(pid, items, rm); len(miss) > 0 && len(add) > 0 {
		var addKits []string
		for _, a := range add {
			addKits = append(addKits, kitOf(a))
		}
		noteFaceClash(pid, addKits)
		bodyFixMu.Store(pid, true)
		_, _ = clothSetModeX(pid, "", nil, addKits, false)
		bodyFixMu.Delete(pid)
		_ = fixFace(pid)
		time.Sleep(1000 * time.Millisecond)
		if it2, e2 := readWornSettled(pid, 0); e2 == nil {
			items = it2
		}
		res.Missing = bodyGone(pid, items, rm)
		res.IdentityPreserved = len(res.Missing) == 0
		res.Status = "rolled_back"
		res.Rejected, res.RejectedKits = res.Selected, add
		res.Note = "it took part of their face or hair with it: taken off again, and never put on them again"
		outfitTxNote(fmt.Sprintf("%s: %q took part of their face or hair with it: taken off again (never put on them again)", npcName(pid), requested))
		res.Actual = wornPieces(items)
		res.ActualDesc = piecesText(res.Actual)
		commitWorn(who, pid, res.Actual, false)
		return res
	}
	// which asked-for pieces are really on
	on := kitsIn(items)
	badK := kitsIn(bad)
	for _, a := range add {
		k := kitOf(a)
		nm := firstNonEmpty(names[k], clothingName(k))
		if on[k] && !badK[k] {
			res.Applied = append(res.Applied, nm)
			res.AppliedKits = append(res.AppliedKits, k)
		} else {
			res.Rejected = append(res.Rejected, nm)
			res.RejectedKits = append(res.RejectedKits, k)
		}
	}
	for _, r := range rm {
		if !on[kitOf(r)] {
			res.Removed = append(res.Removed, clothingName(kitOf(r)))
		}
	}
	// (2.2.39) the game's own check (IS_META_PED_USING_COMPONENT), once it's known what it answers
	go metaCalibrate(pid, items)
	if not := metaCheckApplied(pid, res.AppliedKits); len(not) > 0 {
		var nm []string
		for _, k := range not {
			nm = append(nm, clothingName(k))
		}
		res.Note = strings.TrimSpace(res.Note + " The game's own component check doesn't show " + strings.Join(nm, ", ") + " in use.")
		outfitTxNote(fmt.Sprintf("%s: on the worn list but IS_META_PED_USING_COMPONENT says not in use: %s", npcName(pid), strings.Join(nm, ", ")))
	}
	// (2.2.38) a replacement that didn't go on: what it was replacing goes back on (never left without a shirt
	// because the new one was refused)
	if len(add) > 0 && len(res.Applied) == 0 && len(res.Removed) > 0 {
		var back []string
		for _, r := range rm {
			if !on[kitOf(r)] {
				back = append(back, r)
			}
		}
		if _, e := clothSetModeX(pid, "", back, nil, false); e == nil {
			time.Sleep(900 * time.Millisecond)
			if it2, e2 := readWornSettled(pid, len(back)); e2 == nil {
				items = it2
				on = kitsIn(items)
			}
		}
		var still []string
		for _, b := range back {
			if !on[kitOf(b)] {
				still = append(still, clothingName(kitOf(b)))
			}
		}
		res.Removed = still
		res.Note = strings.TrimSpace(res.Note + " The new piece didn't go on, so what it was replacing was put back on.")
		if len(still) > 0 {
			res.Note += " Couldn't put back: " + strings.Join(still, ", ") + "."
		}
		outfitTxNote(fmt.Sprintf("%s: %q refused: previous clothes put back (%d of %d)", npcName(pid), requested, len(back)-len(still), len(back)))
	}
	res.Missing = bodyGone(pid, items, rm)
	res.IdentityPreserved = len(res.Missing) == 0
	res.Actual = wornPieces(items)
	res.ActualDesc = piecesText(res.Actual)
	switch {
	case len(add) == 0 && len(res.Removed) > 0:
		res.Status = "applied"
	case len(add) == 0:
		res.Status = "rejected"
		res.Note = "nothing came off"
	case len(res.Applied) == 0:
		res.Status = "rejected"
	case len(res.Rejected) > 0:
		res.Status = "partially_applied"
	case repaired:
		res.Status = "repaired"
	default:
		res.Status = "applied"
	}
	commitWorn(who, pid, res.Actual, keep && !unstable && res.IdentityPreserved)
	outfitTxNote(fmt.Sprintf("%s: %q → %s (on: %s; refused: %s)", npcName(pid), requested, res.Status, strings.Join(res.Applied, ", "), strings.Join(res.Rejected, ", ")))
	return res
}

func piecesText(p []clothPiece) string {
	var n []string
	for _, x := range p {
		n = append(n, x.Name)
	}
	if len(n) == 0 {
		return "nothing (naked)"
	}
	return strings.Join(n, ", ")
}

// commitWorn: the verified reading becomes what's known they wear (and, when stable, a companion's kept outfit).
func commitWorn(who, pid string, pcs []clothPiece, keep bool) {
	key := wornKey(firstNonEmpty(map[bool]string{true: "player"}[who == "player"], pid))
	wornMu.Lock()
	worn[key] = wornSet{Names: strings.Split(piecesText(pcs), ", "), At: time.Now()}
	wornMu.Unlock()
	if keep && who != "player" && C().OutfitKeep {
		if n := npcSnapshot(pid); n.Key != "" && isCompanionNPC(n) {
			ids := pieceItems(pcs)
			withNPC(n.Key, func(x *NPC) { x.KeptClothes = ids })
		}
	}
	if who != "player" {
		if n := npcSnapshot(pid); n.Key != "" {
			desc := piecesText(pcs)
			withNPC(n.Key, func(x *NPC) { x.OutfitDesc, x.OutfitDescAt = desc, time.Now() }) // a stale description never outlives a verified change
		}
	}
}

// outfitErr: an error for callers that only take one, from a result that didn't put anything on.
func outfitErr(r outfitResult) error {
	if r.ok() {
		return nil
	}
	switch r.Status {
	case "rolled_back":
		return errors.New("it took part of their face or hair with it, so it came off again")
	case "unverified":
		return errors.New("the change couldn't be checked (" + firstNonEmpty(r.Note, "no reading") + ")")
	}
	if len(r.Rejected) > 0 {
		return errors.New("the game wouldn't put " + strings.Join(r.Rejected, ", ") + " on them")
	}
	return errors.New(firstNonEmpty(r.Note, "nothing changed"))
}

// outfitResultLine: what to tell the speaker / the event bus.
func outfitResultLine(r outfitResult) string {
	switch r.Status {
	case "applied", "repaired":
		return "now wearing " + strings.Join(r.Applied, ", ")
	case "partially_applied":
		return "put on " + strings.Join(r.Applied, ", ") + "; couldn't put on " + strings.Join(r.Rejected, ", ")
	case "rolled_back":
		return "tried " + strings.Join(r.Selected, ", ") + ", but it came off again (it took part of their face or hair)"
	case "unverified":
		return "changed, but it couldn't be checked"
	}
	return "couldn't put on " + firstNonEmpty(strings.Join(r.Rejected, ", "), r.Requested)
}

func outfitTxRecent() []string {
	outfitTxLog.Lock()
	defer outfitTxLog.Unlock()
	return append([]string(nil), outfitTxLog.l...)
}

// outfitReport (2.2.36): the verified result goes out: outfit_changed (only when something really changed) with
// what was asked, applied, refused and really worn; and when what they agreed to put on didn't go on, the one
// changing says so (one line, only then: no AI call for a change that worked).
func outfitReport(n NPC, pid, name, requested string, r outfitResult, verb string) {
	payload := map[string]any{"actor_id": pid, "requested_outfit": requested, "applied_components": r.AppliedKits,
		"rejected_components": r.RejectedKits, "actual_components": pieceItems(r.Actual), "actual_description": r.ActualDesc,
		"status": r.Status, "identity_preserved": r.IdentityPreserved}
	if r.ok() {
		txt := fmt.Sprintf("%s %s %s", name, verb, strings.Join(r.Applied, ", "))
		if r.Status == "partially_applied" {
			txt += " (couldn't put on " + strings.Join(r.Rejected, ", ") + ")"
		}
		if pid != n.ID {
			txt += " (" + n.Name + " dressed them)"
		}
		emitEvent("outfit_changed", payload, n.ID, pid, EmitOpts{Text: txt, ShortLived: true, Importance: 2})
	}
	publish("action", n.Name, fmt.Sprintf("%s: %s", name, outfitResultLine(r)), map[string]any{"outfit": payload})
	if r.Status == "applied" || r.Status == "repaired" || r.Status == "unverified" || pid != n.ID {
		return
	}
	what := firstNonEmpty(strings.Join(r.Rejected, ", "), requested)
	trig := "(You went to put on " + what + ", but it didn't go on"
	if r.Status == "rolled_back" {
		trig += " (it wouldn't sit right, so you took it back off)"
	}
	if r.Status == "partially_applied" {
		trig += "; you did put on " + strings.Join(r.Applied, ", ")
	}
	trig += ". Say so in a few words, in your own voice, to whoever asked. Don't claim you're wearing it.)"
	id := n.ID
	requestSpeak(P1Directed, "outfit-failed", trig, 0, func(t *SpeechTurn) { npcRespondT(id, "player", trig, 1, t) })
}
