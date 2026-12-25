package main

// (2.2.39) The game's own clothing slots.
//
// Each clothing item in GTA VI sits in one or more body slots (shirt, undershirt, overshirt, sweater, jacket, legs,
// full body, feet, socks, head, helmet...). Two items in the same slot can't both be worn: the second replaces the
// first. Hot-CofVIe reads every item's slots from the game's item database in memory (its `catalogue` command) and
// writes them to plugins\hotcofvie\clothing_catalogue.tsv; the slot names are in its categories.ini. ViceNet reads
// those files when they're there (nothing of Hot-CofVIe's is copied or shipped, and Hot-CofVIe isn't required);
// without them, the slots come from each item's category (2.2.38), as before.
//
// The slot hashes below are facts about the game (checked against the catalogue of build 1.0.2.1: shirt 025DD593 on
// 1,082 items, feet 85FC2386 on 884, legs 7B3AF719 on 834...). 1B69504D, which every item carries, is left out.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	slotShirt      = "025DD593"
	slotUndershirt = "3EDC3C10"
	slotOvershirt  = "F3C4B861"
	slotSweater    = "106D71BA"
	slotJacket     = "022BD537"
	slotLegs       = "7B3AF719"
	slotFullBody   = "1023711E"
	slotFeet       = "85FC2386"
	slotSocks      = "74B680FB"
	slotHead       = "A037E99F"
	slotHelmet     = "54C8D2BE"
	slotEveryItem  = "1B69504D" // on every item: says nothing
)

// slotNames: the game's slots by hash (the names Hot-CofVIe's categories.ini gives them, read again from it when
// it's there).
var slotNames = map[string]string{
	"A037E99F": "Head", "54C8D2BE": "Helmet", "671DF70D": "Face", "31EF8D0C": "Mask", "1078A25F": "Headphones",
	"5F8D7725": "Ears", "A94CDCC3": "Neck", "025DD593": "Shirt", "3EDC3C10": "Undershirt", "F3C4B861": "Overshirt",
	"106D71BA": "Sweater", "022BD537": "Jacket", "F3D6B88D": "Vest", "9FD13851": "Armour", "01ADD2EE": "Wrist",
	"0C065C44": "Fingers", "F5DA1B9E": "Hand", "7B3AF719": "Legs", "2D09B655": "Body (swimwear)", "1023711E": "Full body",
	"1F96FF02": "Towel", "75EB6957": "Underwear", "74B680FB": "Socks", "85FC2386": "Feet",
}

var (
	slotOnce   sync.Once
	itemSlots  = map[string][]string{} // item short id -> its slots (from the game, through Hot-CofVIe's catalogue)
	slotSource string                  // where they were read from ("" = not found: slots from categories)
)

// hotCofVIeDir: Hot-CofVIe's folder next to ViceNet's (plugins\hotcofvie), when it's installed.
func hotCofVIeDir() string {
	for _, d := range []string{filepath.Join(baseDir, "..", "hotcofvie"), filepath.Join(baseDir, "hotcofvie"), filepath.Join(baseDir, "..", "..", "plugins", "hotcofvie")} {
		if st, err := os.Stat(filepath.Join(d, "clothing_catalogue.tsv")); err == nil && !st.IsDir() {
			return d
		}
	}
	return ""
}

func loadItemSlots() {
	slotOnce.Do(func() {
		d := hotCofVIeDir()
		if d == "" {
			return
		}
		n := readSlotCatalogue(filepath.Join(d, "clothing_catalogue.tsv"))
		if n > 0 {
			slotSource = filepath.Join(d, "clothing_catalogue.tsv")
			logf("clothing slots: %d items' slots from Hot-CofVIe's catalogue (the game's item database)", n)
		}
		readSlotNames(filepath.Join(d, "categories.ini"))
	})
}

// readSlotCatalogue: "item <tab> category <tab> slots (space separated) <tab> fits <tab> category name".
func readSlotCatalogue(path string) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	n := 0
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		c := strings.Split(line, "\t")
		if len(c) < 3 || len(c[0]) != 8 || !isHex(c[0]) {
			continue
		}
		var sl []string
		for _, s := range strings.Fields(c[2]) {
			s = strings.ToUpper(s)
			if len(s) == 8 && isHex(s) && s != slotEveryItem {
				sl = append(sl, s)
			}
		}
		if len(sl) > 0 {
			itemSlots[strings.ToUpper(c[0])] = sl
			n++
		}
	}
	return n
}

// readSlotNames: the [slots] section of categories.ini ("HASH = Name"), when it renames one.
func readSlotNames(path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	in := false
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "[") {
			in = strings.EqualFold(l, "[slots]")
			continue
		}
		if !in || l == "" || strings.HasPrefix(l, ";") {
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		k, v = strings.ToUpper(strings.TrimSpace(k)), strings.TrimSpace(v)
		if ok && len(k) == 8 && isHex(k) && v != "" && len(v) < 40 {
			slotNames[k] = v
		}
	}
}

func isHex(s string) bool {
	return s != "" && strings.Trim(strings.ToUpper(s), "0123456789ABCDEF") == ""
}

// slotsOf: the game's slots of an item (8 or 16 hex), nil when they aren't known.
func slotsOf(id string) []string {
	loadItemSlots()
	return itemSlots[kitOf(id)]
}

// sharesSlot: two items with known slots that can't be worn together. known=false: one of them has no slot data.
func sharesSlot(a, b string) (conflict, known bool) {
	sa, sb := slotsOf(a), slotsOf(b)
	if len(sa) == 0 || len(sb) == 0 {
		return false, false
	}
	for _, x := range sa {
		for _, y := range sb {
			if x == y {
				return true, true
			}
		}
	}
	return false, true
}

// pieceConflicts (2.2.39): a new item replaces a worn one: the game's slots when both are known (exact: a jacket and
// a hoodie that share no slot both stay on; two items on one slot never), else their categories (2.2.38).
func pieceConflicts(newID, newCat, wornID, wornCat string) bool {
	if kitOf(newID) == kitOf(wornID) {
		return false
	}
	if c, known := sharesSlot(newID, wornID); known {
		return c
	}
	return conflicts(newCat)[wornCat]
}

// slotNamesOf: the slot names of an item, for the dashboard.
func slotNamesOf(id string) []string {
	var out []string
	for _, s := range slotsOf(id) {
		out = append(out, firstNonEmpty(slotNames[s], s))
	}
	return out
}

// slotTaken: a worn item shares a game slot with one of the items going on.
func slotTaken(add []string, worn string) bool {
	for _, a := range add {
		if c, _ := sharesSlot(a, worn); c && kitOf(a) != kitOf(worn) {
			return true
		}
	}
	return false
}

// (2.2.39) IS_META_PED_USING_COMPONENT (0xB9548C32BD16DC09, a ped and a 32-bit hash -> bool, in build 1.0.2.1's
// native table). The game doesn't say what the hash is, so ViceNet finds out on a real ped: it asks with the slots
// and the item ids of what they're known to wear (the worn list), and with ones they don't, and keeps the reading
// that matches every time (twice in a row before it's trusted; any later mismatch turns it off for the session).
// It's then a second check after every outfit change: an item the worn list says is on but the game says isn't
// in use is noted. The worn list stays the authority.
var (
	metaUseMu   sync.Mutex
	metaMode    = "" // "", "slot", "item", "off"
	metaAgree   = map[string]int{}
	metaBusy    bool
	metaLastWhy string
)

func metaUse(pid string, hashes []string) ([]int, error) {
	if pid == "" || len(hashes) == 0 {
		return nil, fmt.Errorf("nothing to ask")
	}
	req, ch := newReq()
	sendCmd("METAUSE", req, pid, strings.Join(hashes, ","))
	b, err := awaitReply(req, ch, 3*time.Second)
	if err != nil {
		return nil, fmt.Errorf("the game didn't answer")
	}
	var r struct {
		Ok bool  `json:"ok"`
		R  []int `json:"r"`
	}
	if json.Unmarshal(b, &r) != nil || !r.Ok || len(r.R) != len(hashes) {
		return nil, fmt.Errorf("couldn't be asked here")
	}
	return r.R, nil
}

// metaCalibrate: with what pid wears (items: 16-hex keys), work out what the native's hash means.
func metaCalibrate(pid string, items []string) {
	metaUseMu.Lock()
	if metaMode == "slot" || metaMode == "item" || metaMode == "off" || metaBusy {
		metaUseMu.Unlock()
		return
	}
	metaBusy = true
	metaUseMu.Unlock()
	defer func() { metaUseMu.Lock(); metaBusy = false; metaUseMu.Unlock() }()
	loadItemSlots()
	wornSlot, wornItem := map[string]bool{}, map[string]bool{}
	for _, it := range items {
		k := kitOf(it)
		if sl := itemSlots[k]; len(sl) > 0 {
			wornItem[k] = true
			for _, s := range sl {
				wornSlot[s] = true
			}
		}
	}
	if len(wornItem) < 3 {
		return
	}
	var ask []string
	var want []int
	var kind []string
	add := func(h string, w int, k string) { ask, want, kind = append(ask, h), append(want, w), append(kind, k) }
	n := 0
	for s := range wornSlot {
		if n++; n <= 5 {
			add(s, 1, "slot")
		}
	}
	n = 0
	for s := range slotNames {
		if !wornSlot[s] && n < 5 {
			add(s, 0, "slot")
			n++
		}
	}
	n = 0
	for k := range wornItem {
		if n++; n <= 5 {
			add(k, 1, "item")
		}
	}
	n = 0
	for k := range itemSlots {
		if !wornItem[k] && n < 5 {
			add(k, 0, "item")
			n++
		}
	}
	got, err := metaUse(pid, ask)
	if err != nil {
		return
	}
	match := map[string]bool{"slot": true, "item": true}
	for i := range ask {
		if got[i] < 0 {
			metaUseMu.Lock()
			metaMode, metaLastWhy = "off", "the game faulted on it"
			metaUseMu.Unlock()
			logf("IS_META_PED_USING_COMPONENT: faulted: not used")
			return
		}
		if got[i] != want[i] {
			match[kind[i]] = false
		}
	}
	metaUseMu.Lock()
	defer metaUseMu.Unlock()
	switch {
	case match["slot"] && !match["item"]:
		metaAgree["slot"]++
		metaAgree["item"] = 0
	case match["item"] && !match["slot"]:
		metaAgree["item"]++
		metaAgree["slot"] = 0
	default:
		metaAgree["slot"], metaAgree["item"] = 0, 0
		metaAgree["miss"]++
		if metaAgree["miss"] >= 4 {
			metaMode, metaLastWhy = "off", "its answers didn't match what people wear (slots or items)"
			logf("IS_META_PED_USING_COMPONENT: answers don't match the worn lists: not used")
		}
		return
	}
	for m, c := range metaAgree {
		if (m == "slot" || m == "item") && c >= 2 {
			metaMode, metaLastWhy = m, "matched what people wear, twice"
			logf("IS_META_PED_USING_COMPONENT: the hash is a clothing %s: used as a second check after outfit changes", m)
		}
	}
}

// metaCheckApplied: the game's own check of items the worn list says went on. Returns those it says aren't in use.
func metaCheckApplied(pid string, kits []string) []string {
	metaUseMu.Lock()
	mode := metaMode
	metaUseMu.Unlock()
	if (mode != "slot" && mode != "item") || len(kits) == 0 {
		return nil
	}
	var ask, of []string
	for _, k := range kits {
		if mode == "item" {
			ask, of = append(ask, kitOf(k)), append(of, k)
		} else if sl := slotsOf(k); len(sl) > 0 {
			ask, of = append(ask, sl[0]), append(of, k)
		}
	}
	if len(ask) == 0 {
		return nil
	}
	got, err := metaUse(pid, ask)
	if err != nil {
		return nil
	}
	var not []string
	for i, g := range got {
		if g == 0 {
			not = append(not, of[i])
		}
	}
	if len(not) > 0 && len(not) == len(ask) && len(ask) >= 2 { // it disagrees with everything: it's wrong, not the clothes
		metaUseMu.Lock()
		metaAgree[mode] = 0
		metaMode, metaLastWhy = "", "disagreed with the worn list on every item: being worked out again"
		metaUseMu.Unlock()
		return nil
	}
	return not
}

func metaStatus() map[string]any {
	metaUseMu.Lock()
	defer metaUseMu.Unlock()
	return map[string]any{"mode": metaMode, "why": metaLastWhy, "slot_source": slotSource, "items_with_slots": len(itemSlots)}
}
