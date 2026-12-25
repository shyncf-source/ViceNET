package main

import (
	"fmt"
	"sync"
	"time"
)

// ChangeOutfit (2.1.8): someone changes into other clothes on purpose. GTA VI dresses a ped from its outfit key
// (12 bytes: bytes 0-3 the outfit hash = which of the model's looks, bytes 4-7 the model's outfit table, bytes 8-11
// four flags); nothing known lets a plugin swap only the clothes on a ped that's already standing there. So the
// person is swapped for a fresh copy of themselves at the same spot: the same model spawned WITHOUT their saved
// key (the game picks one of that model's looks), then the old ped is removed. Their record, memories, car and
// companionship carry over; the new look is read and kept (looks.go captureOutfits), so they come back in it.
// The look is the whole variant: clothes, and often hair (sometimes the face) change with it.

var (
	outfitChMu   sync.Mutex
	outfitChLast = map[string]time.Time{}
)

func outfitChangeCooling(key string) bool {
	outfitChMu.Lock()
	defer outfitChMu.Unlock()
	return time.Since(outfitChLast[key]) < 10*time.Minute
}

// changeOutfit: the swap. "" on success, else why not.
// (2.2.36) LEGACY and unreachable: nothing calls changeOutfit any more (ChangeOutfit uses dressOutfitR, through the
// verified outfit transaction). It respawns the person and can change their hair and face; it's kept only so old
// plugin code that names it still builds. TestLegacyChangeOutfitUnreachable checks no caller comes back.
func changeOutfit(key string) string {
	n := npcSnapshot(key)
	s := currentWorld()
	if s == nil || n.Key == "" || n.ModelKey == "" {
		return "their model isn't known"
	}
	p, ok := s.ped(n.ID)
	if !ok || p.Dead || p.Veh {
		return "they aren't standing here"
	}
	outfitChMu.Lock()
	outfitChLast[n.Key] = time.Now()
	outfitChMu.Unlock()
	comp := isCompanionNPC(n)
	old := n.ID
	id, err := spawnAt("SPAWN", n.ModelKey, p.X, p.Y, p.Z, p.H) // no outfit key: the game dresses them
	if err != nil && !spawnSurelyNothing(err) {
		// the spawner may have made them without saying so: a new ped of their model right there is the one
		time.Sleep(2 * time.Second)
		if w := currentWorld(); w != nil {
			for _, q := range w.Peds {
				if q.ID != old && !q.Dead && sameModel(q.MK, n.ModelKey) && npcSnapshot(q.ID).VNID == "" &&
					(q.X-p.X)*(q.X-p.X)+(q.Y-p.Y)*(q.Y-p.Y) < 9 {
					id, err = q.ID, nil
					break
				}
			}
		}
	}
	if err != nil {
		return "the new look couldn't be spawned (" + err.Error() + ")"
	}
	for t0 := time.Now(); time.Since(t0) < 3*time.Second; time.Sleep(200 * time.Millisecond) {
		if w := currentWorld(); w != nil {
			if _, seen := w.ped(id); seen {
				break
			}
		}
	}
	despawnPed(old) // (2.2.10) checked: never two of them
	linkEntity(n.Key, id)
	keepAlive(id)
	withNPC(n.Key, func(x *NPC) {
		x.Outfit, x.OutfitMK, x.OutfitDesc = "", "", "" // the new look is read and kept from here (captureOutfits)
		x.Despawned, x.Waiting = false, false
		x.Memories = append(x.Memories, time.Now().Format("Jan 2 15:04")+": You changed into a different outfit.")
	})
	if comp {
		sendCmd("ACT", companionCmd(), id, noID, "")
	}
	emitEvent("outfit_changed", map[string]any{}, id, "", EmitOpts{Text: n.Name + " changed into a different outfit", ShortLived: true, Importance: 1})
	docWrite("looks", fmt.Sprintf("%s changed outfits (new ped %s; the old one removed)", n.Name, id))
	return ""
}
