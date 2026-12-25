package main

// outfits.go (2.1.74): ViceNet's own clothes, without the Hot-CofVIe bridge. ViceNet.asi reads what a person
// wears (CLOTHLS: the game's outfit collection of them, every item) and dresses them (CLOTHSET: the new list put on
// with the game's own outfit tasks); this side knows the pieces by the game's clothing catalogue
// (gamedata\runtime\items\clothing.tsv) and does the rest:
//   - see someone's pieces (the NPC page; what everyone around sees on them)
//   - put pieces on ("a black bandana", several comma-separated), matched on this PC against the catalogue's names,
//     styles and colours; a piece of the same kind comes off first (a new shirt replaces the shirt)
//   - take off one piece, a group (top, bottom, shoes, hat, glasses, jewellery, underwear...), the outfit (all but
//     underwear) or everything
//   - put their own clothes back on (what they first had on when ViceNet saw them)
//   - copy someone's outfit
//   - companions keep their outfit: put back on when it's gone (a new game, a respawn, rejoining you)
//   - dressing for the place: rules (place words -> pieces to wear and groups to take off) that companions follow
//     when you arrive somewhere (the beach: swimwear), and their own clothes back when you leave
// Pieces are for men's or women's bodies. When Hot-CofVIe is installed its catalogue's fits are read
// (plugins\hotcofvie\clothing_catalogue.tsv, L/J); otherwise the piece's name decides (bikini, dress, skirt...).

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type OutfitRule struct {
	Name    string   `json:"name"`
	On      bool     `json:"on"`
	Words   []string `json:"words"` // in the place's name or kind (or the weather)
	Wear    []string `json:"wear"`  // pieces to put on, described ("swimwear")
	TakeOff []string `json:"off"`   // groups or kinds to take off ("top", "shoes")
	Not     []string `json:"not"`   // places with these words don't count ("pool hall")
}

func defaultOutfitRules() []OutfitRule {
	return []OutfitRule{
		{Name: "Beach and pool", On: true, Words: []string{"beach", "pool", "lagoon", "surf", "swim"}, Wear: []string{"swimwear"}, TakeOff: []string{"top", "bottom", "full", "outerwear", "feet", "hat"}, Not: []string{"pool hall", "billiard", "carpool", "whirlpool", "car wash"}},
		{Name: "Gym", On: false, Words: []string{"gym", "fitness"}, Wear: []string{"tank top", "shorts"}, TakeOff: []string{"outerwear", "full"}},
		{Name: "Rain", On: false, Words: []string{"rain", "storm", "drizzle", "thunder"}, Wear: []string{"jacket"}},
	}
}

type clothPiece struct {
	Item     string `json:"item"` // 16 hex digits: state and kit, as the game has it
	ID       string `json:"id"`   // the kit's 8 hex digits (the catalogue's id)
	Name     string `json:"name"`
	Category string `json:"category"`
}

// kinds: the words people use for groups of pieces, and the catalogue categories they mean.
var clothGroups = map[string][]string{
	"top":        {"T-shirts & shirts", "Undershirts & tanks", "Overshirts (open)", "Sweatshirts", "Hoodies", "Jackets", "Vests"},
	"outerwear":  {"Overshirts (open)", "Sweatshirts", "Hoodies", "Jackets", "Vests"},
	"bottom":     {"Pants & jeans", "Shorts", "Skirts"},
	"full":       {"Dresses", "Jumpsuits", "Swimwear", "Towels"},
	"underwear":  {"Underwear"},
	"feet":       {"Shoes", "Socks"},
	"hat":        {"Hats & caps", "Helmets"},
	"head":       {"Hats & caps", "Helmets", "Headphones"},
	"face":       {"Glasses & face", "Masks"},
	"glasses":    {"Glasses & face"},
	"mask":       {"Masks"},
	"jewelry":    {"Watches & bracelets", "Rings", "Necklaces", "Earrings"},
	"hands":      {"Hand items"},
	"armor":      {"Body armour"},
	"headphones": {"Headphones"},
}
var clothWords = map[string]string{ // word -> group or category
	"shirt": "T-shirts & shirts", "shirts": "T-shirts & shirts", "tshirt": "T-shirts & shirts", "t-shirt": "T-shirts & shirts", "tee": "T-shirts & shirts", "blouse": "T-shirts & shirts", "polo": "T-shirts & shirts", "jersey": "T-shirts & shirts",
	"tank": "Undershirts & tanks", "tanktop": "Undershirts & tanks", "undershirt": "Undershirts & tanks", "camisole": "Undershirts & tanks", "crop": "Undershirts & tanks",
	"overshirt": "Overshirts (open)", "flannel": "Overshirts (open)", "sweatshirt": "Sweatshirts", "sweater": "Sweatshirts", "jumper": "Sweatshirts", "crewneck": "Sweatshirts",
	"hoodie": "Hoodies", "hoody": "Hoodies", "jacket": "Jackets", "coat": "Jackets", "blazer": "Jackets", "windbreaker": "Jackets", "parka": "Jackets", "vest": "Vests", "gilet": "Vests",
	"pants": "Pants & jeans", "trousers": "Pants & jeans", "jeans": "Pants & jeans", "leggings": "Pants & jeans", "joggers": "Pants & jeans", "sweatpants": "Pants & jeans", "slacks": "Pants & jeans",
	"shorts": "Shorts", "skirt": "Skirts", "miniskirt": "Skirts", "dress": "Dresses", "gown": "Dresses", "jumpsuit": "Jumpsuits", "overalls": "Jumpsuits", "romper": "Jumpsuits",
	"swimwear": "Swimwear", "swimsuit": "Swimwear", "bikini": "Swimwear", "trunks": "Swimwear", "towel": "Towels",
	"underwear": "underwear", "bra": "Underwear", "panties": "Underwear", "briefs": "Underwear", "boxers": "Underwear", "thong": "Underwear", "lingerie": "Underwear",
	"socks": "Socks", "shoes": "Shoes", "boots": "Shoes", "sneakers": "Shoes", "trainers": "Shoes", "heels": "Shoes", "sandals": "Shoes", "loafers": "Shoes", "flipflops": "Shoes", "feet": "feet", "footwear": "feet",
	"hat": "hat", "cap": "Hats & caps", "beanie": "Hats & caps", "fedora": "Hats & caps", "bandana": "Hats & caps", "helmet": "Helmets", "headphones": "Headphones",
	"glasses": "Glasses & face", "sunglasses": "Glasses & face", "shades": "Glasses & face", "goggles": "Glasses & face", "mask": "Masks", "balaclava": "Masks",
	"watch": "Watches & bracelets", "bracelet": "Watches & bracelets", "ring": "Rings", "rings": "Rings", "necklace": "Necklaces", "chain": "Necklaces", "earrings": "Earrings", "earring": "Earrings",
	"jewelry": "jewelry", "jewellery": "jewelry", "bling": "jewelry", "gloves": "Hand items", "armor": "Body armour", "armour": "Body armour", "kevlar": "Body armour",
	"top": "top", "tops": "top", "bottom": "bottom", "bottoms": "bottom", "outerwear": "outerwear", "face": "face", "head": "head",
}
var clothColours = []string{"red", "blue", "green", "yellow", "orange", "purple", "pink", "black", "white", "grey", "gray", "brown", "beige", "gold", "silver", "teal", "navy", "khaki", "cream", "tan", "maroon", "turquoise", "camo", "denim", "violet", "olive", "lime", "ivory"}

// catsFor: the catalogue categories a word means ("" when it isn't a clothes word).
func catsFor(word string) []string {
	w := clothWords[strings.ToLower(word)]
	if w == "" {
		return nil
	}
	if g, ok := clothGroups[w]; ok {
		return g
	}
	return []string{w}
}

func clothItemByID(id string) (clothingItem, bool) {
	id = strings.ToUpper(id)
	l := clothingItems()
	i := sort.Search(len(l), func(i int) bool { return l[i].ID >= id })
	if i < len(l) && l[i].ID == id {
		return l[i], true
	}
	return codeOnlyItem(id) // (2.1.77) a garment the game's clothing list doesn't have (Tara's helmet)
}

// codeOnlyItem (2.1.77): a piece that isn't in the game's clothing list but is a garment by its internal name
// (Hot-CofVIe's catalogue_names.tsv: GARMENT_S01_HELMETMOTOR_FR1_…), named and sorted from that name.
func codeOnlyItem(id string) (clothingItem, bool) {
	code := clothCodeName(id)
	if !strings.HasPrefix(code, "GARMENT_") && !strings.HasPrefix(code, "COSTUME_") {
		return clothingItem{}, false
	}
	if strings.Contains(code, "FINGERNAILS") || strings.Contains(code, "TOENAILS") || strings.Contains(code, "TEETH") {
		return clothingItem{}, false // the body's own (nails, teeth): never shown or taken off
	}
	words := splitCode(code)
	cat := "Other clothes"
	for _, w := range words {
		if c := codeCategory[w]; c != "" {
			cat = c
			break
		}
	}
	if strings.HasPrefix(code, "COSTUME_") {
		cat = "Outfit sets"
	}
	name := ""
	for _, w := range words {
		name += strings.ToUpper(w[:1]) + w[1:] + " "
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Piece"
	}
	return clothingItem{ID: strings.ToUpper(id), Category: cat, Name: name, Style: "not in the game's clothing list", MenuName: name + " (" + code + ")"}, true
}

var codeCategory = map[string]string{"helmet": "Helmets", "hat": "Hats & caps", "cap": "Hats & caps", "beanie": "Hats & caps", "bucket": "Hats & caps",
	"visor": "Hats & caps", "fedora": "Hats & caps", "bandana": "Hats & caps", "headband": "Hats & caps", "cowboy": "Hats & caps",
	"mask": "Masks", "masks": "Masks", "balaclava": "Masks", "wrap": "Masks", "gaiter": "Masks", "shades": "Glasses & face", "specs": "Glasses & face",
	"aviators": "Glasses & face", "headphones": "Headphones", "tshirt": "T-shirts & shirts", "shirt": "T-shirts & shirts", "polo": "T-shirts & shirts",
	"tanktop": "Undershirts & tanks", "bra": "Undershirts & tanks", "bikini": "Undershirts & tanks", "bodice": "Undershirts & tanks", "corset": "Undershirts & tanks",
	"bustier": "Undershirts & tanks", "jacket": "Jackets", "blazer": "Jackets", "bomber": "Jackets", "cardigan": "Jackets", "gilet": "Vests", "vest": "Vests",
	"hoodie": "Hoodies", "sweatshirt": "Sweatshirts", "pants": "Pants & jeans", "jeans": "Pants & jeans", "leggings": "Pants & jeans", "chinos": "Pants & jeans",
	"shorts": "Shorts", "skirt": "Skirts", "dress": "Dresses", "swimsuit": "Swimwear", "fullbody": "Jumpsuits", "jumpsuit": "Jumpsuits", "romper": "Jumpsuits",
	"boilersuit": "Jumpsuits", "bodysuit": "Jumpsuits", "undies": "Underwear", "thong": "Underwear", "gstring": "Underwear", "tights": "Underwear", "lingerie": "Underwear",
	"socks": "Socks", "shoes": "Shoes", "boots": "Shoes", "sneakers": "Shoes", "sandals": "Shoes", "flipflops": "Shoes", "loafers": "Shoes", "brogues": "Shoes",
	"clogs": "Shoes", "slippers": "Shoes", "watch": "Watches & bracelets", "bracelet": "Watches & bracelets", "bangle": "Watches & bracelets",
	"necklace": "Necklaces", "chain": "Necklaces", "pendant": "Necklaces", "earrings": "Earrings", "piercings": "Earrings", "piercing": "Earrings", "hoop": "Earrings",
	"armor": "Body armour", "gloves": "Hand items"}

// ---- men's and women's pieces

var (
	fitsOnce sync.Once
	fitsMap  map[string]string // id -> "L", "J" or "LJ"
)

func clothFits(id string) string {
	fitsOnce.Do(func() {
		fitsMap = map[string]string{}
		p := filepath.Join(filepath.Dir(baseDir), "hotcofvie", "clothing_catalogue.tsv")
		f, err := os.Open(p)
		if err != nil {
			return
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			c := strings.Split(sc.Text(), "\t")
			if len(c) >= 4 && len(c[0]) == 8 && !strings.HasPrefix(c[0], "#") {
				fitsMap[strings.ToUpper(c[0])] = strings.ToUpper(strings.TrimSpace(c[3]))
			}
		}
		logf("outfits: men's/women's fits read for %d pieces from Hot-CofVIe's catalogue", len(fitsMap))
	})
	return fitsMap[strings.ToUpper(id)]
}

var femaleWords = []string{"bikini", "bra", "dress", "skirt", "blouse", "heels", "camisole", "panties", "thong", "lingerie", "leggings", "one-piece", "bralette", "crop top", "halter", "tube top", "pumps", "stiletto", "sundress", "gown"}
var maleWords = []string{"trunks", "boxers", "board shorts", "tie", "suit jacket"}

// clothCodeName: the piece's internal name ("GARMENT_S01_TSHIRTCREWNECK_MR1_013_024"), from Hot-CofVIe's
// catalogue_names.tsv when it's installed; "" otherwise.
var (
	codeOnce sync.Once
	codeMap  map[string]string
	sexCode  = regexp.MustCompile(`_(M|F)R\d*_`)
)

func clothCodeName(id string) string {
	codeOnce.Do(func() {
		codeMap = map[string]string{}
		f, err := os.Open(filepath.Join(filepath.Dir(baseDir), "hotcofvie", "catalogue_names.tsv"))
		if err != nil {
			return
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			c := strings.Split(sc.Text(), "\t")
			if len(c) >= 2 && len(c[0]) == 8 {
				codeMap[strings.ToUpper(c[0])] = strings.ToUpper(strings.TrimSpace(c[1]))
			}
		}
		logf("outfits: internal piece names read for %d pieces from Hot-CofVIe's catalogue (MR = men's, FR = women's)", len(codeMap))
	})
	return codeMap[strings.ToUpper(id)]
}

// codeOnlyIDs (2.1.77): pieces with an internal name that the game's clothing list doesn't have.
func codeOnlyIDs() []string {
	clothCodeName("")
	known := map[string]bool{}
	for _, it := range clothingItems() {
		known[it.ID] = true
	}
	var out []string
	for id := range codeMap {
		if !known[id] {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// fitsSex: the piece can go on a man (male) or a woman. (2.1.74) First the internal name's MR (men's) or FR
// (women's), the surest sign; then Hot-CofVIe's L/J fits; then words in the piece's name.
func fitsSex(it clothingItem, male bool) bool {
	if m := sexCode.FindStringSubmatch(clothCodeName(it.ID)); m != nil {
		return (m[1] == "M") == male
	}
	if f := clothFits(it.ID); f != "" {
		if male {
			return strings.Contains(f, "J")
		}
		return strings.Contains(f, "L")
	}
	t := strings.ToLower(it.Name + " " + it.Style + " " + it.MenuName)
	for _, w := range femaleWords {
		if strings.Contains(t, w) {
			return !male
		}
	}
	for _, w := range maleWords {
		if strings.Contains(t, w) {
			return male
		}
	}
	return true
}

// ---- matching a description to a piece

func clothTokens(t string) []string {
	t = strings.ToLower(strings.ReplaceAll(t, "t-shirt", "tshirt"))
	var out []string
	for _, w := range strings.FieldsFunc(t, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') }) {
		if len(w) < 2 {
			continue
		}
		switch w {
		case "a", "an", "the", "my", "your", "his", "her", "some", "on", "put", "wear", "with", "and", "of", "pair", "new", "that", "this", "one", "for", "in", "into":
			continue
		}
		out = append(out, w)
	}
	return out
}

// matchCloth: the catalogue piece that best fits desc for a man or a woman (skip: ids not to pick). (2.1.76)
// clothmatch.go: kind first, then colour, then the words of the piece's real name.
func matchCloth(desc string, male bool, skip map[string]bool) (clothingItem, bool) {
	return findCloth(desc, male, skip)
}

// ---- reading and dressing (ViceNet.asi)

func clothPedID(who string) string {
	// (2.2.26) only "player" is the player. "" was too, so an employee who wasn't in the game (no ped id) was
	// dressed by dressing the player: "Make outfit the role's" put the role's outfit on Jason.
	if who == "" {
		return ""
	}
	if who == "player" {
		if s := currentWorld(); s != nil && s.Player.ID != "" {
			return s.Player.ID
		}
		return ""
	}
	if s := currentWorld(); s != nil {
		if _, ok := s.ped(who); ok {
			return who
		}
	}
	if n, ok := personaOrNPC(who); ok {
		if id := npcPedID(n); id != "" {
			return id
		}
	}
	// (2.1.76) a name ("Shelby", "Erin Webb", the player's name): the closest person around called that
	w := strings.ToLower(strings.TrimSpace(who))
	if s := currentWorld(); s != nil && w != "" {
		if strings.EqualFold(w, playerName()) || w == "me" || w == "you" {
			return s.Player.ID
		}
		best, bd := "", 1e9
		for _, p := range s.Peds {
			nm := strings.ToLower(npcName(p.ID))
			if nm == "" || p.Dead {
				continue
			}
			if nm == w || strings.HasPrefix(nm, w+" ") || strings.HasSuffix(nm, " "+w) {
				if d := s.distToPlayer(p); d < bd {
					best, bd = p.ID, d
				}
			}
		}
		if best != "" {
			return best
		}
	}
	return ""
}

// listWorn: every item the person has on (16 hex digits each, the body's own kits included).
func listWorn(pedID string) ([]string, error) {
	if pedID == "" {
		return nil, errors.New("they aren't around")
	}
	req, ch := newReq()
	sendCmd("CLOTHLS", req, pedID)
	b, err := awaitReply(req, ch, 4*time.Second)
	if err != nil {
		return nil, errors.New("the game didn't answer")
	}
	var r struct {
		Ok      bool     `json:"ok"`
		Items   []string `json:"items"`
		Clothes []string `json:"clothes"` // (2.1.79) the game's own clothing-only list (no body, head, hands, hair)
	}
	if json.Unmarshal(b, &r) != nil || !r.Ok {
		return nil, errors.New("what they wear can't be read here")
	}
	if r.Clothes != nil {
		gameClothMu.Lock()
		gameClothSeen = true
		for _, c := range r.Clothes {
			if len(c) == 16 {
				gameCloth[strings.ToUpper(c[8:])] = true
			}
		}
		gameClothMu.Unlock()
	}
	noteBody(pedID, r.Items) // (2.1.77)
	if r.Clothes != nil {
		noteOrigBody(pedID, r.Items, r.Clothes) // (2.1.85)
	}
	return r.Items, nil
}

// (2.1.79) kits the game itself lists as clothing (its outfit list without the managed kits: body, head,
// hands, hair, body shape), from every reading so far. A kit is the same item on anyone, so one set does.
// This is how the Outfit tab shows every piece of clothing, named or not, and never a face or a hand.
var (
	gameClothMu   sync.Mutex
	gameCloth     = map[string]bool{}
	gameClothSeen bool
)

func gameSaysCloth(kit string) (cloth, known bool) {
	gameClothMu.Lock()
	defer gameClothMu.Unlock()
	return gameCloth[strings.ToUpper(kit)], gameClothSeen
}

// wornPieces: the clothes among the items (the ones the catalogue knows); the rest are the body's own.
func wornPieces(items []string) []clothPiece {
	var out []clothPiece
	for _, it := range items {
		if len(it) != 16 {
			continue
		}
		id := strings.ToUpper(it[8:])
		ci, ok := clothItemByID(id)
		cloth, known := gameSaysCloth(id)
		if known && !cloth {
			continue // (2.1.79) the game says it's body, head, hands or hair
		}
		if !ok || strings.HasPrefix(ci.Category, "Unknown") {
			if cloth { // (2.1.79) clothing by the game's word, with no name in any catalogue: shown by its id
				out = append(out, clothPiece{Item: strings.ToUpper(it), ID: id, Name: "Clothing " + id + " (no name)", Category: "Clothing (no name)"})
			}
			continue
		}
		out = append(out, clothPiece{Item: strings.ToUpper(it), ID: id, Name: clothingName(id), Category: ci.Category})
	}
	return out
}

var clothBusy sync.Map // ped id -> true while a change is under way

// clothSet: puts add on (16-hex items, or 8-hex kits in the base state) and takes rm off (8-hex kits).
func clothSet(pedID string, add, rm []string) error {
	_, err := clothSetMode(pedID, "", add, rm)
	return err
}

// clothSetMode (2.2.4): mode "first:" puts the add list in before everything they have on (their own body
// first: a piece of clothing that won't sit with it is the one left out). Returns the kits the game wouldn't take.
func clothSetMode(pedID, mode string, add, rm []string) ([]string, error) {
	return clothSetModeX(pedID, mode, add, rm, true)
}

// clothSetModeX (2.2.36): asyncRepair false = the caller (outfitTx) checks and repairs their body itself, in order,
// before anything is saved; true = the old behaviour (bodyRepair in the background) for the low-level callers.
func clothSetModeX(pedID, mode string, add, rm []string, asyncRepair bool) ([]string, error) {
	if pedID == "" {
		return nil, errors.New("they aren't around")
	}
	// (2.2.10) a piece of their own body (face, hair, skin: in their own body as first read) is never taken off,
	// whatever asked for it: the game wouldn't take it back afterwards
	if len(rm) > 0 {
		own := map[string]bool{}
		for _, o := range ownBody(pedID) {
			if len(o) == 16 {
				own[strings.ToUpper(o[8:])] = true
			}
		}
		if len(own) > 0 {
			keep := rm[:0:0]
			for _, r := range rm {
				k := strings.ToUpper(r)
				if len(k) == 16 {
					k = k[8:]
				}
				if !own[k] {
					keep = append(keep, r)
				}
			}
			rm = keep
		}
	}
	if len(add) == 0 && len(rm) == 0 {
		return nil, nil
	}
	// (2.2.4) clothing the game won't keep on with their own face is never put back on them
	if mode == "" && len(add) > 0 {
		if n := npcSnapshot(pedID); len(n.FaceClash) > 0 {
			clash := map[string]bool{}
			for _, c := range n.FaceClash {
				clash[strings.ToUpper(c)] = true
			}
			keep := add[:0:0]
			for _, a := range add {
				k := strings.ToUpper(a)
				if len(k) == 16 {
					k = k[8:]
				}
				if !clash[k] {
					keep = append(keep, a)
				}
			}
			add = keep
			if len(add) == 0 && len(rm) == 0 {
				return nil, nil
			}
		}
	}
	// (2.1.85) their own hair, face and body are never taken off by a change of clothes (a kit the game once
	// listed as clothing on someone could be hair: "everything else off" for a new outfit took the hair with it).
	// Only fixFace takes body items off, and only ones that aren't theirs.
	if len(rm) > 0 && !clothRepairing(pedID) {
		own := map[string]bool{}
		for _, o := range ownBody(pedID) {
			if len(o) == 16 {
				own[strings.ToUpper(o[8:])] = true
			}
		}
		keep := rm[:0:0]
		for _, r := range rm {
			k := strings.ToUpper(r)
			if len(k) == 16 {
				k = k[8:]
			}
			// (2.1.87) only their own: 2.1.85 also kept every GROOM-named item on, and one the game puts on
			// with a hat (not theirs) then stayed on after the hat came off
			if own[k] {
				continue
			}
			keep = append(keep, r)
		}
		rm = keep
		if len(add) == 0 && len(rm) == 0 {
			return nil, nil
		}
	}
	// (2.1.88) another change still under way (the face-and-hair check after the last one): this one waits its
	// turn, up to 20 s, instead of failing with "already changing"
	got := false
	for i := 0; i < 40; i++ {
		if _, busy := clothBusy.LoadOrStore(pedID, true); !busy {
			got = true
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !got {
		return nil, errors.New("already changing")
	}
	defer clothBusy.Delete(pedID)
	j := func(l []string) string {
		if len(l) == 0 {
			return "-"
		}
		return strings.Join(l, ",")
	}
	req, ch := newReq()
	sendCmd("CLOTHSET", req, pedID, mode+j(add), j(rm))
	b, err := awaitReply(req, ch, 25*time.Second)
	if err != nil {
		return nil, errors.New("the game didn't finish dressing them")
	}
	var r struct {
		Ok  bool     `json:"ok"`
		Why string   `json:"why"`
		Bad []string `json:"bad"`
	}
	if json.Unmarshal(b, &r) != nil {
		return nil, errors.New("bad answer from the game")
	}
	if len(r.Bad) > 0 { // (2.1.88) items the game's outfit wouldn't take: they drop off whoever wore them
		docWrite("outfits", fmt.Sprintf("%s: the game's outfit wouldn't take %d item(s): %v", npcName(pedID), len(r.Bad), r.Bad))
	}
	if !r.Ok {
		return r.Bad, errors.New(firstNonEmpty(r.Why, "the game refused"))
	}
	clothChanged.Store(pedID, time.Now()) // (2.1.76) the keep check leaves a fresh change alone
	if len(add) > 0 && !clothRepairing(pedID) {
		clothExpect.Store(pedID, len(add))
	}
	if !clothRepairing(pedID) {
		headOff := false
		for _, r := range rm {
			if it, ok := clothItemByID(r); ok && (it.Category == "Helmets" || it.Category == "Hats & caps" || it.Category == "Masks" || it.Category == "Glasses & face" || it.Category == "Outfit sets") {
				headOff = true
			}
		}
		if asyncRepair {
			go bodyRepair(pedID, rm, headOff)
		}
	}
	return r.Bad, nil
}

// clothExpect (2.1.77): ped id -> pieces just put on. Tara was announced "out naked" after copying Erin's
// outfit: her clothes were read 0.6 s after the change, before the game had them on, and nothing was there.
var clothExpect sync.Map

// ---- the face and hair kept (2.1.77)
// The body's own kits (face, hair, skin, tattoos: everything that isn't clothing) are remembered the first
// times they're read with nothing on the head. After any change, once nothing is on the head (no helmet,
// mask or hat), any of them that went missing is put straight back: taking a helmet off sometimes left them
// without a face.

var (
	bodyMu    sync.Mutex
	bodyKits  = map[string]map[string]string{} // ped id -> kit -> the 16-hex item
	bodyFixMu sync.Map                         // ped id -> true while a repair runs
)

func isClothKit(kit string) bool {
	if cloth, known := gameSaysCloth(kit); known { // (2.1.79) the game's own word
		return cloth
	}
	if it, ok := clothItemByID(kit); ok && !strings.HasPrefix(it.Category, "Unknown") {
		return true
	}
	return false
}

func headCovered(items []string) bool {
	for _, p := range wornPieces(items) {
		if p.Category == "Helmets" || p.Category == "Masks" || p.Category == "Hats & caps" {
			return true
		}
	}
	return false
}

// noteBody: the body kits in a reading, remembered (only with nothing on the head).
func noteBody(pedID string, items []string) {
	if pedID == "" || headCovered(items) {
		return
	}
	bodyMu.Lock()
	defer bodyMu.Unlock()
	m := bodyKits[pedID]
	if m != nil {
		return // (2.1.85) the first clean reading only: later ones can hold what the game swapped in
	}
	m = map[string]string{}
	bodyKits[pedID] = m
	for _, it := range items {
		if len(it) == 16 && !isClothKit(it[8:]) {
			m[strings.ToUpper(it[8:])] = strings.ToUpper(it)
		}
	}
}

func clothRepairing(pedID string) bool { _, b := bodyFixMu.Load(pedID); return b }

// (2.1.85) Their own body, kept for good. The game lists everything a person has on two ways: all of it, and
// clothing only. What's in the first and not the second is their body's own: face (the head), hair, hands, skin,
// body shape. The first clean reading of that (nothing on the head) is saved with them (OrigBody) and is what
// "Fix face" and the repair after a change put back. Before, the repair only added back kits it remembered from
// this session's readings: Elena's 4 missing kits were "put back" three times (11:25:21, 11:26:57, 11:27:08)
// and her face still didn't come back. The repair only ever added: whatever the game had put in their place
// stayed on (the likeliest reason it didn't stick). Now those stand-ins are taken off in the same change, and
// the log lists what's still missing afterwards.

func bodyItems(items, clothes []string) []string {
	cl := map[string]bool{}
	for _, c := range clothes {
		if len(c) == 16 {
			cl[strings.ToUpper(c[8:])] = true
		}
	}
	var out []string
	for _, it := range items {
		if len(it) == 16 && !cl[strings.ToUpper(it[8:])] {
			out = append(out, strings.ToUpper(it))
		}
	}
	return out
}

func noteOrigBody(pedID string, items, clothes []string) {
	if pedID == "" || headCovered(items) {
		return
	}
	n := npcSnapshot(pedID)
	if n.Key == "" || len(n.OrigBody) > 0 {
		return
	}
	body := bodyItems(items, clothes)
	if len(body) < 3 { // a reading with hardly anything of their own in it isn't a whole body
		return
	}
	key := n.Key
	go withNPC(key, func(x *NPC) {
		if len(x.OrigBody) == 0 {
			x.OrigBody = body
		}
	})
}

// ownBody: what their body should be (saved, else this session's readings), 16 hex each.
func ownBody(pedID string) []string {
	if n := npcSnapshot(pedID); len(n.OrigBody) > 0 {
		return n.OrigBody
	}
	bodyMu.Lock()
	defer bodyMu.Unlock()
	var out []string
	for _, item := range bodyKits[pedID] {
		out = append(out, item)
	}
	return out
}

// bodyMissing: kits of their own body that aren't on them now.
func bodyMissing(own, items []string) []string {
	have := map[string]bool{}
	for _, it := range items {
		if len(it) == 16 {
			have[strings.ToUpper(it)] = true
			have[strings.ToUpper(it[8:])] = true
		}
	}
	var miss []string
	for _, o := range own {
		if len(o) == 16 && !have[strings.ToUpper(o[8:])] {
			miss = append(miss, o)
		}
	}
	return miss
}

// fixFace: their own body put back exactly: every body item of theirs on (as it was), and every body item that
// isn't theirs (what the game put in its place) off. Checked after; tried twice.
//
// (2.2.4) Their own body goes into the outfit FIRST. The game refuses an item when something already in the outfit
// takes its place, and until now their face and hair went in last: every log of a face that "won't go back on"
// shows the game refusing exactly those kits ("the game's outfit wouldn't take ... [886b7f9d 5c44f20d ...]").
// Whatever clothing sat in their place won. Now their body wins and that piece of clothing is the one left out; it's
// remembered (FaceClash) and never put back on them. The old next step (the look the model was made with) is gone:
// that look came back with 2 to 5 items in it, no body, which is what left people invisible but for their pants.
func fixFace(pedID string) error {
	own := ownBody(pedID)
	if len(own) == 0 {
		return errors.New("their own face and hair were never read, so there's nothing to put back")
	}
	ownKit := map[string]bool{}
	for _, o := range own {
		if len(o) == 16 {
			ownKit[strings.ToUpper(o[8:])] = true
		}
	}
	bodyFixMu.Store(pedID, true)
	defer bodyFixMu.Delete(pedID)
	named := func(l []string) string {
		var out []string
		for _, x := range l {
			k := strings.ToUpper(x)
			if len(k) == 16 {
				k = k[8:]
			}
			out = append(out, k+"="+firstNonEmpty(clothCodeName(k), "?"))
		}
		return strings.Join(out, " ")
	}
	var miss []string
	refused := map[string]bool{} // (2.2.26) their own kits the game refused even put in first
	for try := 0; try < 2; try++ {
		items, err := listWorn(pedID)
		if err != nil {
			return err
		}
		if try > 0 && len(bodyMissing(own, items)) == 0 {
			return nil // back (the game had them on by now)
		}
		// what can be standing in for their own: anything on them that isn't theirs and is body (the game's
		// word), or hair by its catalogue name (GROOM…)
		var rm []string
		for _, it := range items {
			if len(it) != 16 {
				continue
			}
			kit := strings.ToUpper(it[8:])
			if ownKit[kit] {
				continue
			}
			cloth, known := gameSaysCloth(kit)
			if (known && !cloth) || strings.HasPrefix(clothCodeName(kit), "GROOM") {
				rm = append(rm, kit)
			}
		}
		add := own         // all of it, first: redraws a face the game left blank too
		if len(add) > 48 { // what ViceNet.asi takes in one change
			add = add[:48]
		}
		bad, err := clothSetMode(pedID, "first:", add, rm)
		// clothing the game wouldn't keep on with their body: left off now, and never put back on them
		var clash []string
		for _, k := range bad {
			k = strings.ToUpper(k)
			if !ownKit[k] {
				clash = append(clash, k)
			} else {
				refused[k] = true
			}
		}
		if len(clash) > 0 {
			noteFaceClash(pedID, clash)
			docWrite("outfits", fmt.Sprintf("%s: %d piece(s) of clothing won't sit with their own face and hair [%s]: left off (and never put back on them)", npcName(pedID), len(clash), named(clash)))
		}
		if err != nil {
			return err
		}
		// the game puts an outfit on over a moment: read it at 1.5 s, and again at 3 s if something still reads missing
		var after []string
		for w := 0; w < 2; w++ {
			time.Sleep(1500 * time.Millisecond)
			if after, err = listWorn(pedID); err != nil {
				return err
			}
			if miss = bodyMissing(own, after); len(miss) == 0 {
				break
			}
		}
		docWrite("outfits", fmt.Sprintf("%s: face and hair, try %d: their own %d put in first, took off %d [%s]; still missing after: %d [%s]", npcName(pedID), try+1, len(add), len(rm), named(rm), len(miss), named(miss)))
		if len(miss) == 0 {
			return nil
		}
	}
	// (2.2.27) their own items the game refused although they went in first: the record keeps them (it's what they
	// had); the game can't rebuild those item by item, but a fresh copy made from their first look has them, and the
	// outfit change that follows now keeps them (ViceNet.asi builds it from the game's own copy of what they wear)
	if len(refused) > 0 {
		docWrite("outfits", fmt.Sprintf("%s: %d of their own items [%s] can't be put back item by item (the game refuses them): a fresh copy from their first look instead", npcName(pedID), len(refused), named(miss)))
	}
	// (2.1.94) still not there: a fresh copy of them in the look they were first seen in, right where they stand
	if rerr := respawnOwnLook(pedID); rerr != nil {
		return fmt.Errorf("%d of their own items (face, hair…) still won't go back on; a fresh copy of them couldn't be made either: %v", len(miss), rerr)
	}
	return nil
}

// noteFaceClash (2.2.4): clothing kits that the game won't keep on with their own face: off their kept outfit and
// never put back on them.
func noteFaceClash(pedID string, kits []string) {
	n := npcSnapshot(pedID)
	if n.Key == "" || len(kits) == 0 {
		return
	}
	withNPC(n.Key, func(x *NPC) {
		have := map[string]bool{}
		for _, c := range x.FaceClash {
			have[c] = true
		}
		for _, k := range kits {
			if !have[k] {
				x.FaceClash = append(x.FaceClash, k)
				have[k] = true
			}
		}
		var kept []string
		for _, c := range x.KeptClothes {
			if len(c) == 16 && have[strings.ToUpper(c[8:])] {
				continue
			}
			kept = append(kept, c)
		}
		x.KeptClothes = kept
	})
}

// respawnLast (2.1.94): key -> when respawnOwnLook last ran for them (once in 3 minutes: never a loop)
var respawnLast sync.Map

// respawnOwnLook (2.1.94): swap the ped for a fresh copy of the same person in the look they were first seen in
// (their outfit key: face, hair, body), where they stand; then the clothes they had on go back on. If those
// clothes take part of their face or body with them again, they stay in the clothes of that first look instead
// (visible, face and all). Companions stay companions; given guns come back by themselves (rearmGiven).
func respawnOwnLook(pedID string) error {
	n := npcSnapshot(pedID)
	if n.Key == "" {
		return errors.New("not a known person")
	}
	if v, ok := respawnLast.Load(n.Key); ok && time.Since(v.(time.Time)) < 3*time.Minute {
		return errors.New("a fresh copy was made less than 3 minutes ago")
	}
	look := outfitFor(n)
	if look == "" {
		return errors.New("the look they were first seen in was never read")
	}
	s := currentWorld()
	if s == nil {
		return errors.New("no game")
	}
	p, ok := s.ped(pedID)
	if !ok || p.Dead {
		return errors.New("they aren't here")
	}
	if p.Veh {
		return errors.New("they're in a car (it's done once they're out: press Fix face again)")
	}
	var clothes []string // what they have on now that's clothing
	if items, err := listWorn(pedID); err == nil {
		for _, it := range items {
			if len(it) == 16 {
				if cloth, known := gameSaysCloth(strings.ToUpper(it[8:])); known && cloth {
					clothes = append(clothes, strings.ToUpper(it))
				}
			}
		}
	}
	respawnLast.Store(n.Key, time.Now())
	comp := isCompanionNPC(n)
	id, err := spawnAt("SPAWN", n.ModelKey, p.X, p.Y, p.Z, p.H, look)
	if err != nil {
		return errors.New("the game didn't make them (" + err.Error() + ")")
	}
	for t0 := time.Now(); time.Since(t0) < 3*time.Second; time.Sleep(200 * time.Millisecond) {
		if w := currentWorld(); w != nil {
			if _, seen := w.ped(id); seen {
				break
			}
		}
	}
	linkEntity(n.Key, id)
	keepAlive(id)
	withNPC(n.Key, func(x *NPC) { x.Despawned, x.Waiting = false, false })
	// (2.2.4) the old one has to be gone for real: never two of them. Removed, then checked in the game's ped list
	// (same model at that handle) for 6 s. A handle the game hands to someone else (another model) is gone too.
	oldGone := false
	despawnPed(pedID) // (2.2.10) checked: never two of them
	{
		for t0 := time.Now(); time.Since(t0) < 6*time.Second; time.Sleep(250 * time.Millisecond) {
			w := currentWorld()
			if w == nil {
				continue
			}
			if op, seen := w.ped(pedID); !seen || !strings.EqualFold(strings.TrimLeft(op.MK, "0"), strings.TrimLeft(p.MK, "0")) {
				oldGone = true
				break
			}
		}
	}
	if comp {
		sendCmd("ACT", companionCmd(), id, noID, "")
	}
	if oldGone {
		docWrite("outfits", fmt.Sprintf("%s: a fresh copy in the look they were first seen in (new ped %s; the old one %s is gone)", n.Name, id, pedID))
	} else {
		// (2.2.10) never two of them: the old copy is taken out the hard way (deleted, or hidden for good)
		sendCmd("ACT", "despawn_hard", pedID, noID, "")
		docWrite("outfits", fmt.Sprintf("%s: a fresh copy in the look they were first seen in (new ped %s); the old one %s was still in the game 6 s later, so it was removed the hard way", n.Name, id, pedID))
	}
	time.Sleep(1500 * time.Millisecond)
	own := ownBody(id)
	fresh, _ := listWorn(id)
	if m := bodyMissing(own, fresh); len(m) > 0 {
		docWrite("outfits", fmt.Sprintf("%s: the fresh copy is missing %d of their own items too %v (their own face and hair as the game makes them)", n.Name, len(m), m))
	}
	if len(clothes) == 0 {
		return nil
	}
	// (2.2.28) the fresh copy stays exactly as the game made it: hair, face and the clothes of their first look.
	// Putting the outfit back on took their hair or face off again 2-3 s later (the outfit has to be rebuilt item by
	// item, and the game refuses some of their own items that way), and going back to the first look's clothes
	// couldn't bring them back either. Someone this happens to isn't dressed automatically any more (role outfit,
	// kept outfit); dressing them from the dashboard still tries, and this repair catches it again.
	{
		var freshClothes []string
		for _, it := range fresh {
			if len(it) == 16 {
				if cloth, known := gameSaysCloth(strings.ToUpper(it[8:])); known && cloth {
					freshClothes = append(freshClothes, strings.ToUpper(it))
				}
			}
		}
		withNPC(n.Key, func(x *NPC) { x.KeptClothes = append([]string(nil), freshClothes...); x.DressBreaks = true })
		docWrite("outfits", n.Name+": the fresh copy keeps the look the game made (hair, face and their first clothes): the outfit isn't put back on, it took part of their face or hair off")
	}
	return nil
}

// bodyMissingBase: their own items the fresh copy does have on (the ones to check after the clothes).
func bodyMissingBase(own, fresh []string) []string {
	miss := map[string]bool{}
	for _, m := range bodyMissing(own, fresh) {
		miss[strings.ToUpper(m)] = true
	}
	var out []string
	for _, o := range own {
		if !miss[strings.ToUpper(o)] {
			out = append(out, o)
		}
	}
	return out
}

// bodyRepair: after a change, with nothing on their head: anything of their own body that went missing (hair,
// the face) is put back the way fixFace does it (rm: kits taken off on purpose, never put back). refresh (a head
// piece came off, or "Fix face"): put back in full even when nothing reads as missing.
func bodyRepair(pedID string, rm []string, refresh bool) {
	time.Sleep(1200 * time.Millisecond)
	items, err := listWorn(pedID)
	if err != nil {
		return
	}
	if headCovered(items) && !refresh {
		return // a hat or a mask can hide the hair: nothing's put back under it
	}
	gone := map[string]bool{}
	for _, r := range rm {
		gone[strings.ToUpper(r)] = true
	}
	var miss []string
	for _, m := range bodyMissing(ownBody(pedID), items) {
		if !gone[strings.ToUpper(m[8:])] {
			miss = append(miss, m)
		}
	}
	if len(miss) == 0 && !refresh {
		return
	}
	if len(miss) > 0 {
		docWrite("outfits", fmt.Sprintf("%s: %d of their own items (face, hair…) went missing with the change: putting them back", npcName(pedID), len(miss)))
		markDressBreaks(pedID)
	}
	if err := fixFace(pedID); err != nil {
		docWrite("outfits", fmt.Sprintf("%s: their face and hair couldn't be put back: %v", npcName(pedID), err))
	}
}

// clothChanged (2.1.76): ped id -> when their clothes last changed. "Their kept outfit is back on" undid
// Shelby's new bandana 1.2 s after she put it on: the kept outfit hadn't been updated yet.
var clothChanged sync.Map

func clothIsBusy(pedID string) bool { _, b := clothBusy.Load(pedID); return b }

func changedRecently(pedID string, d time.Duration) bool {
	if v, ok := clothChanged.Load(pedID); ok {
		return time.Since(v.(time.Time)) < d
	}
	return false
}

// afterChange: what they wear now, told to everyone (their pieces by name) and kept for a companion.
func afterChange(who, pedID string, keep bool) []clothPiece {
	var items []string
	var err error
	for try := 0; try < 4; try++ { // (2.1.76) read until it answers, so the kept outfit is the new one
		time.Sleep(600 * time.Millisecond)
		if items, err = listWorn(pedID); err == nil {
			break
		}
	}
	if err != nil {
		return nil
	}
	pcs := wornPieces(items)
	// (2.1.77) pieces were just put on and none are read yet: the game hasn't caught up; read again (never
	// "naked" from one early reading)
	if v, ok := clothExpect.LoadAndDelete(pedID); ok && v.(int) > 0 && len(pcs) == 0 {
		for try := 0; try < 6 && len(pcs) == 0; try++ {
			time.Sleep(700 * time.Millisecond)
			if it2, e2 := listWorn(pedID); e2 == nil {
				pcs = wornPieces(it2)
			}
		}
		if len(pcs) == 0 {
			return nil // still nothing read: leave what's known as it was
		}
	}
	var names []string
	for _, p := range pcs {
		names = append(names, p.Name)
	}
	key := wornKey(firstNonEmpty(map[bool]string{true: "player"}[who == "player"], pedID))
	wornMu.Lock()
	if len(names) == 0 {
		worn[key] = wornSet{Names: []string{"nothing (naked)"}, At: time.Now()}
	} else {
		worn[key] = wornSet{Names: names, At: time.Now()}
	}
	wornMu.Unlock()
	if keep && who != "player" && C().OutfitKeep {
		if n := npcSnapshot(pedID); n.Key != "" && isCompanionNPC(n) {
			ids := pieceItems(pcs)
			withNPC(n.Key, func(x *NPC) { x.KeptClothes = ids })
		}
	}
	return pcs
}

func pieceItems(p []clothPiece) []string {
	out := make([]string, 0, len(p))
	for _, x := range p {
		out = append(out, x.Item)
	}
	return out
}

// rememberOriginal: what they had on the first time their pieces were read (for "put your own clothes back on").
func rememberOriginal(pedID string, pcs []clothPiece) {
	n := npcSnapshot(pedID)
	if n.Key == "" || len(n.OrigClothes) > 0 || len(pcs) == 0 {
		return
	}
	ids := pieceItems(pcs)
	withNPC(n.Key, func(x *NPC) {
		if len(x.OrigClothes) == 0 {
			x.OrigClothes = ids
		}
	})
}

// (2.2.38) Clothing slots: where a piece sits on the body. The slot names follow the game's own layers (shirt,
// undershirt, overshirt, sweater, jacket, legs, full body, feet, socks, head, helmet: the layer list documented by
// the open clothing tools for this game; their slot hashes are NOT used here, as they couldn't be checked against
// this build). A piece replaces what's in its own slot, and a full-body piece what it covers.
var clothSlotOf = map[string]string{
	"T-shirts & shirts": "shirt", "Undershirts & tanks": "undershirt", "Overshirts (open)": "overshirt",
	"Sweatshirts": "sweater", "Hoodies": "sweater", "Jackets": "jacket", "Vests": "vest",
	"Pants & jeans": "legs", "Shorts": "legs", "Skirts": "legs",
	"Dresses": "fullbody", "Jumpsuits": "fullbody", "Swimwear": "fullbody", "Towels": "fullbody",
	"Shoes": "feet", "Socks": "socks", "Hats & caps": "head", "Helmets": "head",
}

// slotCovers: the other slots a piece in this slot takes over.
var slotCovers = map[string][]string{
	"fullbody":   {"legs", "shirt", "undershirt"},
	"legs":       {"fullbody"},
	"shirt":      {"fullbody"},
	"undershirt": {"fullbody"},
}

// conflicts: the categories a new piece of category c replaces.
func conflicts(c string) map[string]bool {
	out := map[string]bool{c: true}
	if sl := clothSlotOf[c]; sl != "" { // (2.2.38) the same slot (a hoodie replaces a sweatshirt, a helmet a cap)
		for cat, s := range clothSlotOf {
			if s == sl {
				out[cat] = true
			}
			for _, cov := range slotCovers[sl] {
				if s == cov {
					out[cat] = true
				}
			}
		}
	}
	inG := func(g string) bool {
		for _, x := range clothGroups[g] {
			if x == c {
				return true
			}
		}
		return false
	}
	switch {
	case inG("full"):
		for _, g := range []string{"bottom", "full"} {
			for _, x := range clothGroups[g] {
				out[x] = true
			}
		}
		for _, x := range []string{"T-shirts & shirts", "Undershirts & tanks"} {
			out[x] = true
		}
	case c == "T-shirts & shirts" || c == "Undershirts & tanks" || inG("bottom"):
		for _, x := range clothGroups["full"] {
			out[x] = true
		}
	}
	return out
}

// ---- the operations

// wearDescribed: puts on the pieces described (comma-separated), each replacing what's of the same kind.
func wearDescribed(who string, descs []string) (string, error) {
	r := wearDescribedR(who, descs)
	if err := outfitErr(r); err != nil {
		return "", err
	}
	return strings.Join(r.Applied, ", "), nil // (2.2.36) what's really on, not what was picked
}

// wearDescribedR (2.2.36): wearDescribed through the outfit transaction, with the full verified result.
func wearDescribedR(who string, descs []string) outfitResult { return wearDescribedRX(who, descs, nil) }

// wearDescribedRX (2.2.38): also taking off the pieces in alsoOff (a dashboard "change"), in the same transaction.
func wearDescribedRX(who string, descs []string, alsoOff []string) outfitResult {
	req := strings.Join(descs, ", ")
	pid := clothPedID(who)
	items, err := listWorn(pid)
	if err != nil {
		return outfitResult{Status: "unverified", Requested: req, Note: err.Error(), IdentityPreserved: true}
	}
	cur := wornPieces(items)
	rememberOriginal(pid, cur)
	male := pedIsMale(pid)
	var add, rm, names []string
	nameOf := map[string]string{}
	skip := map[string]bool{}
	var parts []string
	for _, d := range descs {
		for _, x := range splitPieces(d) {
			// (2.1.76) "a red bikini" on a woman: the top and the bottoms
			if q := parseClothDesc(x); q.kind == "bikini" && !male {
				parts = append(parts, x+" bikini top", strings.Replace(strings.ToLower(x), "bikini", "bikini bottoms", 1))
				continue
			}
			parts = append(parts, x)
		}
	}
	for _, d := range parts {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		var it clothingItem
		ok := false
		if id := strings.ToUpper(strings.TrimPrefix(strings.TrimPrefix(d, "0x"), "0X")); len(id) == 8 || len(id) == 16 {
			it, ok = clothItemByID(id[len(id)-8:])
			if ok && !fitsSex(it, male) { // (2.1.74) a men's piece never goes on a woman, nor the other way round
				return outfitResult{Status: "rejected", Requested: req, IdentityPreserved: true, Note: fmt.Sprintf("%s is a %s piece", clothingName(it.ID), map[bool]string{true: "women's", false: "men's"}[male])}
			}
		}
		if !ok {
			it, ok = matchCloth(d, male, skip)
		}
		if !ok {
			// (2.2.36) a piece asked for that nothing fits: said, never swapped for another kind
			names = append(names, "")
			continue
		}
		skip[it.ID] = true
		add = append(add, it.ID)
		names = append(names, clothingName(it.ID))
		nameOf[kitOf(it.ID)] = clothingName(it.ID)
		for _, p := range cur { // (2.2.39) the game's slots when known, else the categories
			if p.ID != it.ID && pieceConflicts(it.ID, it.Category, p.ID, p.Category) && indexOf(rm, p.ID) < 0 {
				rm = append(rm, p.ID)
			}
		}
	}
	if len(add) == 0 {
		return outfitResult{Status: "rejected", Requested: req, IdentityPreserved: true, Note: "no piece like that in the game's clothes for them"}
	}
	for _, o := range alsoOff {
		if len(o) >= 8 && indexOf(rm, o) < 0 {
			rm = append(rm, o)
		}
	}
	r := outfitTx(who, pid, req, "", add, rm, nameOf, true)
	for _, nm := range names {
		if nm == "" { // asked for, nothing of that kind in the game's clothes for them
			r.Note = strings.TrimSpace(r.Note + " Something asked for had no piece of that kind for them.")
			if r.Status == "applied" || r.Status == "repaired" {
				r.Status = "partially_applied"
			}
		}
	}
	return r
}

// takeOff: what: "everything", "outfit" (all but underwear and socks), a group or kind ("top", "shoes"), or a
// piece's name.
func takeOff(who, what string) (string, error) {
	pid := clothPedID(who)
	items, err := listWorn(pid)
	if err != nil {
		return "", err
	}
	cur := wornPieces(items)
	rememberOriginal(pid, cur)
	w := strings.ToLower(strings.TrimSpace(what))
	var rm, names []string
	all := w == "everything" || w == "all" || w == "naked" || w == "nude" || w == "all clothes"
	outfit := w == "outfit" || w == "clothes" || w == "clothing"
	cats := map[string]bool{}
	for _, t := range clothTokens(w) {
		for _, c := range catsFor(t) {
			cats[c] = true
		}
	}
	for _, p := range cur {
		hit := all || (outfit && p.Category != "Underwear" && p.Category != "Socks") || cats[p.Category]
		if !hit && len(cats) == 0 && !all && !outfit && w != "" && strings.Contains(strings.ToLower(p.Name), w) {
			hit = true
		}
		if hit {
			rm = append(rm, p.ID)
			names = append(names, p.Name)
		}
	}
	if len(rm) == 0 {
		return "", errors.New("they aren't wearing anything like that")
	}
	r := outfitTx(who, pid, "take off "+what, "", nil, rm, nil, true) // (2.2.36) verified
	if err := outfitErr(r); err != nil {
		return "", err
	}
	return strings.Join(r.Removed, ", "), nil
}

// setPieces: they end up in exactly these pieces (the body's own kits stay).
func setPieces(who string, want []string) error {
	pid := clothPedID(who)
	items, err := listWorn(pid)
	if err != nil {
		return err
	}
	cur := wornPieces(items)
	have := map[string]bool{}
	for _, p := range cur {
		have[p.ID] = true
	}
	wantIDs := map[string]bool{}
	var add, rm []string
	for _, w := range want {
		id := strings.ToUpper(w)
		if len(id) == 16 {
			id = id[8:]
		}
		wantIDs[id] = true
		if !have[id] {
			add = append(add, w)
		}
	}
	// (2.2.10) never take off a piece of their own body (face, hair, skin...): an item the game counts as
	// clothing with no name in any catalogue, but that is in their own body as first read, used to be taken off
	// with an outfit change ("5 of their own items (face, hair...) went missing with the change") and the game
	// wouldn't take it back. It stays on now.
	own := map[string]bool{}
	for _, o := range ownBody(pid) {
		if len(o) == 16 {
			own[strings.ToUpper(o[8:])] = true
		}
	}
	for _, p := range cur {
		// (2.2.36) a piece known as clothing only from someone else's reading, with no name in any catalogue, is
		// never taken off someone whose own body was never read (it could be their hair): unknown stays on
		if !wantIDs[p.ID] && !own[p.ID] && !(len(own) == 0 && p.Category == "Clothing (no name)") {
			rm = append(rm, p.ID)
		}
	}
	if len(add) == 0 && len(rm) == 0 {
		return nil
	}
	r := outfitTx(who, pid, "a set outfit", "", add, rm, nil, true) // (2.2.36) verified
	if len(add) == 0 && r.Status == "rejected" {
		return errors.New("nothing came off")
	}
	return outfitErr(r)
}

func putOriginalBack(who string) error {
	pid := clothPedID(who)
	n := npcSnapshot(pid)
	if len(n.OrigClothes) == 0 {
		docWrite("outfits", npcName(pid)+": their own clothes back: never read, nothing to put back")
		return errors.New("their own clothes were never read (nothing to put back)")
	}
	// (2.1.88) their own clothes become the outfit a companion keeps, before the change: 2.1.87 cleared the kept
	// outfit after it instead, and the read after the change (or the keep check) could put the last look back
	// over them ("their kept outfit is back on")
	if n.Key != "" {
		orig := append([]string(nil), n.OrigClothes...)
		withNPC(n.Key, func(x *NPC) {
			if len(x.KeptClothes) > 0 {
				x.KeptClothes = orig
			}
		})
	}
	if err := setPieces(who, n.OrigClothes); err != nil {
		docWrite("outfits", npcName(pid)+": their own clothes back: "+err.Error())
		return err
	}
	docWrite("outfits", fmt.Sprintf("%s: their own clothes back on (%d pieces)", npcName(pid), len(n.OrigClothes)))
	return nil
}

func copyOutfit(who, from string) error {
	items, err := listWorn(clothPedID(from))
	if err != nil {
		return fmt.Errorf("%s: %v", npcName(from), err)
	}
	return copyPieces(who, pieceItems(wornPieces(items)), pedIsMale(clothPedID(from)))
}

// copyPieces (2.1.91): put those pieces on them (CopyOutfit's matching, from a list: an employee role's outfit).
func copyPieces(who string, pieces []string, _ bool) error {
	// (2.1.74) only the pieces that fit them (men's for a man, women's for a woman)
	male := pedIsMale(clothPedID(who))
	// (2.1.76) a piece made for the other sex: the closest one that fits them (same kind, same colour)
	var want []string
	skip := map[string]bool{}
	for _, it16 := range pieces {
		id := strings.ToUpper(it16)
		if len(id) == 16 {
			id = id[8:]
		}
		p := clothPiece{ID: id, Item: it16}
		it, ok := clothItemByID(p.ID)
		if !ok {
			continue
		}
		if fitsSex(it, male) {
			want = append(want, p.Item)
			skip[it.ID] = true
			continue
		}
		if alt, ok := findCloth(it.Name+" "+it.Style, male, skip); ok && alt.Category == it.Category {
			want = append(want, alt.ID)
			skip[alt.ID] = true
		}
	}
	if len(want) == 0 {
		return errors.New("none of their pieces (or anything like them) fit " + map[bool]string{true: "a man", false: "a woman"}[male])
	}
	return setPieces(who, want)
}

func pedIsMale(pedID string) bool {
	if s := currentWorld(); s != nil {
		if s.Player.ID == pedID {
			return s.Player.Male
		}
		if p, ok := s.ped(pedID); ok {
			return p.Male
		}
	}
	return npcSnapshot(pedID).Male
}

// ---- companions keep their outfit; dressing for the place

var (
	keptTry   = map[string]time.Time{}
	keptFails = map[string]int{}
	envMu     sync.Mutex
	envOn     = map[string]string{}   // companion key -> the rule they're dressed for
	envPrev   = map[string][]string{} // companion key -> what they had on before it
	envSeen   = map[string]time.Time{}
	envRule   string
)

func runOutfits() {
	t := time.NewTicker(10 * time.Second)
	n := 0
	for range t.C {
		n++
		c := C()
		if !gameActive() {
			continue
		}
		s := currentWorld()
		if s == nil {
			continue
		}
		if c.OutfitEnv {
			outfitEnvTick(s, c)
		}
		if c.OutfitJudge { // (2.1.75) people change by themselves when their clothes don't suit the place
			outfitJudgeTick(s, c)
		}
		if c.OutfitKeep && n%4 == 0 {
			outfitKeepTick(s)
			personalOutfitTick(s) // (2.2.38)
		}
	}
}

func companionPeds(s *Snapshot, r float64) []Ped {
	var out []Ped
	for _, p := range s.Peds {
		// (a mod's state on them, like Hot-CofVIeNet's "topless" or a scene: that mod is handling their clothes)
		if (p.Follower || p.Guard) && !p.Dead && !p.Combat && s.distToPlayer(p) <= r && statusTagOf(p.ID) == "" {
			out = append(out, p)
		}
	}
	return out
}

func outfitKeepTick(s *Snapshot) {
	for _, p := range companionPeds(s, 40) {
		n := npcSnapshot(p.ID)
		if n.Key == "" || len(n.KeptClothes) == 0 || n.DressBreaks || keptFails[n.Key] >= 3 || time.Since(keptTry[n.Key]) < 2*time.Minute || changedRecently(p.ID, 90*time.Second) || clothIsBusy(p.ID) || outfitBusy(p.ID) {
			continue
		}
		envMu.Lock()
		dressedFor := envOn[n.Key]
		envMu.Unlock()
		if dressedFor != "" {
			continue // dressed for the place right now
		}
		items, err := listWorn(p.ID)
		if err != nil {
			continue
		}
		cur := pieceItems(wornPieces(items))
		if sameSet(cur, n.KeptClothes) {
			continue
		}
		keptTry[n.Key] = time.Now()
		if err := setPieces(p.ID, n.KeptClothes); err != nil {
			keptFails[n.Key]++
			docWrite("outfits", n.Name+": their kept outfit couldn't go back on: "+err.Error())
			continue
		}
		keptFails[n.Key] = 0
		docWrite("outfits", n.Name+": their kept outfit is back on")
	}
}

func sameSet(a, b []string) bool {
	m := map[string]bool{}
	for _, x := range a {
		m[strings.ToUpper(x)[max(0, len(x)-8):]] = true
	}
	if len(m) != len(b) {
		return false
	}
	for _, x := range b {
		if !m[strings.ToUpper(x)[max(0, len(x)-8):]] {
			return false
		}
	}
	return true
}

// placeRule: the first rule (switched on) whose words are in the place you're at (or the weather).
func placeRule(s *Snapshot, c Config) *OutfitRule {
	wn, raining := weatherNow(s)
	text := strings.ToLower(wn)
	if raining {
		text += " rain"
	}
	if l := nearestPlaces(s.Player.X, s.Player.Y, 1, nil); len(l) > 0 && dist2(l[0].X, l[0].Y, s.Player.X, s.Player.Y) < 90*90 && s.Player.Interior == 0 {
		text += " " + strings.ToLower(l[0].Name+" "+l[0].Category)
	}
	for i := range c.OutfitRules {
		r := &c.OutfitRules[i]
		if !r.On {
			continue
		}
		excluded := false
		for _, w := range r.Not {
			if w = strings.ToLower(strings.TrimSpace(w)); w != "" && strings.Contains(text, w) {
				excluded = true
			}
		}
		if excluded {
			continue
		}
		for _, w := range r.Words {
			if w = strings.ToLower(strings.TrimSpace(w)); w != "" && strings.Contains(text, w) {
				return r
			}
		}
	}
	return nil
}

func outfitEnvTick(s *Snapshot, c Config) {
	if s.Player.Veh {
		return
	}
	r := placeRule(s, c)
	name := ""
	if r != nil {
		name = r.Name
	}
	envMu.Lock()
	if name != envRule {
		envRule = name
		envSeen["@"] = time.Now() // settled for 15 s before anyone changes
		envMu.Unlock()
		return
	}
	settled := time.Since(envSeen["@"]) >= 15*time.Second
	envMu.Unlock()
	if !settled {
		return
	}
	for _, p := range companionPeds(s, 30) {
		if p.Veh {
			continue
		}
		n := npcSnapshot(p.ID)
		if n.Key == "" {
			continue
		}
		envMu.Lock()
		on := envOn[n.Key]
		last := envSeen[n.Key]
		envMu.Unlock()
		if on == name || time.Since(last) < time.Minute {
			continue
		}
		envMu.Lock()
		envSeen[n.Key] = time.Now()
		envMu.Unlock()
		if r == nil { // left the place: their own outfit back
			envMu.Lock()
			prev := envPrev[n.Key]
			delete(envOn, n.Key)
			delete(envPrev, n.Key)
			envMu.Unlock()
			if len(prev) > 0 {
				if err := setPieces(p.ID, prev); err == nil {
					docWrite("outfits", n.Name+": back in their own clothes (left "+on+")")
				}
			}
			continue
		}
		go dressForPlace(p, n, *r, c.OutfitEnvSay)
	}
}

func dressForPlace(p Ped, n NPC, r OutfitRule, say bool) {
	items, err := listWorn(p.ID)
	if err != nil {
		return
	}
	cur := wornPieces(items)
	rememberOriginal(p.ID, cur)
	var add, rm, names []string
	skip := map[string]bool{}
	haveCat := map[string]bool{}
	for _, x := range cur {
		haveCat[x.Category] = true
	}
	offCats := map[string]bool{}
	for _, g := range r.TakeOff {
		for _, t := range clothTokens(g) {
			for _, c := range catsFor(t) {
				offCats[c] = true
			}
		}
	}
	for _, w := range r.Wear {
		it, ok := matchCloth(w, p.Male, skip)
		if !ok {
			docWrite("outfits", fmt.Sprintf("%s: nothing like %q in the game's clothes for them: not dressed for %s", n.Name, w, r.Name))
			return // all or nothing: never half-undressed
		}
		if haveCat[it.Category] {
			continue // already wearing that kind
		}
		skip[it.ID] = true
		add = append(add, it.ID)
		names = append(names, clothingName(it.ID))
		for c := range conflicts(it.Category) {
			offCats[c] = true
		}
	}
	for _, x := range cur {
		keepNew := false
		for _, a := range add {
			if a == x.ID {
				keepNew = true
			}
		}
		if (offCats[x.Category] || slotTaken(add, x.ID)) && !keepNew {
			rm = append(rm, x.ID)
		}
	}
	if len(add) == 0 && len(rm) == 0 {
		envMu.Lock()
		envOn[n.Key] = r.Name
		envMu.Unlock()
		return
	}
	if say {
		what := strings.Join(names, ", ")
		if what == "" {
			what = "lighter clothes"
		}
		trig := fmt.Sprintf("(You're changing into %s for %s, here with %s. One short, natural line about it.)", what, strings.ToLower(r.Name), playerName())
		id := p.ID
		requestSpeak(P3Reaction, "outfit-env", trig, 0, func(t *SpeechTurn) { npcRespondT(id, "player", trig, 0, t) })
		time.Sleep(2500 * time.Millisecond)
	}
	nameOf := map[string]string{}
	for i, a := range add {
		if i < len(names) {
			nameOf[kitOf(a)] = names[i]
		}
	}
	res := outfitTx(p.ID, p.ID, "dressed for "+r.Name, "", add, rm, nameOf, false) // (2.2.36) verified, same as any change
	if err := outfitErr(res); err != nil && !(len(add) == 0 && len(res.Removed) > 0) {
		docWrite("outfits", n.Name+": couldn't dress for "+r.Name+": "+err.Error())
		return
	}
	envMu.Lock()
	envOn[n.Key] = r.Name
	envPrev[n.Key] = pieceItems(cur)
	envMu.Unlock()
	docWrite("outfits", fmt.Sprintf("%s dressed for %s: on %s; off %d piece(s)", n.Name, r.Name, firstNonEmpty(strings.Join(names, ", "), "nothing new"), len(rm)))
}

// ---- actions for the AI

func outfitTarget(n NPC, who string) (string, string) {
	w := strings.ToLower(strings.TrimSpace(who))
	if w == "" || w == "self" || w == "me" || w == "myself" {
		return n.ID, n.Name
	}
	k, name := resolvePerson(n, who)
	if k == "player" {
		return "player", playerName()
	}
	if k == "" {
		return "", ""
	}
	return clothPedID(k), name
}

func outfitActions() []*ActionDef {
	elig := func(p Ped, n NPC, s *Snapshot) bool { return !p.Combat }
	who := `"who": "self (default), the player, or a person nearby by name"`
	return []*ActionDef{
		{Name: "WearClothes", Category: "Social", DefaultOn: true, Params: `{"what": "the piece(s) to put on, described plainly: a red bandana, black heels, a white tank top (several comma-separated). For a whole look use ChangeOutfit", ` + who + `}`,
			Description: "Put on a piece of clothing (or several) on yourself, or dress someone else in it. A piece of the same kind comes off (a new shirt replaces the shirt). When asked, or on your own when what you have on doesn't suit where you are or what you're doing.",
			Effect:      "the game's own clothes: the closest piece in its catalogue, put on with its outfit tasks", When: "not fighting",
			eligible: elig,
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				pid, name := outfitTarget(n, prm["who"])
				if pid == "" {
					prm["_failed"] = "nobody like that around"
					return ""
				}
				go func() {
					time.Sleep(1200 * time.Millisecond)
					r := wearDescribedR(pid, strings.Split(prm["what"], ","))
					outfitReport(n, pid, name, prm["what"], r, "put on") // (2.2.36) verified: what's really on
				}()
				return ""
			}},
		{Name: "ChangeOutfitItem", Category: "Social", DefaultOn: true, Params: `{"wear": "the piece(s) to put on, described: black dress, heels (comma-separated; empty for none)", "off": "what to take off first: top, outerwear, bottom, shoes, hat, glasses, the outfit, or a piece's name (empty for none)", ` + who + `}`,
			Description: "Change part of an outfit: take something off and/or put something else on (a piece of the same kind is swapped). Use it when you're asked to, and on your own when what you (or they) have on doesn't suit where you are or what you're doing: say so in your line.",
			Effect:      "the game's own clothes: those pieces come off and the closest pieces in its catalogue go on", When: "not fighting (2.1.75)",
			eligible: elig,
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				pid, name := outfitTarget(n, prm["who"])
				if pid == "" {
					prm["_failed"] = "nobody like that around"
					return ""
				}
				if strings.TrimSpace(prm["wear"]) == "" && strings.TrimSpace(prm["off"]) == "" {
					prm["_failed"] = "nothing to change"
					return ""
				}
				go func() {
					time.Sleep(1200 * time.Millisecond)
					if err := changeOutfitItem(pid, prm["wear"], prm["off"]); err != nil {
						publish("action", n.Name, "ChangeOutfitItem: "+err.Error(), nil)
						return
					}
					emitEvent("outfit_changed", nil, n.ID, pid, EmitOpts{Text: fmt.Sprintf("%s changed clothes%s", name, map[bool]string{true: " (" + n.Name + " changed them)"}[pid != n.ID]), ShortLived: true, Importance: 2})
				}()
				return ""
			}},
		{Name: "RemoveOutfit", Category: "Social", DefaultOn: true, Params: `{` + who + `}`,
			Description: "Take ALL clothing off: every piece, underwear included (yourself, or someone else). Only when asked to or when it really fits the moment.",
			Effect:      "every piece of clothing comes off (the game's outfit tasks); hair, skin and tattoos stay", When: "not fighting (2.1.76)",
			eligible: elig,
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				pid, name := outfitTarget(n, prm["who"])
				if pid == "" {
					prm["_failed"] = "nobody like that around"
					return ""
				}
				go func() {
					time.Sleep(1200 * time.Millisecond)
					if _, err := takeOff(pid, "everything"); err != nil {
						publish("action", n.Name, "RemoveOutfit: "+err.Error(), nil)
						return
					}
					emitEvent("outfit_changed", nil, n.ID, pid, EmitOpts{Text: name + " took all their clothes off", ShortLived: true, Importance: 2})
				}()
				return ""
			}},
		{Name: "TakeOffClothes", Category: "Social", DefaultOn: true, Params: `{"what": "top, bottom, shoes, hat, glasses, jewelry, underwear, the outfit (all but underwear), everything, or a piece's name", ` + who + `}`,
			Description: "Take off a piece of clothing, a group of them, or everything (yourself, or someone else's).",
			Effect:      "those pieces come off (the game's outfit tasks)", When: "not fighting",
			eligible: elig,
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				pid, name := outfitTarget(n, prm["who"])
				if pid == "" {
					prm["_failed"] = "nobody like that around"
					return ""
				}
				go func() {
					time.Sleep(1200 * time.Millisecond)
					got, err := takeOff(pid, firstNonEmpty(prm["what"], "outfit"))
					if err != nil {
						publish("action", n.Name, "TakeOffClothes: "+err.Error(), nil)
						return
					}
					emitEvent("outfit_changed", nil, n.ID, pid, EmitOpts{Text: fmt.Sprintf("%s took off %s", name, got), ShortLived: true, Importance: 2})
				}()
				return ""
			}},
		{Name: "PutOwnClothesBack", Category: "Social", DefaultOn: true, Params: `{` + who + `}`,
			Description: "Put your own clothes back on (what you had on before), or someone else's.",
			Effect:      "their original pieces go back on", When: "not fighting",
			eligible: elig,
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				pid, _ := outfitTarget(n, prm["who"])
				go func() {
					time.Sleep(1200 * time.Millisecond)
					if err := putOriginalBack(pid); err != nil {
						publish("action", n.Name, "PutOwnClothesBack: "+err.Error(), nil)
					}
				}()
				return ""
			}},
		{Name: "CopyOutfit", Category: "Social", DefaultOn: true, Params: `{"from": "whose outfit to copy: a name, or the player", ` + who + `}`,
			Description: "Copy someone's outfit: put on everything they're wearing (a piece made for the other sex becomes the closest one that fits), and take off what doesn't match. Asked to (\"dress like her\", \"copy my outfit\"), or on your own.",
			Effect:      "their pieces become the same as that person's", When: "not fighting, that person nearby",
			eligible: elig,
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				pid, _ := outfitTarget(n, prm["who"])
				src, _ := outfitTarget(n, prm["from"])
				if pid == "" || src == "" || src == pid {
					prm["_failed"] = "nobody like that around"
					return ""
				}
				go func() {
					time.Sleep(1200 * time.Millisecond)
					if err := copyOutfit(pid, src); err != nil {
						publish("action", n.Name, "CopyOutfit: "+err.Error(), nil)
					}
				}()
				return ""
			}},
	}
}

func init() { actionDefs = append(actionDefs, outfitActions()...) }

// ---- dashboard

func webOutfits(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/fw/npc/dynbio", func(w http.ResponseWriter, r *http.Request) { // (2.1.74) per person
		var in struct {
			Key string `json:"key"`
			On  bool   `json:"on"`
		}
		if readJSON(r, &in) != nil || in.Key == "" {
			fail(w, 400, "bad request")
			return
		}
		n, found := personaOrNPC(in.Key)
		if !found || n.Key == "" {
			fail(w, 404, "unknown person")
			return
		}
		v := in.On
		withNPC(n.Key, func(x *NPC) { x.DynamicBio = &v })
		ok(w, map[string]any{"on": v})
	})
	mux.HandleFunc("GET /api/fw/outfits/rules", func(w http.ResponseWriter, r *http.Request) {
		c := C()
		ok(w, map[string]any{"rules": c.OutfitRules, "keep": c.OutfitKeep, "env": c.OutfitEnv, "say": c.OutfitEnvSay,
			"judge": c.OutfitJudge, "judge_say": c.OutfitJudgeSay, "judge_others": c.OutfitJudgeOthers, "judge_gap": c.OutfitJudgeGapMin, "judge_chance": c.OutfitJudgeChance})
	})
	mux.HandleFunc("POST /api/fw/outfits/rules", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Rules          []OutfitRule `json:"rules"`
			Keep, Env, Say *bool
			Judge          *bool    `json:"judge"`
			JudgeSay       *bool    `json:"judge_say"`
			JudgeOthers    *bool    `json:"judge_others"`
			JudgeGap       *float64 `json:"judge_gap"`
			JudgeChance    *float64 `json:"judge_chance"`
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		updateConfig(func(c *Config) {
			if in.Rules != nil {
				c.OutfitRules = in.Rules
			}
			if in.Keep != nil {
				c.OutfitKeep = *in.Keep
			}
			if in.Env != nil {
				c.OutfitEnv = *in.Env
			}
			if in.Say != nil {
				c.OutfitEnvSay = *in.Say
			}
			if in.Judge != nil {
				c.OutfitJudge = *in.Judge
			}
			if in.JudgeSay != nil {
				c.OutfitJudgeSay = *in.JudgeSay
			}
			if in.JudgeOthers != nil {
				c.OutfitJudgeOthers = *in.JudgeOthers
			}
			if in.JudgeGap != nil && *in.JudgeGap >= 2 && *in.JudgeGap <= 120 {
				c.OutfitJudgeGapMin = *in.JudgeGap
			}
			if in.JudgeChance != nil && *in.JudgeChance >= 0 && *in.JudgeChance <= 1 {
				c.OutfitJudgeChance = *in.JudgeChance
			}
		})
		ok(w, map[string]any{"saved": true})
	})
	mux.HandleFunc("GET /api/fw/outfits/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		pid := clothPedID(id)
		items, err := listWorn(pid)
		n := npcSnapshot(pid)
		out := map[string]any{"ok": err == nil, "kept": n.KeptClothes, "orig": n.OrigClothes, "male": pedIsMale(pid)}
		if err != nil {
			out["error"] = err.Error()
		} else {
			pcs := wornPieces(items)
			rememberOriginal(pid, pcs)
			out["pieces"] = pcs
			// (2.1.79) every piece of clothing they have on: the game's own clothing list (no face, body, hands
			// or hair), named from the catalogue when it can be, by its id when not
			out["pieces"] = pcs
		}
		ok(w, out)
	})
	mux.HandleFunc("POST /api/fw/outfits/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		var in struct {
			Op    string   `json:"op"`
			Items []string `json:"items"`
			What  string   `json:"what"`
			From  string   `json:"from"`
			// (2.2.38) permanent (default): kept and put back after a respawn or restart; temporary: only now;
			// uniform: becomes their role's uniform
			Persist string `json:"persist"`
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		prevKept := append([]string(nil), npcSnapshot(clothPedID(id)).KeptClothes...)
		var err error
		var got string
		var outRes *outfitResult // (2.2.38) the full verified result goes back to the dashboard
		switch in.Op {
		case "wear":
			res := wearDescribedR(id, in.Items)
			outRes = &res
			if err = outfitErr(res); err == nil {
				got = strings.Join(res.Applied, ", ")
			}
		case "off":
			if len(in.Items) > 0 {
				pid := clothPedID(id)
				err = outfitErr(outfitTx(id, pid, "take off", "", nil, in.Items, nil, true)) // (2.2.36)
			} else {
				got, err = takeOff(id, in.What)
			}
		case "style": // (2.1.76) "something fancy", "formal and black"
			got, err = dressInStyle(id, in.What)
		case "outfit": // (2.1.77) the look and its pieces
			var missing []string
			got, missing, err = dressOutfit(id, in.What, strings.Join(in.Items, ","))
			if err == nil && len(missing) > 0 {
				got += " (not found: " + strings.Join(missing, ", ") + ")"
			}
		case "change": // (2.1.76) one piece swapped for the one described
			// (2.2.38) one transaction: the old piece comes off and the new one goes on together, verified;
			// if the new one is refused the old one is put back (before: the old piece was taken off first, on
			// its own, and stayed off when the new one didn't go on)
			what := in.What
			if q := parseClothDesc(what); q.kind == "" && len(q.cats) == 0 && len(in.Items) > 0 {
				if it, ok := clothItemByID(in.Items[0]); ok {
					what += " " + it.Name // "a black one": the same kind of piece in black
				}
			}
			res := wearDescribedRX(id, []string{what}, in.Items)
			outRes = &res
			if err = outfitErr(res); err == nil {
				got = strings.Join(res.Applied, ", ")
			}
		case "fixface": // (2.1.77) their face or hair went blank; (2.1.85) their own body put back exactly, and checked
			err = fixFace(clothPedID(id))
		case "original":
			err = putOriginalBack(id)
		case "copy":
			if clothPedID(in.From) == "" {
				err = errors.New("nobody called " + in.From + " is around")
			} else {
				err = copyOutfit(id, in.From)
			}
		case "keep":
			pid := clothPedID(id)
			n := npcSnapshot(pid)
			items, e := listWorn(pid)
			if e != nil || n.Key == "" {
				err = firstErr(e, errors.New("not a known person"))
			} else {
				ids := pieceItems(wornPieces(items))
				withNPC(n.Key, func(x *NPC) { x.KeptClothes, x.PersonalClothes, x.DressBreaks = ids, ids, false }) // (2.2.28) you asked for it kept; (2.2.38) put back after a respawn too
			}
		case "forget":
			if n := npcSnapshot(clothPedID(id)); n.Key != "" {
				withNPC(n.Key, func(x *NPC) { x.KeptClothes, x.PersonalClothes = nil, nil }) // (2.2.38) and the dashboard outfit
			}
		default:
			err = errors.New("unknown op")
		}
		if err != nil {
			if outRes != nil {
				w.WriteHeader(409)
				writeJSON(w, map[string]any{"error": err.Error(), "result": outRes})
				return
			}
			fail(w, 409, err.Error())
			return
		}
		persistMsg := ""
		switch in.Op {
		case "wear", "off", "style", "outfit", "change", "copy", "original":
			if id != "player" && clothPedID(id) != "" {
				mode := firstNonEmpty(in.Persist, "permanent")
				var act []clothPiece
				if outRes != nil {
					act = outRes.Actual
				}
				persistMsg = persistDashboardOutfit(id, mode, in.Op, prevKept, act)
			}
		}
		if outRes != nil {
			ok(w, map[string]any{"done": got, "result": outRes, "persist": persistMsg})
			return
		}
		ok(w, map[string]any{"done": got, "persist": persistMsg})
	})
}

func firstErr(e ...error) error {
	for _, x := range e {
		if x != nil {
			return x
		}
	}
	return nil
}

// despawnPed (2.2.10): a ped out of the world (a person swapped for a fresh copy of themselves). The game's
// deferred delete first; 4 s later, if the game still has it, the hard way (deleted, or hidden for good).
func despawnPed(id string) {
	if id == "" {
		return
	}
	sendCmd("ACT", "despawn", id, noID, "")
	go func() {
		time.Sleep(4 * time.Second)
		if w := currentWorld(); w != nil {
			if _, still := w.ped(id); still {
				sendCmd("ACT", "despawn_hard", id, noID, "")
				docWrite("outfits", "an old copy ("+id+") was still in the game 4 s after it was removed: removed the hard way")
			}
		}
	}()
}

// markDressBreaks (2.2.28): dressing this person took part of their face or hair off: no automatic dressing for
// them from now on (role outfit, kept outfit). The dashboard can still dress them by hand.
func markDressBreaks(pedID string) {
	n := npcSnapshot(pedID)
	if n.Key == "" || n.DressBreaks {
		return
	}
	withNPC(n.Key, func(x *NPC) { x.DressBreaks = true })
	docWrite("outfits", n.Name+": putting clothes on them takes part of their face or hair off: they won't be dressed automatically any more (role or kept outfit)")
}

// OutfitRev (2.2.38): one recorded outfit change of theirs.
type OutfitRev struct {
	Time   time.Time `json:"time"`
	Mode   string    `json:"mode"` // permanent, temporary, uniform
	Source string    `json:"source"`
	Items  []string  `json:"items"`
	Desc   string    `json:"desc"`
}

// persistDashboardOutfit (2.2.38): after a dashboard change that really went on: permanent (the default) makes it
// their outfit for good (kept on, put back after a respawn or restart); temporary leaves what's kept as it was;
// uniform makes it their role's uniform (an employee). prevKept: their kept outfit before the change.
func persistDashboardOutfit(who, mode, op string, prevKept []string, actual []clothPiece) string {
	pid := clothPedID(who)
	n := npcSnapshot(pid)
	if n.Key == "" {
		return ""
	}
	if actual == nil {
		items, err := listWorn(pid)
		if err != nil {
			return ""
		}
		actual = wornPieces(items)
	}
	ids := pieceItems(actual)
	rev := OutfitRev{Time: time.Now(), Mode: mode, Source: "dashboard " + op, Items: ids, Desc: piecesText(actual)}
	msg := ""
	good := false
	if it, err := listWorn(pid); err == nil {
		good = len(bodyMissing(ownBody(pid), it)) == 0
	}
	withNPC(n.Key, func(x *NPC) {
		switch mode {
		case "temporary":
			x.KeptClothes = prevKept // nothing kept from it
		default: // permanent, uniform
			x.PersonalClothes, x.KeptClothes, x.DressBreaks = ids, ids, false
		}
		if good {
			x.LastGoodClothes = ids
		}
		x.OutfitRevs = append(x.OutfitRevs, rev)
		if len(x.OutfitRevs) > 10 {
			x.OutfitRevs = x.OutfitRevs[len(x.OutfitRevs)-10:]
		}
	})
	if mode == "uniform" {
		if _, ok := employeeOf(n.Key); ok {
			msg = setRoleOutfit(n.Key)
		} else {
			msg = "not an employee: kept as their own outfit instead"
		}
	}
	personalMu.Lock()
	personalOn[n.Key] = pid // this body already wears it
	personalMu.Unlock()
	return msg
}

var (
	personalMu    sync.Mutex
	personalOn    = map[string]string{} // key -> the body (ped id) their dashboard outfit was last put on / checked
	personalFails = map[string]int{}
)

// personalOutfitTick (2.2.38): someone with an outfit set on the dashboard who's back in a new body (respawned,
// or a new session) gets it put back on, once per body. Not companions (their kept outfit does it), not an
// employee at work in a uniform, nobody whose clothes something else is handling right now.
func personalOutfitTick(s *Snapshot) {
	for _, p := range s.Peds {
		if p.Dead || p.Combat || p.Veh || p.Follower || p.Guard || s.distToPlayer(p) > 60 {
			continue
		}
		n := npcSnapshot(p.ID)
		if n.Key == "" || len(n.PersonalClothes) == 0 || n.DressBreaks || statusTagOf(p.ID) != "" {
			continue
		}
		personalMu.Lock()
		done := personalOn[n.Key] == p.ID || personalFails[n.Key] >= 3
		personalMu.Unlock()
		if done || changedRecently(p.ID, 60*time.Second) || clothIsBusy(p.ID) || outfitBusy(p.ID) {
			continue
		}
		if e, ok := employeeByKey(n.Key); ok && inWorkOutfit(e, s) {
			continue
		}
		personalMu.Lock()
		personalOn[n.Key] = p.ID
		personalMu.Unlock()
		go func(id, key, name string, want []string) {
			items, err := listWorn(id)
			if err != nil {
				return
			}
			if sameSet(pieceItems(wornPieces(items)), want) {
				return
			}
			if err := setPieces(id, want); err != nil {
				personalMu.Lock()
				personalFails[key]++
				personalMu.Unlock()
				docWrite("outfits", name+": their outfit from the dashboard couldn't go back on: "+err.Error())
				return
			}
			docWrite("outfits", name+": back in the outfit set for them on the dashboard")
		}(p.ID, n.Key, n.Name, append([]string(nil), n.PersonalClothes...))
	}
}
