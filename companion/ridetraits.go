package main

import (
	"regexp"
	"sort"
	"strings"
)

// What their traits make of a crash or of the way the player drives. A thrill-seeker and a careful one both said the same scared line at 86 mph.

type rideAct struct {
	key   string
	neg   bool
	on    string // small, big, person, speed (scared of it), rush (likes it)
	rider bool   // only for someone being driven
	text  string
}

var rideActs = []rideAct{
	{"reckless_driver", false, "rush", true, "you love it: faster is better, and you say so"},
	{"reckless_driver", true, "speed", true, "you can't stand being driven like this: slow down or let you out"},
	{"thrill_seeker", false, "rush", true, "the rush gets you grinning"},
	{"thrill_seeker", true, "speed", true, "this is exactly the kind of risk you stay away from"},
	{"hot_tempered", false, "speed", true, "you yell at them about it"},
	{"hot_tempered", true, "speed", true, "you don't raise your voice: a dry word is enough"},
	{"patient", true, "rush", true, "at least you'll get there soon"},
	{"trusting", true, "speed", true, "you don't trust them at the wheel"},
	{"humorous", false, "rush", true, "you joke about it"},
	{"humorous", false, "speed", true, "you make a joke of it, scared as you are"},

	{"humorous", false, "small", false, "you laugh it off with a joke"},
	{"reckless_driver", false, "small", false, "a bump like that is nothing to you"},
	{"reckless_driver", true, "small", true, "you tell them to watch where they're going"},
	{"hot_tempered", false, "small", false, "you swear about it"},
	{"hot_tempered", true, "small", false, "it barely gets a shrug out of you"},
	{"judgmental", false, "small", true, "you have an opinion about their driving"},
	{"materialistic", false, "small", false, "you think of the paint and what the car costs"},
	{"perfectionist", false, "small", true, "it bothers you how careless that was"},

	{"thrill_seeker", false, "big", false, "your heart's racing and half of you likes it"},
	{"thrill_seeker", true, "big", false, "you want out of this car"},
	{"reckless_driver", true, "big", true, "you blame the way they drive"},
	{"hot_tempered", false, "big", false, "the fright comes out as anger"},
	{"hot_tempered", true, "big", false, "you pull yourself together fast and stay calm"},
	{"sensitive", false, "big", false, "it gets to you: you need a moment"},
	{"sensitive", true, "big", false, "you shake it off"},
	{"empathetic", false, "big", false, "you ask if everybody's all right before anything else"},
	{"empathetic", true, "big", false, "you think of yourself first"},
	{"materialistic", false, "big", false, "you think of what the car costs"},
	{"humorous", false, "big", false, "a joke is how you get over a fright"},

	{"empathetic", false, "person", false, "you think of the one who was hit: are they alive, do they need help"},
	{"empathetic", true, "person", false, "whoever that was isn't your problem"},
	{"crime_loving", false, "person", false, "you want to be gone before the cops show up"},
	{"crime_loving", true, "person", false, "you can't just drive off from this, and you say it"},
	{"thrill_seeker", true, "person", false, "you want no part of this"},
	{"hot_tempered", false, "person", false, "you yell"},
	{"sensitive", false, "person", false, "you can't get over what you just saw"},
}

var (
	rideHitRe   = regexp.MustCompile(`(?i)\b(?:the (?:car|bike) you're (?:in|on|driving|riding)|your car)\b(?: just)? ?((?:hit|bumped into|crashed hard into|ran over|into) [^.*:(]+)`)
	rideRammed  = regexp.MustCompile(`(?i)another vehicle just ran into the (?:car|bike) you're`)
	rideSpeedRe = regexp.MustCompile(`(?i)driving (way too|really) fast \([^)]*\) with you in the car`)
	rideOwnRe   = regexp.MustCompile(`(?i)you're (?:driving|riding)\b just|\byour car just`)
	rideVerbRe  = regexp.MustCompile(`(?i)^(?:hit|bumped into|crashed hard into|ran over|into) `)
	// what passengersReact tells whoever rides along (worldevents.go): "Jason crashed their vehicle into another vehicle at 30 mph",
	// "Omar smashed the car with Jason in it at 60 mph" (rolled over), "Jason hit a man with their vehicle"
	rideEventRe = regexp.MustCompile(`(?i)^You're riding in .*?\band this just happened: (.+?)\. React to it`)
	rideCrashRe = regexp.MustCompile(`(?i)\b(?:smashed|crashed) (?:(?:their|his|her) vehicle|the car(?: with .+? in it)?)(?: (into .+?))?(?: at \d+ mph)?$`)
	rideOverRe  = regexp.MustCompile(`(?i)\bhit .+ with (?:their|his|her) vehicle$`)
	rideSawRe   = regexp.MustCompile(`(?i)^\(You're with .+? and you just saw it: .+? hit .+ with (?:their|his|her) vehicle\b`) // the same, as a witness (witnessesReact)
	rideTailRe  = regexp.MustCompile(`(?i) (?:hard|at \d+ mph)\s*$`)
)

// carHitNouns: every name a thing has in carhit_props.txt.
func carHitNoun(what string) bool {
	switch what {
	case "another vehicle", "something solid", "some object", "something":
		return true
	}
	for _, p := range carHitProps() {
		if p.noun == what {
			return true
		}
	}
	return false
}

var saysToYouRe = regexp.MustCompile(`(?:says|whispers) to you: "`)

// saysToYou: they're answering a line of the player's.
func saysToYou(trigger string) bool { return saysToYouRe.MatchString(trigger) }

// rideHappened: what just happened to them in a vehicle ("small", "big", "person", "speed", "rush", "" = nothing), and whether the
// player or somebody else had the wheel.
func rideHappened(trigger string) (kind string, driven bool) {
	if saysToYou(trigger) {
		return "", false
	}
	driven = !rideOwnRe.MatchString(trigger)
	if m := rideSpeedRe.FindStringSubmatch(trigger); m != nil {
		return map[string]string{"way too": "speed", "really": "rush"}[strings.ToLower(m[1])], true
	}
	if rideRammed.MatchString(trigger) {
		return "big", false // not the driver's doing
	}
	if rideSawRe.MatchString(trigger) {
		return "person", true
	}
	if e := rideEventRe.FindStringSubmatch(trigger); e != nil {
		if rideOverRe.MatchString(e[1]) {
			return "person", true
		}
		c := rideCrashRe.FindStringSubmatch(e[1])
		if c == nil {
			return "", false
		}
		if what := rideVerbRe.ReplaceAllString(c[1], ""); what != "" && !carHitNoun(what) {
			return "person", true
		}
		return "big", true
	}
	m := rideHitRe.FindStringSubmatch(trigger)
	if m == nil {
		return "", false
	}
	what := rideTailRe.ReplaceAllString(rideVerbRe.ReplaceAllString(strings.TrimSpace(m[1]), ""), "")
	switch {
	case !carHitNoun(what):
		return "person", driven
	case strings.Contains(trigger, "You're jolted"):
		return "small", driven
	}
	return "big", driven
}

// rideDriver: who has the wheel of the player's car, for whoever rides in it: over 85 mph it was "Jason is driving way too fast" with
// somebody else at the wheel, who was told so too.
func rideDriver(s *Snapshot) string {
	if s.Player.Drv {
		return playerName()
	}
	for _, q := range s.Peds {
		if q.Inpv && q.Drv && !q.Dead {
			return npcName(q.ID)
		}
	}
	return "the driver"
}

// likesSpeed: over 85 mph everybody was "scared", whoever they were, and told to say what scared them. Whoever likes it is excited.
func likesSpeed(n NPC, speed float64) bool {
	t := traitsOf(n)
	v := 0.5*float64(t["reckless_driver"]) + 0.5*float64(t["thrill_seeker"]) + 0.15*float64(t["adventurous"])
	return n.Key != "" && (v >= 45 || v >= 20 && speed < 50) // 112 mph is too much for most of those too
}

// traitRideNote: the last thing in their prompt after a crash, a bump or a wild ride: how somebody like them takes it.
func traitRideNote(n NPC, trigger string) string {
	kind, driven := rideHappened(trigger)
	if kind == "" || n.Key == "" {
		return ""
	}
	t := traitsOf(n)
	type hit struct {
		v    int
		text string
	}
	var l []hit
	for _, a := range rideActs {
		v := t[a.key]
		if a.neg {
			v = -v
		}
		if a.on == kind && v >= 20 && (driven || !a.rider) {
			l = append(l, hit{v, a.text})
		}
	}
	if len(l) == 0 {
		return ""
	}
	sort.SliceStable(l, func(i, j int) bool { return l[i].v > l[j].v })
	most := 3
	if kind == "small" {
		most = 2
	}
	if len(l) > most {
		l = l[:most]
	}
	out := "## How somebody like you takes this (your traits, strongest first)"
	for _, h := range l {
		out += "\n- " + h.text + "."
	}
	switch kind {
	case "small":
		out += "\nIt was a small bump, no more than that."
	case "rush":
		out += "\nYou're not scared."
	default:
		out += "\nThat goes before the fear anybody would feel: let it decide what you say."
	}
	return out + " Show it, never explain it or name a trait."
}
