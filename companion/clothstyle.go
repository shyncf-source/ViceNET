package main

import (
	"errors"
	"fmt"
	"math/rand"
	"regexp"
	"strings"
)

// (2.1.76) Dressing in a style: "something fancy", "something sexy", "formal and black", "beach clothes". The
// style picks a whole look (for a woman or a man: a dress and heels, or a blazer, shirt, trousers and dress
// shoes…); each piece of it is found with the same matcher as WearClothes, in the colours asked for, with any
// other words ("leather", "satin") as preferences. Their current outfit comes off (underwear, socks and
// jewelry stay unless the look has its own), the look goes on. All or nothing: if a piece the look needs
// can't be found for them, the next look for that style is tried, and if none fits nothing changes.

type clothLook [][]string // slots; each slot: alternatives tried in order; a slot starting "?" is optional

var outfitStyleWords = map[string][]string{
	"fancy":    {"fancy", "elegant", "classy", "dressy", "upscale", "glam", "glamorous", "gala", "chic", "date", "dinner", "nice", "expensive", "luxury", "rich"},
	"formal":   {"formal", "wedding", "funeral", "suit", "suited", "tuxedo", "black-tie", "smart", "court"},
	"sexy":     {"sexy", "hot", "revealing", "slutty", "seductive", "skimpy", "provocative", "naughty", "spicy", "risque", "flirty", "thot"},
	"club":     {"club", "clubbing", "party", "partying", "night", "nightclub", "rave", "going"},
	"casual":   {"casual", "chill", "relaxed", "everyday", "normal", "regular", "simple", "basic", "plain"},
	"sporty":   {"sporty", "gym", "workout", "athletic", "jog", "jogging", "run", "running", "exercise", "training", "yoga", "fitness"},
	"beach":    {"beach", "swim", "swimming", "pool", "swimwear", "tan", "tanning", "boat"},
	"business": {"business", "work", "office", "professional", "interview", "meeting", "job"},
	"street":   {"street", "gangster", "gangsta", "hood", "thug", "tough", "streetwear", "hip-hop", "hiphop", "baggy", "drip"},
	"lounge":   {"lounge", "comfy", "comfortable", "cozy", "sleep", "pajamas", "pyjamas", "lazy", "home"},
	"warm":     {"warm", "cold", "winter", "rain", "rainy", "chilly"},
	"biker":    {"biker", "rocker", "punk", "edgy", "leather"},
	"country":  {"country", "cowboy", "cowgirl", "western", "rodeo", "redneck"},
}

var outfitStyleLooks = map[string]map[bool][]clothLook{ // style -> male? -> looks
	"fancy": {
		false: {{{"cocktaildress", "satin dress", "bodycon dress", "dress"}, {"heel"}, {"?necklace"}, {"?earring"}},
			{{"satin blouse", "blouse", "bustier"}, {"pencilskirt", "fitted skirt"}, {"heel"}, {"?earring"}}},
		true: {{{"blazer"}, {"dressshirt", "shirt"}, {"dresspant", "chino"}, {"dressshoe", "loafer"}, {"?watch"}},
			{{"cuban shirt", "dressshirt"}, {"dresspant", "chino"}, {"loafer", "dressshoe"}, {"?chain"}}},
	},
	"formal": {
		false: {{{"maxidress", "satin dress", "cocktaildress", "dress"}, {"heel"}, {"?earring"}},
			{{"blazer"}, {"blouse", "shirt"}, {"dresspant", "pencilskirt"}, {"heel"}}},
		true: {{{"blazer"}, {"dressshirt", "shirt"}, {"dresspant"}, {"dressshoe"}, {"?watch"}}},
	},
	"sexy": {
		false: {{{"minidress", "bodycon dress", "strapless dress", "backless dress"}, {"stiletto", "heel"}},
			{{"bustier", "corset", "bandeau", "croptop"}, {"miniskirt", "hotpant"}, {"heel", "kneeboot"}},
			{{"croptop", "bandeau"}, {"legging", "slim jeans"}, {"heel"}}},
		true: {{{"cuban shirt", "hawaiian"}, {"slim jeans", "jean"}, {"loafer", "boot"}, {"?chain"}},
			{{"tanktop"}, {"slim jeans", "jean"}, {"sneaker", "boot"}, {"?chain"}}},
	},
	"club": {
		false: {{{"minidress", "sequin dress", "satin dress"}, {"heel"}, {"?earring"}},
			{{"croptop", "bustier"}, {"miniskirt", "leather pant"}, {"heel", "kneeboot"}}},
		true: {{{"cuban shirt", "shirt"}, {"slim jeans", "jean"}, {"loafer", "sneaker"}, {"?chain"}}},
	},
	"casual": {
		false: {{{"tshirt", "tanktop"}, {"jean", "short"}, {"sneaker"}}, {{"croptop", "tanktop"}, {"cutoff", "jean"}, {"sandal", "sneaker"}}},
		true:  {{{"tshirt"}, {"jean", "chino"}, {"sneaker"}}, {{"tshirt", "tanktop"}, {"short", "short cargo"}, {"sneaker", "slide"}}},
	},
	"sporty": {
		false: {{{"sportsbra", "sport tank"}, {"legging", "sport short"}, {"sneaker", "running trainer"}}},
		true:  {{{"sport tank", "sport tshirt", "tanktop"}, {"sport short", "trackpant", "jogger"}, {"sneaker", "running trainer"}}},
	},
	"beach": {
		false: {{{"bikinitop"}, {"bikinibtm"}, {"flipflop", "sandal"}, {"?sunglass"}}, {{"swimsuit"}, {"flipflop", "sandal"}, {"?sunhat"}}},
		true:  {{{"swimshort", "trunk"}, {"flipflop", "slide"}, {"?sunglass"}}},
	},
	"business": {
		false: {{{"blazer"}, {"blouse", "shirt"}, {"pencilskirt", "dresspant"}, {"heel", "loafer"}}},
		true:  {{{"dressshirt", "shirt"}, {"dresspant", "chino"}, {"loafer", "dressshoe"}, {"?blazer"}, {"?watch"}}},
	},
	"street": {
		false: {{{"hoodie", "croptop"}, {"cargo", "baggy jeans", "jogger"}, {"sneaker"}, {"?cap"}}},
		true:  {{{"hoodie", "tshirt"}, {"baggy jeans", "cargo", "jogger"}, {"sneaker"}, {"?cap"}, {"?chain"}}},
	},
	"lounge": {
		false: {{{"sweatshirt", "hoodie"}, {"jogger", "sweatpant", "legging"}, {"slide", "slipper"}}},
		true:  {{{"sweatshirt", "hoodie"}, {"jogger", "sweatpant"}, {"slide", "slipper"}}},
	},
	"warm": {
		false: {{{"jacket", "coat"}, {"jean", "legging"}, {"boot"}}},
		true:  {{{"jacket", "coat"}, {"hoodie", "sweatshirt", "tshirt"}, {"jean", "cargo"}, {"boot"}}},
	},
	"biker": {
		false: {{{"leatherjacket"}, {"tanktop", "croptop"}, {"leather pant", "jean"}, {"boot"}}},
		true:  {{{"leatherjacket"}, {"tshirt", "tanktop"}, {"jean"}, {"boot"}}},
	},
	"country": {
		false: {{{"flannel", "croptop"}, {"cutoff", "jean"}, {"boot"}, {"?cowboyhat"}}},
		true:  {{{"flannel", "shirt"}, {"jean"}, {"boot"}, {"?cowboyhat"}}},
	},
}

var outfitStyleWordRe = regexp.MustCompile(`[a-z\-]+`)

// readOutfitStyle: the style asked for, the colours, and other words to prefer ("satin", "leather").
func readOutfitStyle(desc string) (style string, colours []string, extra []string) {
	for _, w := range outfitStyleWordRe.FindAllString(strings.ToLower(desc), -1) {
		if style == "" {
			for st, l := range outfitStyleWords {
				for _, x := range l {
					if x == w {
						style = st
					}
				}
			}
			if style != "" {
				continue
			}
		}
		if colourFamily(w) != "" {
			colours = append(colours, w)
		} else if !cmStop[w] && len(w) > 3 && clothKinds[cmStem(w)].cats == nil && outfitStyleOf(w) == "" {
			switch w {
			case "something", "clothes", "outfit", "dressed", "look", "style", "more", "less", "really", "very", "kind", "sort", "stuff", "everything", "all", "from":
			default:
				extra = append(extra, w)
			}
		}
	}
	if style == "" && len(colours) > 0 && strings.Contains(strings.ToLower(desc), "all") {
		style = "casual"
	}
	return
}

func outfitStyleOf(w string) string {
	for st, l := range outfitStyleWords {
		for _, x := range l {
			if x == w {
				return st
			}
		}
	}
	return ""
}

// lookFor: the pieces of a whole look in that style for them ("" error when none can be put together).
func lookFor(desc string, male bool) (style string, picks []clothingItem, err error) {
	style, colours, extra := readOutfitStyle(desc)
	if style == "" {
		return "", nil, errors.New("no style in that (fancy, formal, sexy, club, casual, sporty, beach, business, street, lounge, warm, biker or country)")
	}
	looks := append([]clothLook(nil), outfitStyleLooks[style][male]...)
	rand.Shuffle(len(looks), func(i, j int) { looks[i], looks[j] = looks[j], looks[i] })
	pref := strings.Join(extra, " ")
	col := strings.Join(colours, " ")
	for _, look := range looks {
		picks = picks[:0]
		skip := map[string]bool{}
		ok := true
		for _, slot := range look {
			found := false
			for _, alt := range slot {
				optional := strings.HasPrefix(alt, "?")
				alt = strings.TrimPrefix(alt, "?")
				q := alt
				// the colour goes on every piece of the look (accessories only when it's "all black")
				if col != "" && (!optional || strings.Contains(strings.ToLower(desc), "all ")) {
					q = col + " " + q
				}
				if pref != "" {
					q += " " + pref
				}
				if it, ok2 := findCloth(q, male, skip); ok2 {
					picks = append(picks, it)
					skip[it.ID] = true
					found = true
					break
				}
				if optional {
					found = true
					break
				}
			}
			if !found {
				ok = false
				break
			}
		}
		if ok && len(picks) > 0 {
			return style, picks, nil
		}
	}
	return style, nil, fmt.Errorf("no %s look could be put together for a %s from the game's clothes", style, map[bool]string{true: "man", false: "woman"}[male])
}

// dressInStyle: their outfit comes off and the look goes on (underwear, socks and jewelry stay unless replaced).
func dressInStyle(who, desc string) (string, error) {
	pid := clothPedID(who)
	items, err := listWorn(pid)
	if err != nil {
		return "", err
	}
	cur := wornPieces(items)
	rememberOriginal(pid, cur)
	_, picks, err := lookFor(desc, pedIsMale(pid))
	if err != nil {
		return "", err
	}
	keepCats := map[string]bool{"Underwear": true, "Socks": true, "Watches & bracelets": true, "Rings": true, "Earrings": true, "Necklaces": true, "Glasses & face": true}
	newCats := map[string]bool{}
	var add []string
	nameOf := map[string]string{}
	for _, it := range picks {
		add = append(add, it.ID)
		nameOf[kitOf(it.ID)] = clothingName(it.ID)
		for c := range conflicts(it.Category) {
			newCats[c] = true
		}
	}
	var rm []string
	for _, p := range cur {
		if !keepCats[p.Category] || newCats[p.Category] {
			rm = append(rm, p.ID)
		}
	}
	r := outfitTx(who, pid, desc, "", add, rm, nameOf, true) // (2.2.36) verified
	if err := outfitErr(r); err != nil {
		return "", err
	}
	return strings.Join(r.Applied, ", "), nil
}

// (2.1.77) Dressing for whatever was asked: "a raid outfit", "something for the beach", "what a nurse wears".
// The person's own AI (in the same line it's already writing: no extra call) names the pieces that make that
// look for their body; each is found with the matcher. Colours said for the whole outfit ("all black raid
// gear") go on every piece that has none of its own. Only when no pieces were named does a known style
// (fancy, sexy, beach…) fill them in; anything else without pieces is refused, so nothing random goes on.
func dressOutfit(who, outfit, pieces string) (string, []string, error) {
	r, missing, err := dressOutfitR(who, outfit, pieces)
	if err != nil {
		return "", missing, err
	}
	if e := outfitErr(r); e != nil {
		return "", missing, e
	}
	return strings.Join(r.Applied, ", "), append(missing, r.Rejected...), nil
}

// dressOutfitR (2.2.36): dressOutfit with the verified result (what's really on, what the game refused).
func dressOutfitR(who, outfit, pieces string) (outfitResult, []string, error) {
	pid := clothPedID(who)
	if pid == "" {
		return outfitResult{}, nil, errors.New("they aren't around")
	}
	male := pedIsMale(pid)
	var want []string
	for _, p := range splitPieces(pieces) {
		if strings.TrimSpace(p) != "" {
			want = append(want, p)
		}
	}
	if len(want) == 0 { // pieces said in the outfit itself ("a red dress and heels")
		for _, p := range splitPieces(outfit) {
			if q := parseClothDesc(p); q.kind != "" {
				want = append(want, p)
			}
		}
	}
	if len(want) == 0 {
		if st, _, _ := readOutfitStyle(outfit); st != "" {
			got, err := dressInStyle(pid, outfit)
			if err != nil {
				return outfitResult{}, nil, err
			}
			return outfitResult{Status: "applied", Requested: outfit, Applied: strings.Split(got, ", "), IdentityPreserved: true}, nil, nil
		}
		return outfitResult{}, nil, errors.New("no pieces named for \"" + outfit + "\"")
	}
	var outfitCols []string
	for _, w := range cmWord.FindAllString(strings.ToLower(outfit), -1) {
		if colourFamily(w) != "" {
			outfitCols = append(outfitCols, w)
		}
	}
	items, err := listWorn(pid)
	if err != nil {
		return outfitResult{}, nil, err
	}
	cur := wornPieces(items)
	rememberOriginal(pid, cur)
	skip := map[string]bool{}
	usedCat := map[string]bool{}
	var picks []clothingItem
	var missing []string
	for _, w := range want {
		if q := parseClothDesc(w); len(q.colours) == 0 && len(outfitCols) > 0 {
			w = strings.Join(outfitCols, " ") + " " + w
		}
		it, ok := findCloth(w, male, skip)
		if !ok {
			missing = append(missing, w)
			continue
		}
		jewel := it.Category == "Watches & bracelets" || it.Category == "Rings" || it.Category == "Necklaces" || it.Category == "Earrings"
		if usedCat[it.Category] && !jewel {
			continue // one piece of each kind (two tops don't go on at once)
		}
		usedCat[it.Category] = true
		skip[it.ID] = true
		picks = append(picks, it)
	}
	if len(picks) == 0 {
		return outfitResult{}, missing, errors.New("none of those pieces are in the game's clothes for a " + map[bool]string{true: "man", false: "woman"}[male])
	}
	keepCats := map[string]bool{"Underwear": true, "Socks": true, "Watches & bracelets": true, "Rings": true, "Earrings": true, "Necklaces": true, "Glasses & face": true}
	newCats := map[string]bool{}
	var add []string
	nameOf := map[string]string{}
	for _, it := range picks {
		add = append(add, it.ID)
		nameOf[kitOf(it.ID)] = clothingName(it.ID)
		for c := range conflicts(it.Category) {
			newCats[c] = true
		}
	}
	var rm []string
	for _, p := range cur {
		if !keepCats[p.Category] || newCats[p.Category] {
			rm = append(rm, p.ID)
		}
	}
	r := outfitTx(who, pid, outfit, "", add, rm, nameOf, true)
	if len(missing) > 0 && r.ok() {
		r.Status = "partially_applied"
		r.Rejected = append(r.Rejected, missing...)
	}
	return r, missing, nil
}
