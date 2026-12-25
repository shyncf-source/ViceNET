package main

import (
	"fmt"
	"math/rand"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// (2.1.76) Finding the game's clothes from a description ("a red bandana", "black heels", "white tank top"),
// on this PC, no AI call. Every piece is indexed once by the words of its English name, its colour/style, and
// its internal name split into words (Hot-CofVIe's catalogue: GARMENT_S01_BANDANAPIRATE_FR1_… → bandana,
// pirate). A description is read as: the KIND of piece (bandana, heels, tank top…: only pieces of that kind
// can win; "a red bandana" used to pick any red hat), its COLOUR (a piece in that colour family wins when
// there is one: scarlet and burgundy are red, charcoal is grey), where it's worn ("around the neck" puts a
// bandana on the face rather than the head) and any other words (leather, cropped, tied…), which only break
// ties between pieces of the right kind and colour.

var cmDebug func(string)

type kindDef struct {
	hit  []string // item words that make a piece this kind
	cats []string // the categories it can be in (nil = any)
	must string   // a word the piece's name must also have (a cocktail dress is a dress, not a jumpsuit)
}

// kinds: what people call a piece -> the words that piece has in its name or internal name. (Stemmed: a
// trailing s is dropped on both sides.)
var clothKinds = map[string]kindDef{
	"bandana":       {[]string{"bandana", "headscarf"}, []string{"Hats & caps", "Masks"}, ""},
	"bandanna":      {[]string{"bandana", "headscarf"}, []string{"Hats & caps", "Masks"}, ""},
	"headscarf":     {[]string{"headscarf", "bandana"}, []string{"Hats & caps", "Masks"}, ""},
	"scarf":         {[]string{"headscarf", "bandana", "scarf"}, []string{"Hats & caps", "Masks"}, ""},
	"durag":         {[]string{"headscarf", "bandana"}, []string{"Hats & caps"}, ""},
	"headband":      {[]string{"headband"}, []string{"Hats & caps"}, ""},
	"cap":           {[]string{"cap"}, []string{"Hats & caps"}, ""},
	"baseball":      {[]string{"cap", "baseball"}, []string{"Hats & caps"}, ""},
	"hat":           {[]string{"hat", "cap", "beanie", "fedora", "bucket", "visor", "panama", "cowboy", "raffia"}, []string{"Hats & caps"}, ""},
	"beanie":        {[]string{"beanie"}, []string{"Hats & caps"}, ""},
	"fedora":        {[]string{"fedora", "panama"}, []string{"Hats & caps"}, ""},
	"panama":        {[]string{"panama", "fedora"}, []string{"Hats & caps"}, ""},
	"buckethat":     {[]string{"bucket"}, []string{"Hats & caps"}, ""},
	"visor":         {[]string{"visor"}, []string{"Hats & caps"}, ""},
	"cowboyhat":     {[]string{"cowboy"}, []string{"Hats & caps"}, ""},
	"sunhat":        {[]string{"sun", "raffia", "panama", "bucket"}, []string{"Hats & caps"}, ""},
	"helmet":        {[]string{"helmet"}, []string{"Helmets"}, ""},
	"sunglass":      {[]string{"shade", "sunglass", "aviator", "navigator"}, []string{"Glasses & face"}, ""},
	"shade":         {[]string{"shade", "sunglass", "aviator", "navigator"}, []string{"Glasses & face"}, ""},
	"aviator":       {[]string{"aviator"}, []string{"Glasses & face"}, ""},
	"glass":         {[]string{"glass", "spec", "shade"}, []string{"Glasses & face"}, ""},
	"spec":          {[]string{"spec", "glass"}, []string{"Glasses & face"}, ""},
	"mask":          {[]string{"mask", "balaclava", "gaiter", "respirator", "bandana"}, []string{"Masks"}, ""},
	"skimask":       {[]string{"ski", "balaclava"}, []string{"Masks"}, ""},
	"balaclava":     {[]string{"ski", "balaclava"}, []string{"Masks"}, ""},
	"gaiter":        {[]string{"gaiter"}, []string{"Masks"}, ""},
	"tshirt":        {[]string{"tshirt", "tee"}, []string{"T-shirts & shirts"}, ""},
	"tee":           {[]string{"tshirt", "tee"}, []string{"T-shirts & shirts"}, ""},
	"tanktop":       {[]string{"tanktop", "tank"}, []string{"T-shirts & shirts", "Undershirts & tanks"}, ""},
	"tank":          {[]string{"tanktop", "tank"}, []string{"T-shirts & shirts", "Undershirts & tanks"}, ""},
	"croptop":       {[]string{"crop", "cropped", "croptop"}, []string{"T-shirts & shirts", "Undershirts & tanks", "Overshirts (open)"}, ""},
	"polo":          {[]string{"polo"}, []string{"T-shirts & shirts"}, ""},
	"jersey":        {[]string{"jersey"}, []string{"T-shirts & shirts", "Overshirts (open)"}, ""},
	"henley":        {[]string{"henley"}, []string{"T-shirts & shirts"}, ""},
	"shirt":         {[]string{"shirt", "blouse"}, []string{"T-shirts & shirts", "Overshirts (open)"}, ""},
	"dressshirt":    {[]string{"buttoned", "collared", "dress", "oxford", "formal", "long"}, []string{"Overshirts (open)", "T-shirts & shirts"}, "shirt"},
	"buttonup":      {[]string{"shirt", "buttoned"}, []string{"Overshirts (open)", "T-shirts & shirts"}, ""},
	"blouse":        {[]string{"blouse", "shirt"}, []string{"Overshirts (open)", "T-shirts & shirts"}, ""},
	"hawaiian":      {[]string{"hawaiian", "cuban", "resort"}, []string{"Overshirts (open)"}, ""},
	"cuban":         {[]string{"cuban", "hawaiian"}, []string{"Overshirts (open)"}, ""},
	"flannel":       {[]string{"flannel", "plaid", "checked"}, []string{"Overshirts (open)"}, ""},
	"bra":           {[]string{"bra", "bandeau", "bustier"}, []string{"Undershirts & tanks"}, ""},
	"sportsbra":     {[]string{"sport"}, []string{"Undershirts & tanks"}, "bra"},
	"bustier":       {[]string{"bustier", "corset", "bodice"}, []string{"Undershirts & tanks", "T-shirts & shirts"}, ""},
	"corset":        {[]string{"corset", "bustier", "bodice"}, []string{"Undershirts & tanks", "T-shirts & shirts"}, ""},
	"bandeau":       {[]string{"bandeau", "tube", "strapless"}, []string{"Undershirts & tanks", "T-shirts & shirts"}, ""},
	"bikini":        {[]string{"bikini"}, []string{"Undershirts & tanks", "Underwear", "Swimwear"}, ""},
	"bikinitop":     {[]string{"bikini"}, []string{"Undershirts & tanks"}, ""},
	"bikinibtm":     {[]string{"bikini"}, []string{"Underwear"}, ""},
	"swimsuit":      {[]string{"swimsuit", "bodysuit", "plunge"}, []string{"Swimwear"}, ""},
	"onepiece":      {[]string{"swimsuit", "bodysuit"}, []string{"Swimwear"}, ""},
	"trunk":         {[]string{"swim"}, []string{"Shorts"}, ""},
	"swimshort":     {[]string{"swim", "board"}, []string{"Shorts"}, ""},
	"sweatshirt":    {[]string{"sweatshirt", "sweater"}, []string{"Sweatshirts"}, ""},
	"sweater":       {[]string{"sweater", "sweatshirt", "knitted", "cardigan"}, []string{"Sweatshirts", "Jackets"}, ""},
	"hoodie":        {[]string{"hoodie"}, []string{"Hoodies"}, ""},
	"jacket":        {[]string{"jacket", "blazer", "windbreaker", "bomber", "trucker", "coat"}, []string{"Jackets"}, ""},
	"coat":          {[]string{"coat", "jacket", "windbreaker", "parka"}, []string{"Jackets"}, ""},
	"blazer":        {[]string{"blazer", "breasted", "suit"}, []string{"Jackets"}, ""},
	"suitjacket":    {[]string{"blazer", "breasted", "suit"}, []string{"Jackets"}, ""},
	"bomber":        {[]string{"bomber"}, []string{"Jackets"}, ""},
	"windbreaker":   {[]string{"windbreaker", "track"}, []string{"Jackets"}, ""},
	"denimjacket":   {[]string{"trucker", "denim"}, []string{"Jackets"}, ""},
	"leatherjacket": {[]string{"biker", "racer", "leather"}, []string{"Jackets"}, ""},
	"cardigan":      {[]string{"cardigan"}, []string{"Jackets", "Sweatshirts"}, ""},
	"vest":          {[]string{"vest", "gilet"}, []string{"Vests", "Undershirts & tanks"}, ""},
	"jean":          {[]string{"jean", "denim"}, []string{"Pants & jeans"}, ""},
	"pant":          {[]string{"pant", "jean", "cargo", "chino", "jogger", "trouser", "sweatpant", "legging"}, []string{"Pants & jeans"}, ""},
	"trouser":       {[]string{"pant", "trouser", "chino", "dress"}, []string{"Pants & jeans"}, ""},
	"dresspant":     {[]string{"dress", "chino", "pressed", "tailored", "linen", "pleated", "suit"}, []string{"Pants & jeans"}, ""},
	"slack":         {[]string{"dress", "chino", "pressed", "pant"}, []string{"Pants & jeans"}, ""},
	"cargo":         {[]string{"cargo"}, []string{"Pants & jeans", "Shorts", "Skirts"}, ""},
	"chino":         {[]string{"chino"}, []string{"Pants & jeans", "Shorts"}, ""},
	"jogger":        {[]string{"jogger", "sweatpant", "track"}, []string{"Pants & jeans"}, ""},
	"sweatpant":     {[]string{"sweatpant", "jogger", "track"}, []string{"Pants & jeans"}, ""},
	"trackpant":     {[]string{"track", "jogger"}, []string{"Pants & jeans"}, ""},
	"legging":       {[]string{"legging"}, []string{"Pants & jeans", "Underwear"}, ""},
	"short":         {[]string{"short", "cutoff"}, []string{"Shorts"}, ""},
	"hotpant":       {[]string{"cutoff", "hotpant", "thigh", "high"}, []string{"Shorts"}, ""},
	"cutoff":        {[]string{"cutoff"}, []string{"Shorts", "Skirts"}, ""},
	"skirt":         {[]string{"skirt"}, []string{"Skirts"}, ""},
	"miniskirt":     {[]string{"mini"}, []string{"Skirts"}, "skirt"},
	"pencilskirt":   {[]string{"pencil", "tailored", "fitted"}, []string{"Skirts"}, ""},
	"maxiskirt":     {[]string{"maxi"}, []string{"Skirts"}, ""},
	"dress":         {[]string{"dress"}, []string{"Dresses"}, "dress"},
	"minidress":     {[]string{"mini"}, []string{"Dresses"}, "dress"},
	"maxidress":     {[]string{"maxi"}, []string{"Dresses"}, "dress"},
	"cocktaildress": {[]string{"cocktail", "satin", "slip", "bodycon", "fitted", "strapless"}, []string{"Dresses"}, "dress"},
	"gown":          {[]string{"maxi", "slit", "satin", "gown"}, []string{"Dresses"}, "dress"},
	"sundress":      {[]string{"sun", "strappy", "scoop"}, []string{"Dresses"}, "dress"},
	"romper":        {[]string{"romper"}, []string{"Dresses", "Jumpsuits"}, ""},
	"jumpsuit":      {[]string{"jumpsuit", "unitard", "coverall"}, []string{"Jumpsuits", "Dresses"}, ""},
	"bodysuit":      {[]string{"bodysuit", "unitard"}, []string{"Jumpsuits", "Swimwear"}, ""},
	"thong":         {[]string{"thong", "string"}, []string{"Underwear"}, ""},
	"panty":         {[]string{"bottom", "thong", "brief"}, []string{"Underwear"}, ""},
	"underwear":     {nil, []string{"Underwear"}, ""},
	"tight":         {[]string{"tight", "fishnet"}, []string{"Underwear", "Pants & jeans"}, ""},
	"lingerie":      {[]string{"lingerie", "lace", "fishnet", "bustier", "corset"}, []string{"Underwear", "Undershirts & tanks"}, ""},
	"shoe":          {nil, []string{"Shoes"}, ""},
	"sneaker":       {[]string{"sneaker", "trainer", "runner", "tennis", "top", "athletic", "running"}, []string{"Shoes"}, ""},
	"trainer":       {[]string{"sneaker", "trainer", "runner", "tennis", "athletic", "running"}, []string{"Shoes"}, ""},
	"heel":          {[]string{"stiletto", "heel", "court", "pump"}, []string{"Shoes"}, ""},
	"stiletto":      {[]string{"stiletto", "heel", "court"}, []string{"Shoes"}, ""},
	"pump":          {[]string{"stiletto", "heel", "court", "pump"}, []string{"Shoes"}, ""},
	"boot":          {[]string{"boot"}, []string{"Shoes"}, ""},
	"kneeboot":      {[]string{"kneehigh", "knee"}, []string{"Shoes"}, ""},
	"sandal":        {[]string{"sandal", "slide", "espadrille"}, []string{"Shoes"}, ""},
	"flipflop":      {[]string{"flipflop", "flip", "flop", "thong"}, []string{"Shoes"}, ""},
	"slide":         {[]string{"slide"}, []string{"Shoes"}, ""},
	"loafer":        {[]string{"loafer", "moccasin"}, []string{"Shoes"}, ""},
	"dressshoe":     {[]string{"brogue", "oxford", "loafer", "monk", "leather"}, []string{"Shoes"}, ""},
	"slipper":       {[]string{"slipper", "slide"}, []string{"Shoes"}, ""},
	"sock":          {[]string{"sock"}, []string{"Socks"}, ""},
	"watch":         {[]string{"watch", "chronograph", "digital"}, []string{"Watches & bracelets"}, ""},
	"bracelet":      {[]string{"bracelet", "bangle", "cuff", "wristband"}, []string{"Watches & bracelets", "Rings"}, ""},
	"ring":          {[]string{"ring", "signet"}, []string{"Rings", "Unknown (nothing visible)"}, ""},
	"necklace":      {[]string{"necklace", "chain", "choker", "pendant"}, []string{"Necklaces"}, ""},
	"chain":         {[]string{"chain", "cuban", "curb", "rope"}, []string{"Necklaces"}, ""},
	"choker":        {[]string{"choker"}, []string{"Necklaces"}, ""},
	"earring":       {[]string{"earring", "hoop", "stud", "drop", "huggie"}, []string{"Earrings"}, ""},
	"hoop":          {[]string{"hoop"}, []string{"Earrings"}, ""},
	"glove":         {[]string{"glove"}, []string{"Hand items"}, ""},
	"headphone":     {[]string{"headphone", "earbud", "clef"}, []string{"Headphones"}, ""},
	"towel":         {[]string{"towel"}, []string{"Towels"}, ""},
	"armor":         {[]string{"armor", "armour", "guard", "chest"}, []string{"Body armour"}, ""},
	"armour":        {[]string{"armor", "armour", "guard", "chest"}, []string{"Body armour"}, ""},
	"combatboot":    {[]string{"tactical", "combat", "military", "work", "logger"}, []string{"Shoes"}, "boot"},
}

// phrases people use for one kind, joined before reading the words
var clothPhrases = strings.NewReplacer(
	"t-shirt", "tshirt", "t shirt", "tshirt", "tee shirt", "tshirt", "tank top", "tanktop", "tank-top", "tanktop",
	"crop top", "croptop", "crop-top", "croptop", "flip flops", "flipflop", "flip-flops", "flipflop", "flip flop", "flipflop",
	"high heels", "heel", "high-heels", "heel", "sports bra", "sportsbra", "ski mask", "skimask", "neck gaiter", "gaiter",
	"dress shoes", "dressshoe", "dress shoe", "dressshoe", "dress shirt", "dressshirt", "dress pants", "dresspant",
	"suit jacket", "suitjacket", "suit pants", "dresspant", "mini skirt", "miniskirt", "pencil skirt", "pencilskirt",
	"maxi skirt", "maxiskirt", "mini dress", "minidress", "maxi dress", "maxidress", "cocktail dress", "cocktaildress",
	"evening gown", "gown", "sun dress", "sundress", "button up", "buttonup", "button-up", "buttonup", "button down", "buttonup",
	"hot pants", "hotpant", "booty shorts", "hotpant", "daisy dukes", "hotpant", "swim trunks", "trunk", "swim shorts", "swimshort",
	"board shorts", "swimshort", "bikini top", "bikinitop", "bikini bottoms", "bikinibtm", "bikini bottom", "bikinibtm",
	"one piece", "onepiece", "one-piece", "onepiece", "bucket hat", "buckethat", "cowboy hat", "cowboyhat", "sun hat", "sunhat",
	"baseball cap", "baseball", "knee high boots", "kneeboot", "knee-high boots", "kneeboot", "thigh high boots", "kneeboot",
	"track pants", "trackpant", "track suit", "trackpant", "denim jacket", "denimjacket", "jean jacket", "denimjacket",
	"leather jacket", "leatherjacket", "du-rag", "durag", "do-rag", "durag", "doo rag", "durag",
	"tactical vest", "armor", "bulletproof vest", "armor", "bullet proof vest", "armor", "body armor", "armor", "body armour", "armor",
	"plate carrier", "armor", "kevlar vest", "armor", "kevlar", "armor", "combat boots", "combatboot", "tactical boots", "combatboot",
	"military boots", "combatboot", "work boots", "combatboot",
)

// the words of internal names (greedy longest match splits "BANDANAHEADBAND" into bandana + headband)
var codeVocab = strings.Fields(`hat cap casual tshirt crewneck tanktop tank top shoes shoe sneakers flipflops shirt pants jeans shades
square sweatshirt cargo track wrap bandana jacket denim hoodie pullover cropped crop canvas shorts sports sport swim swimming bikini
bra bucket dress mini pencil skirt swimsuit courts sandals aviators balaclava rectangle zip undies clogs round helmet motor watch
chinos base bottoms tops boots logger necklace chain blazer cuban strapless leggings bracelet bangle polo tube suit work neck gaiter
beanie beaded bead specs loafers masks mask tactical cycle headphones over inner armor torso military henley plunge brogues visor
fedora fullbody romper bodice corset bustier sun thong zipneck cardigan kneehigh halter safety moccasin chore biker army tunic
cocktail balcony headband pirate raglan hoop novelty racer bodysuit ankle monk pendant lingerie gstring vneck slippers cowboy signet
boilersuit woven tights baseball bomber fur shacket harrington field chelsea oxford hotpants board butterfly duty drop dangle cateye
gilet jumpsuit casual sleeveless vest crowex earrings piercings tights gloves glove armour plate carrier piercing`)

var (
	cmOnce  sync.Once
	cmIndex []cmItem
	cmWord  = regexp.MustCompile(`[a-z0-9]+`)
)

type cmItem struct {
	it      clothingItem
	words   map[string]bool // name + internal name, stemmed
	named   map[string]bool // the English name's words only
	style   map[string]bool // style words, stemmed
	colours []string        // colour families in the style, first = main colour
}

func cmStem(w string) string {
	if len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
		w = w[:len(w)-1]
	}
	return w
}

func splitCode(code string) []string {
	code = strings.ToLower(code)
	for _, p := range []string{"garment_s01_", "garmentset_s01_", "costume_"} {
		code = strings.TrimPrefix(code, p)
	}
	if i := regexp.MustCompile(`_[mf]r\d*_`).FindStringIndex(code); i != nil {
		code = code[:i[0]]
	}
	var out []string
	for _, part := range strings.Split(code, "_") {
		for i := 0; i < len(part); {
			best := ""
			for _, v := range codeVocab {
				if len(v) > len(best) && strings.HasPrefix(part[i:], v) {
					best = v
				}
			}
			if best == "" {
				i++
				continue
			}
			out = append(out, best)
			i += len(best)
		}
	}
	return out
}

func cmBuild() {
	cmOnce.Do(func() {
		for _, it := range clothingItems() {
			if strings.HasPrefix(it.Category, "Other") || strings.HasPrefix(it.Category, "Named") {
				continue
			}
			x := cmItem{it: it, words: map[string]bool{}, named: map[string]bool{}, style: map[string]bool{}}
			name := strings.ToLower(it.Name + " " + it.MenuName)
			for _, w := range cmWord.FindAllString(name+" "+clothPhrases.Replace(name), -1) { // its own words and the joined ones
				x.words[cmStem(w)] = true
				x.named[cmStem(w)] = true
			}
			for _, w := range splitCode(clothCodeName(it.ID)) {
				x.words[cmStem(w)] = true
			}
			if x.words["crop"] || x.words["cropped"] {
				x.words["croptop"] = true
			}
			for _, w := range cmWord.FindAllString(strings.ToLower(it.Style), -1) {
				x.style[cmStem(w)] = true
				if f := colourFamily(w); f != "" {
					dup := false
					for _, c := range x.colours {
						dup = dup || c == f
					}
					if !dup {
						x.colours = append(x.colours, f)
					}
				}
			}
			cmIndex = append(cmIndex, x)
		}
		// (2.1.77) garments that only have an internal name (not in the game's clothing list)
		for _, id := range codeOnlyIDs() {
			it, ok := codeOnlyItem(id)
			if !ok || it.Category == "Outfit sets" || it.Category == "Other clothes" {
				continue
			}
			x := cmItem{it: it, words: map[string]bool{}, named: map[string]bool{}, style: map[string]bool{}}
			for _, w := range splitCode(clothCodeName(id)) {
				x.words[cmStem(w)] = true
				x.named[cmStem(w)] = true
			}
			cmIndex = append(cmIndex, x)
		}
	})
}

// colour families: a word -> its family ("" when it isn't a colour)
var colourFam = map[string]string{}

func init() {
	for fam, l := range map[string]string{
		"red":     "red scarlet crimson cherry ruby burgundy wine maroon oxblood brick rust russet blood",
		"pink":    "pink fuchsia magenta rose blush coral salmon hot",
		"orange":  "orange tangerine peach apricot amber ocher ochre cinnamon",
		"yellow":  "yellow mustard lemon chartreuse canary",
		"green":   "green olive lime moss forest sage mint emerald khaki jungle leafy army",
		"blue":    "blue navy indigo cobalt azure sky cornflower denim royal midnight",
		"teal":    "teal turquoise aqua aquamarine cyan",
		"purple":  "purple violet lilac lavender plum mauve",
		"brown":   "brown chocolate walnut chestnut tan taupe camel coffee mocha bronze sand sandstone almond",
		"beige":   "beige cream ivory ecru stone oat nude",
		"white":   "white snow pearl icy",
		"grey":    "grey gray charcoal slate steel pewter anthracite graphite smoky ash heather melange",
		"black":   "black jet onyx ebony",
		"gold":    "gold golden",
		"silver":  "silver platinum chrome",
		"camo":    "camo camouflage",
		"leopard": "leopard cheetah tiger snakeskin gator zebra",
	} {
		for _, w := range strings.Fields(l) {
			colourFam[w] = fam
		}
	}
}

func colourFamily(w string) string { return colourFam[strings.ToLower(w)] }

var cmStop = map[string]bool{"a": true, "an": true, "the": true, "my": true, "your": true, "his": true, "her": true, "some": true, "on": true,
	"put": true, "wear": true, "with": true, "and": true, "of": true, "pair": true, "new": true, "that": true, "this": true, "one": true,
	"for": true, "in": true, "into": true, "around": true, "it": true, "something": true, "piece": true, "like": true, "nice": true,
	"cute": true, "please": true, "baby": true, "babe": true, "just": true, "go": true, "get": true, "wearing": true, "color": true, "colour": true}

// cmQuery: a description read into kind, colours, where it's worn and other words.
type cmQuery struct {
	kind       string
	colours    []string
	rawColours []string
	cats       map[string]bool // a group word (top, feet…) when there's no kind
	where      string          // "head" or "face"
	words      []string
}

func parseClothDesc(desc string) cmQuery {
	d := clothPhrases.Replace(strings.ToLower(desc))
	var q cmQuery
	q.cats = map[string]bool{}
	for _, w := range cmWord.FindAllString(d, -1) {
		if cmStop[w] {
			continue
		}
		s := cmStem(w)
		switch {
		case clothKinds[s].cats != nil || clothKinds[s].hit != nil:
			if q.kind == "" || len(clothKinds[s].hit) > 0 && len(clothKinds[q.kind].hit) == 0 {
				q.kind = s
			}
		case colourFamily(w) != "":
			q.colours = append(q.colours, colourFamily(w))
			q.rawColours = append(q.rawColours, w)
		case w == "head" || w == "hair" || w == "forehead":
			q.where = "head"
		case w == "face" || w == "neck" || w == "mouth" || w == "nose":
			q.where = "face"
		default:
			if cs := catsFor(w); cs != nil {
				for _, c := range cs {
					q.cats[c] = true
				}
			} else if len(w) > 2 {
				q.words = append(q.words, s)
			}
		}
	}
	return q
}

// findCloth: the best piece for the description, for a man or a woman (skip: ids not to pick). ok false when
// nothing of that kind exists for them.
func findCloth(desc string, male bool, skip map[string]bool) (clothingItem, bool) {
	cmBuild()
	q := parseClothDesc(desc)
	if q.kind == "" && len(q.cats) == 0 && len(q.words) == 0 {
		return clothingItem{}, false
	}
	kd := clothKinds[q.kind]
	inCats := func(c string, l []string) bool {
		for _, x := range l {
			if x == c {
				return true
			}
		}
		return false
	}
	type cand struct {
		it     clothingItem
		score  float64
		byName bool
	}
	var pool []cand
	kindHit, nameHit := false, false
	for _, x := range cmIndex {
		if skip[x.it.ID] || !fitsSex(x.it, male) || strings.HasPrefix(x.it.Category, "Unknown") && q.kind != "ring" {
			continue
		}
		sc := 0.0
		if q.kind != "" {
			if kd.cats != nil && !inCats(x.it.Category, kd.cats) {
				continue
			}
			hit, byName := len(kd.hit) == 0, false
			for _, h := range kd.hit {
				if x.words[cmStem(h)] {
					hit = true
					byName = byName || x.named[cmStem(h)]
				}
			}
			if hit && byName {
				nameHit = true // its real name says so (not only its internal name)
			}
			if hit && kd.must != "" && !x.named[kd.must] {
				hit = false
			}
			if hit && len(kd.hit) > 0 {
				sc += 10
				kindHit = true
			}
		} else if len(q.cats) > 0 {
			if !q.cats[x.it.Category] {
				continue
			}
		}
		where := q.where
		if where == "" && (q.kind == "bandana" || q.kind == "bandanna" || q.kind == "headscarf" || q.kind == "scarf") {
			where = "head" // said with nowhere: tied on the head
		}
		switch where {
		case "head":
			if x.it.Category == "Hats & caps" {
				sc += 5
			}
		case "face":
			if x.it.Category == "Masks" {
				sc += 5
			}
		}
		for _, w := range q.rawColours {
			if x.style[cmStem(w)] {
				sc += 1 // the very word ("red", not only "russet")
			}
		}
		for i, c := range q.colours {
			for j, f := range x.colours {
				if f == c {
					if j == 0 {
						sc += 6 - float64(i)*0.5
					} else {
						sc += 4 - float64(i)*0.5
					}
					break
				}
			}
		}
		// any word of the piece's real name in the game's assets ("ringer", "scoop", "joggers", "satin")
		for _, w := range q.words {
			if x.words[w] {
				sc += 2
			} else if x.style[w] {
				sc += 1
			}
		}
		if q.kind == "" && len(q.cats) == 0 && sc < 2 {
			continue
		}
		pool = append(pool, cand{x.it, sc, q.kind != "" && sc >= 10 && nameHitOf(x, kd)})
	}
	// (2.2.36) the kind asked for is a hard requirement: a kind with no categories of its own picks nothing when no
	// piece really is that kind by its words (it used to fall back to anything, scored by colour); one with
	// categories stays inside them; and a skirt or a dress is never pants, jeans or shorts, whatever the catalogue
	// filed it under
	if q.kind != "" && len(kd.hit) > 0 && !kindHit && kd.cats == nil { // (kinds with categories: those already bind it)
		return clothingItem{}, false
	}
	if legWear[q.kind] {
		k := pool[:0]
		for _, c := range pool {
			if !legNotSkirtRe.MatchString(strings.ToLower(c.it.Name + " " + c.it.Style)) {
				k = append(k, c)
			}
		}
		pool = k
	}
	if q.kind != "" && kindHit { // only pieces that really are that kind (by their real name, when any are)
		k := pool[:0]
		for _, c := range pool {
			if c.score >= 10 && (!nameHit || c.byName) {
				k = append(k, c)
			}
		}
		pool = k
	}
	if len(pool) == 0 {
		return clothingItem{}, false
	}
	sort.SliceStable(pool, func(i, j int) bool { return pool[i].score > pool[j].score })
	if cmDebug != nil {
		for i := 0; i < len(pool) && i < 6; i++ {
			cmDebug(pool[i].it.Name + " | " + pool[i].it.Style + fmt.Sprint(" ", pool[i].score))
		}
	}
	top := pool[0].score
	n := 0
	for n < len(pool) && pool[n].score > top-0.01 {
		n++
	}
	return pool[rand.Intn(n)].it, true
}

// legWear (2.2.36): kinds that are not pants (a request for one never gets pants, jeans or shorts).
var legWear = map[string]bool{"skirt": true, "miniskirt": true, "pencilskirt": true, "maxiskirt": true, "dress": true, "minidress": true,
	"maxidress": true, "cocktaildress": true, "sundress": true, "gown": true}
var legNotSkirtRe = regexp.MustCompile(`\b(pants|jeans|shorts|trousers|joggers|leggings|chinos|cargos|slacks|sweatpants)\b`)

func nameHitOf(x cmItem, kd kindDef) bool {
	for _, h := range kd.hit {
		if x.named[cmStem(h)] {
			return true
		}
	}
	return false
}

// splitPieces: "a black dress and heels, gold earrings" -> the separate pieces (words without a kind of their
// own stay with the piece before: "black and white sneakers" is one).
func splitPieces(desc string) []string {
	var out []string
	for _, part := range regexp.MustCompile(`(?i),|;|\band\b|\bwith\b|&|\bplus\b`).Split(desc, -1) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if len(out) > 0 && parseClothDesc(part).kind == "" && len(parseClothDesc(part).cats) == 0 {
			out[len(out)-1] += " " + part
			continue
		}
		out = append(out, part)
	}
	// a colour said before its piece ("black and white sneakers") lands on the first part: move it on
	if len(out) > 1 && parseClothDesc(out[0]).kind == "" && len(parseClothDesc(out[0]).cats) == 0 {
		out[1] = out[0] + " " + out[1]
		out = out[1:]
	}
	return out
}
