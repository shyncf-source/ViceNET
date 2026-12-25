package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Bio is a character profile in SkyrimNet's format (helpers/generate_profile.prompt), written by the
// CharacterProfileGeneration LLM the first time you talk to someone and editable on the dashboard.
type Bio struct {
	Summary          string `json:"summary"`
	Personality      string `json:"personality"`
	Background       string `json:"background"`
	Appearance       string `json:"appearance"`
	Skills           string `json:"skills"`
	Relationships    string `json:"relationships"`
	Aspirations      string `json:"aspirations"`
	Occupation       string `json:"occupation"`
	SpeechStyle      string `json:"speech_style"`
	InterjectSummary string `json:"interject_summary"`
	// structured identity (persistent NPCs)
	FullName    string         `json:"full_name,omitempty"`
	DateOfBirth string         `json:"date_of_birth,omitempty"`
	Looks       string         `json:"looks,omitempty"`
	Tattoos     string         `json:"tattoos,omitempty"`
	Clothing    string         `json:"clothing,omitempty"`
	Address     *Address       `json:"address,omitempty"` // 1.14: where they live (or homeless), pinned on the map
	PedType     string         `json:"ped_type,omitempty"`
	Public      *PublicProfile `json:"public,omitempty"`   // 1.18: what anyone can see about them (schedule.go)
	Schedule    []ScheduleItem `json:"schedule,omitempty"` // 1.18: their usual day; home = Address
	Generated   time.Time      `json:"generated"`
	Source      string         `json:"source"` // ai, edited
}

var (
	bioMu      sync.Mutex
	bioPending = map[string]bool{}
)

// ensureBio starts writing a bio in the background if there's none yet.
func ensureBio(id string) {
	if !C().AutoBios || !roleUsable("CharacterProfileGeneration") {
		return
	}
	n := npcSnapshot(id)
	if n.Bio != nil || n.Key == "" {
		return
	}
	bioMu.Lock()
	if bioPending[n.Key] {
		bioMu.Unlock()
		return
	}
	if !bioAllowed(id, n.Key) { // (2.0.31) the bio budget
		bioMu.Unlock()
		return
	}
	bioPending[n.Key] = true
	bioMu.Unlock()
	go func() {
		defer func() { bioMu.Lock(); delete(bioPending, n.Key); bioMu.Unlock() }()
		// Background work never crowds out dialogue: at most two bios at once, and not while someone is
		// answering the player.
		bioSem <- struct{}{}
		defer func() { <-bioSem }()
		for i := 0; i < 60 && dialogueBusy(); i++ {
			time.Sleep(500 * time.Millisecond)
		}
		waitPlayerFirst(30 * time.Second) // (2.2.40) and not alongside a reply to the player
		if _, err := generateBio(id, ""); err != nil {
			logf("bio for %s: %v", n.Name, err)
		}
	}()
}

var jsonObjRe = regexp.MustCompile(`(?s)\{.*\}`)

func generateBio(id, extra string) (*Bio, error) { return generateBioOpts(id, extra, false) }

// generateBioOpts: newHome = pick a new address too (else a known home is kept).
func generateBioOpts(id, extra string, newHome bool) (*Bio, error) {
	n := npcSnapshot(id)
	if strings.HasPrefix(n.PersistReason, "made for a mission") && n.Occupation != "" {
		extra = strings.TrimSpace("They were made for a job and this is fixed: they are " + n.Occupation + ". Their whole profile fits that (job, background, why they'd be where they are). " + extra) // (2.2.14)
	}
	s := currentWorld()
	g := "male"
	if !n.Male {
		g = "female"
	}
	state := ""
	if s != nil {
		if p, ok := s.ped(id); ok {
			state = pedState(p)
		}
	}
	// where they could live (real places with a map position), from where they are now
	metX, metY, cash := 0.0, 0.0, int64(0)
	if s != nil {
		metX, metY = s.Player.X, s.Player.Y
		if p, ok := s.ped(id); ok {
			metX, metY, cash = p.X, p.Y, p.Cash
		}
	}
	if metX == 0 && metY == 0 && (n.LastPos[0] != 0 || n.LastPos[1] != 0) {
		metX, metY = n.LastPos[0], n.LastPos[1]
	}
	addrOpts := addressOptions(n, metX, metY, cash)
	so := scheduleOptions(n, metX, metY, cash, false)
	out, err := chat("CharacterProfileGeneration", []Msg{{Role: "user", Content: renderPrompt("character_profile.tmpl", map[string]any{
		"Quick": func() string {
			if n.Quick == nil {
				return ""
			}
			return quickBioText(n.Quick) + "\nWhat the game says about them:\n" + n.Quick.Facts
		}(),
		"AddressOptions": addressOptionsText(addrOpts), "PedType": n.PedType, "Wealth": wealthOf(n, cash), "Cash": cash,
		"Setting": renderPrompt("setting.tmpl", nil), "Name": n.Name, "Sex": g, "Age": clampAge(n, n.Age), "Occupation": n.Occupation, "ModelTruth": modelTruth(n),
		"Traits": strings.Join(n.Traits, ", "), "Group": groupText(n.Group), "Police": n.Police, "Voice": fmt.Sprintf("%08X", uint32(n.GameVoice)),
		"Location": func() string {
			if s == nil {
				return "Vice City"
			}
			return describeLocation(s.Player.X, s.Player.Y, s.Player.Interior)
		}(),
		"Doing": state, "Workplace": workplaceHint(id), "Area": knowledgeFor(id, ""), "Scene": func() string {
			sc, at := sceneDescription()
			if time.Since(at) < 5*time.Minute {
				return sc
			}
			return ""
		}(),
		"Items": strings.Join(n.Items, ", "), "Events": eventLines(recentEvents(id, 8)),
		"History": historyText(n, 12), "Extra": extra, "Persistent": n.Persistent, "ScheduleOptions": so.Text,
	})}}, n.Name)
	if err != nil {
		return nil, err
	}
	var b Bio
	m := jsonObjRe.FindString(out)
	if m == "" || json.Unmarshal([]byte(m), &b) != nil {
		// Some models return lists for the bullet fields: accept any JSON values.
		var raw map[string]any
		if m == "" || json.Unmarshal([]byte(m), &raw) != nil {
			return nil, errors.New("the profile reply wasn't JSON")
		}
		str := func(k string) string {
			switch v := raw[k].(type) {
			case string:
				return v
			case []any:
				var p []string
				for _, x := range v {
					p = append(p, "- "+fmt.Sprint(x))
				}
				return strings.Join(p, "\n")
			}
			return ""
		}
		b = Bio{Summary: str("summary"), Personality: str("personality"), Background: str("background"), Appearance: str("appearance"),
			Skills: str("skills"), Relationships: str("relationships"), Aspirations: str("aspirations"), Occupation: str("occupation"),
			SpeechStyle: str("speech_style"), InterjectSummary: str("interject_summary")}
	}
	var extraOut struct {
		DOB      string `json:"date_of_birth"`
		Option   string `json:"address_option"`
		Hometown string `json:"hometown"`
	}
	_ = json.Unmarshal([]byte(m), &extraOut)
	if n.Occupation != "" || b.Occupation != "" {
		n.Occupation = firstNonEmpty(b.Occupation, n.Occupation)
	}
	if j := modelJob(n.ModelName); j != "" { // (2.0.25) the model's job wins over what the writer put
		b.Occupation, n.Occupation = j, j
	}
	b.DateOfBirth = dobFor(n, firstNonEmpty(extraOut.DOB, b.DateOfBirth))
	b.Address = pickAddress(addrOpts, extraOut.Option)
	if b.Address != nil && b.Address.Visitor {
		b.Address.Hometown = strings.TrimSpace(extraOut.Hometown)
		if b.Address.Hometown == "" && n.Quick != nil {
			b.Address.Hometown = n.Quick.Hometown
		}
	}
	b.PedType = n.PedType
	sr := parseSchedReply(m)
	b.Public = sr.Public
	home := b.Address
	if old := n.Bio; old != nil && old.Address != nil && !newHome {
		home = old.Address
	}
	b.Schedule = resolveSchedule(sr.Schedule, home, so, b.Address != nil && b.Address.Visitor)
	if b.Public == nil && n.Quick != nil {
		b.Public = n.Quick.Public
	}
	b.Generated, b.Source = time.Now(), "ai"
	withNPC(id, func(x *NPC) {
		if old := x.Bio; old != nil && old.Address != nil && !newHome {
			b.Address = old.Address // a home doesn't move when the bio is rewritten (unless asked: new_address)
		}
		x.Bio = &b
		if x.Car == nil && x.ModelName != "" {
			x.Car = assignCar(*x)
		}
		if b.Occupation != "" && !strings.HasPrefix(x.PersistReason, "made for a mission") {
			x.Occupation = b.Occupation
		} else if strings.HasPrefix(x.PersistReason, "made for a mission") {
			// (2.2.14) someone made for a job stays what the job made them (the debt collector came out a
			// rideshare driver who'd never heard of the envelope)
			x.Bio.Occupation = x.Occupation
		}
		enforceModelJob(x)
		if x.DOB == "" {
			x.DOB = b.DateOfBirth
		}
	})
	publish("bio", n.Name, "Character profile written: "+truncate(b.Summary, 160), nil)
	saveNPCStore()
	return &b, nil
}

// bioText: the profile block for prompts (SkyrimNet's character_bio sections).
func bioTextBase(n NPC) string {
	var b strings.Builder
	if n.Bio == nil && n.Quick != nil {
		fmt.Fprintf(&b, "## %s\n%s\n", n.Name, describePersona(n))
		b.WriteString(quickBioText(n.Quick))
		b.WriteString(nicknamesSection(n))
		return b.String()
	}
	if n.Bio == nil {
		fmt.Fprintf(&b, "%s\n", describePersona(n))
		if e, ok := employeeByKey(n.Key); ok { // (2.1.62)
			fmt.Fprintf(&b, "You work for %s as their %s at %s.\n", playerName(), e.Role, e.WorkName)
		}
		if n.Police {
			b.WriteString("You are a Vice City police officer (VCPD) on duty.\n")
		}
		return b.String()
	}
	sec := func(t, v string) {
		if strings.TrimSpace(v) != "" {
			fmt.Fprintf(&b, "### %s\n%s\n", t, strings.TrimSpace(v))
		}
	}
	fmt.Fprintf(&b, "## %s\n", n.Name)
	sec("What the game made you", n.PedType)
	if n.Car != nil {
		sec("Your car", carText(n.Car))
	}
	sec("Summary", n.Bio.Summary)
	sec("Occupation", occupationNow(n)) // (2.1.62) their job for the player, in every prompt
	sec("Personality", n.Bio.Personality)
	sec("Background", n.Bio.Background)
	sec("Appearance", n.Bio.Appearance)
	sec("Skills", n.Bio.Skills)
	sec("Relationships", n.Bio.Relationships)
	sec("Aspirations", n.Bio.Aspirations)
	sec("Speech style", n.Bio.SpeechStyle)
	b.WriteString(traitsSection(n))
	b.WriteString(nicknamesSection(n))
	if a := n.Bio.Address; a != nil {
		if a.Homeless {
			sec("Home", a.Text+" (homeless)")
		} else if a.Visitor {
			sec("Home", "You're visiting Vice City"+func() string {
				if a.Hometown != "" {
					return " from " + a.Hometown
				}
				return ""
			}()+": you're staying at "+a.Text+".")
		} else {
			sec("Home", "You live at "+a.Text+".")
		}
	}
	if n.Bio.DateOfBirth != "" {
		sec("Born", n.Bio.DateOfBirth)
	}
	return b.String()
}

func interjectText(n NPC) string {
	if n.Bio != nil && n.Bio.InterjectSummary != "" {
		return n.Bio.InterjectSummary
	}
	return "speaks up when addressed or when something happens right next to them; " + strings.Join(n.Traits, ", ")
}

var bioSem = make(chan struct{}, 2)

// dialogueBusy: an NPC is forming a reply right now.
func dialogueBusy() bool {
	busyMu.Lock()
	defer busyMu.Unlock()
	return len(busy) > 0
}

// workplaceHint: where this person probably works, from where they stand: inside a shop, behind a counter
// (a scenario indoors), outside a business doing their routine. A hint for the profile, not a fact.
func workplaceHint(id string) string {
	s := currentWorld()
	if s == nil || len(places) == 0 {
		return ""
	}
	p, ok := s.ped(id)
	if !ok {
		return ""
	}
	pl, d := nearestPlace(p.X, p.Y)
	if groupName(uint32(p.Grp)) == "REL_SERVICE" {
		// the game itself puts them in its service-staff group
		if d <= 70 {
			return fmt.Sprintf("The game lists them as service staff, at %s (%s): they work there.", pl.Name, strings.ToLower(pl.Category))
		}
		return "The game lists them as service staff: they work at the business right here."
	}
	if d > 70 {
		return ""
	}
	indoors := p.Int != nil && *p.Int > 0
	work := map[string]bool{"Shops": true, "Food & Drink": true, "Gas Stations": true, "Hotels & Motels": true, "Services": true, "Entertainment & Leisure": true, "Industrial & Utilities": true, "Emergency & Government": true, "Businesses & Other": true}
	if !work[pl.Category] {
		return ""
	}
	switch {
	case indoors && p.Scen:
		return fmt.Sprintf("Inside %s (%s), standing at a fixed spot doing a routine: almost certainly works there (staff, clerk, cashier, attendant, bartender...).", pl.Name, strings.ToLower(pl.Category))
	case indoors:
		return fmt.Sprintf("Inside %s (%s): a customer or someone who works there.", pl.Name, strings.ToLower(pl.Category))
	case p.Scen:
		return fmt.Sprintf("Outside %s (%s), doing a routine on the spot: may work there or nearby.", pl.Name, strings.ToLower(pl.Category))
	}
	return fmt.Sprintf("Near %s (%s).", pl.Name, strings.ToLower(pl.Category))
}

// speechStyleFor: how this NPC talks: the profile's speech style, or before there is a profile a first guess
// from where they are and who they run with, so even the first line isn't textbook English.
func speechStyleFor(n NPC, id string) string {
	return strings.TrimSpace(speechStyleBase(n, id) + " " + voiceManner(n))
}

// voiceManner (1.25): how sex and age shape the delivery, whatever the style: women warm and sweet, men
// sounding their age, nobody hammering one slang word.
func voiceManner(n NPC) string {
	var b []string
	if !n.Male {
		b = append(b, "Delivery: warm and sweet, soft-spoken, kind (unless scared or angry). Sweet is the tone, not pet names: no sweetheart, honey, babe or sweetie as a habit.")
	} else if n.Age >= 35 {
		b = append(b, "Talks like a grown man his age: plain and steady, no teenage slang, never 'bro' in every sentence.")
	} else {
		b = append(b, "Young guy, but a pet word like 'bro' only once in a while, never every sentence.")
	}
	if t := traitsOf(n); t["proper"] >= 40 {
		b = append(b, "Proper: clean language and good manners.")
	} else if t["proper"] <= -40 {
		b = append(b, "Crude: coarse words come easy.")
	}
	return strings.Join(b, " ")
}

func speechStyleBase(n NPC, id string) string {
	if n.Bio != nil && strings.TrimSpace(n.Bio.SpeechStyle) != "" {
		return tameSignatures(strings.TrimSpace(n.Bio.SpeechStyle))
	}
	kc := knowContext(id)
	var hints []string
	if w := wealthOf(n, 0); w == "high" || professionalRe.MatchString(strings.ToLower(n.Occupation)) {
		// (1.22) a professional or someone well off doesn't take on the neighbourhood's street slang
		hints = append(hints, "educated and concise: precise words, full sentences, little slang, swears rarely and pointedly")
		if strings.Contains(kc.place, "little cuba") {
			hints = append(hints, "a light Cuban-American accent, a Spanish word now and then")
		}
		return strings.Join(hints, "; ") + "."
	}
	switch {
	case strings.Contains(kc.place, "little cuba"):
		hints = append(hints, "Cuban-American English, warm and quick, a Spanish word now and then (oye, mira, chico), not every line")
	case strings.Contains(kc.place, "la perle"):
		hints = append(hints, "Haitian or Caribbean English, a kreyòl or patois word slipping in now and then (sak pase, wah gwan)")
	case strings.Contains(kc.place, "ocean beach") || strings.Contains(kc.place, "washington beach") || strings.Contains(kc.place, "vice beach"):
		hints = append(hints, "easygoing beach-town talk, relaxed, a bit tourist-weary")
	case strings.Contains(kc.place, "ambrosia") || strings.Contains(kc.place, "port gellhorn") || strings.Contains(kc.place, "hamlet") || strings.Contains(kc.place, "county"):
		hints = append(hints, "Southern drawl, y'all, ain't, fixin' to, dropped g's")
	case strings.Contains(kc.place, "key"):
		hints = append(hints, "laid-back Keys boat-bum drawl, man, brother, no rush")
	case strings.Contains(kc.place, "rockridge") || strings.Contains(kc.place, "southside") || strings.Contains(kc.place, "salton"):
		hints = append(hints, "street talk, AAVE grammar (ain't, finna, gonna), slang now and then, not in every line")
	case strings.Contains(kc.place, "tequesta") || strings.Contains(kc.place, "bayside") || strings.Contains(kc.place, "decor"):
		hints = append(hints, "polished and trendy: well-spoken, a fashionable word once in a while")
	}
	switch kc.group {
	case "TOURIST", "TOURIST_YOUNG", "TOURIST_MID_OLD":
		hints = append(hints, "an out-of-towner: tourist talk, wide-eyed or entitled, their own hometown accent, not Vice City slang")
	case "REDNECKS", "RURAL":
		hints = append(hints, "Southern/rural drawl: y'all, ain't, fixin' to, dropped g's")
	case "OLD_MONEY":
		hints = append(hints, "old money: clipped, polished vocabulary, quietly superior")
	case "NEW_MONEY", "SNOBBY_FASHIONABLE":
		hints = append(hints, "flashy new-money talk: brands, the right spots, a little showy")
	case "SHABBY_HOMELESS":
		hints = append(hints, "street-worn: rambling or blunt, asks for change, sharp about who's a mark")
	case "TWEAKERS", "JUNKIES":
		hints = append(hints, "wired and jumpy or slurred and drifting, paranoid, mid-sentence topic changes")
	case "BODY_BUILDER":
		hints = append(hints, "gym talk: gains, reps, protein, confident and upbeat")
	case "VICECITY_LOCALS", "CITY_URBAN":
		hints = append(hints, "born-and-raised Vice City street talk")
	case "REL_SERVICE":
		hints = append(hints, "at work: customer-service voice that cracks into their real one fast; knows the prices and the rules here")
	case "REL_BOUNCER", "REL_GUARD":
		hints = append(hints, "door/security talk: short commands, 'move along', 'not tonight', unimpressed")
	case "REL_CONSTRUCTION":
		hints = append(hints, "job-site talk: blunt, crude humour, complaining about the foreman and the heat")
	case "REL_BOATING":
		hints = append(hints, "marina/boat talk: laid-back, salty, weather and fish")
	}
	if strings.Contains(kc.group, "GANG") || kc.group == "DEALER" || kc.group == "CRIMINAL" || kc.group == "REL_PILL_GANG" {
		hints = append(hints, "hard street slang, swearing, short with strangers")
	}
	if n.Police {
		hints = append(hints, "cop talk: clipped, commanding, sir/buddy, procedural with a mean streak")
	}
	if len(hints) == 0 {
		hints = append(hints, "Vice City local: casual and friendly, contractions and dropped g's, swears now and then")
	}
	return strings.Join(hints, "; ") + "."
}

// charRole (2.0.6): character generation (quick bios, traits, schedules, names, bios) all go to the
// CharacterProfileGeneration role; the meta role only when that one has no provider/model set.
func charRole() string {
	if roleUsable("CharacterProfileGeneration") {
		return "CharacterProfileGeneration"
	}
	return "meta"
}

// tameSignatures (2.0.31): a bio's "Signature phrases" are for how someone talks, not what about. A phrase that
// is really a topic ("check my levels", "numbers to watch") became something they said at every meeting; those
// are taken out (a phrase about themselves, their body, health or routine), and at most three stay.
var sigRe = regexp.MustCompile(`(?i)(signature (?:phrases|lines|sayings)\s*(?:include)?\s*:?\s*)([^.]*)(\.?)`)
var sigSplit = regexp.MustCompile(`['’"”]\s*,\s*(?:and\s+)?['‘"“]`)
var sigTopic = regexp.MustCompile(`(?i)\b(my|levels?|sugar|glucose|insulin|meds?|pills?|numbers?|steps?|diet|gym|workout|sore|tired|back|knees?|blood|doctor|watch|thick|health|weight|calories|sleep)\b`)

func tameSignatures(style string) string {
	return sigRe.ReplaceAllStringFunc(style, func(m string) string {
		p := sigRe.FindStringSubmatch(m)
		var keep []string
		body := strings.TrimSpace(p[2])
		body = strings.TrimLeft(body, "'‘\"“")
		body = strings.TrimRight(body, "'’\"”")
		for _, q := range sigSplit.Split(body, -1) {
			q = strings.TrimSpace(q)
			if q == "" || sigTopic.MatchString(q) || len(strings.Fields(q)) > 4 || len(keep) >= 3 {
				continue
			}
			keep = append(keep, "'"+q+"'")
		}
		if len(keep) == 0 {
			return ""
		}
		return p[1] + strings.Join(keep, ", ") + p[3]
	})
}
