package main

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// (2.1.60) What your businesses make. Each day (when the game's day changes):
//   - employed and partners make money: what they make a day (set when hired; worked out from the pay when left
//     blank) times their training (+25% a level, up to level 5);
//   - sworn staff (butlers, maids, janitors) make nothing;
//   - now and then a bad day at a place costs part of it, with a reason written to fit the place and an entry in
//     the work log of the people it happened to (not everyone, not every day);
//   - partners get their cut (%) of what they made, onto their balance;
//   - the rest stays with the manager of the place (the ledger), until you go to them and collect it
//     (CollectEarnings: a form, then it goes into your bank).
// TrainEmployee: training costs $500 times their level and raises what they make.

type Ledger struct {
	Place   string        `json:"place"`
	Balance int           `json:"balance"`
	Entries []LedgerEntry `json:"entries"`
}

type LedgerEntry struct {
	Day    string `json:"day"`
	Kind   string `json:"kind"` // made | loss | cut | collected
	Amount int    `json:"amount"`
	Note   string `json:"note"`
}

type WorkEntry struct {
	Day   string `json:"day"`
	Key   string `json:"key"`
	Name  string `json:"name"`
	Place string `json:"place"`
	Text  string `json:"text"`
	Loss  int    `json:"loss"`
}

func termsLabel(t string) string {
	switch t {
	case "partner":
		return "Partnership"
	case "sworn":
		return "Sworn"
	}
	return "Employed"
}

func termsKey(label string) string {
	switch strings.ToLower(label) {
	case "partnership", "partner":
		return "partner"
	case "sworn":
		return "sworn"
	}
	return "employed"
}

// makesADay: what they make a day now (0 for sworn).
// makesADay: what they bring in on an average day (each real day varies: businessDay).
func (e Employee) makesADay() int {
	if e.Terms == "sworn" {
		return 0
	}
	// (2.1.63) never set by hand: worked out from the terms and the pay (an old hand-set figure is ignored)
	base := int(math.Round(float64(e.Pay) * 1.2)) // (2.1.64) 1.2 times their pay (was twice, at least $150)
	if e.Terms == "partner" {
		base = 400
	}
	lv := e.Level
	if lv < 1 {
		lv = 1
	}
	return int(float64(base) * (1 + 0.25*float64(lv-1)))
}

func ledgerLocked(place string) *Ledger {
	k := strings.ToLower(place)
	l := staff.Ledgers[k]
	if l == nil {
		l = &Ledger{Place: place}
		staff.Ledgers[k] = l
	}
	return l
}

func (l *Ledger) add(day, kind string, amt int, note string) {
	l.Entries = append(l.Entries, LedgerEntry{day, kind, amt, note})
	if len(l.Entries) > 300 {
		l.Entries = l.Entries[len(l.Entries)-300:]
	}
}

// placeManager: the manager of a place (the one marked; else the first hired there).
func placeManager(place string) (Employee, bool) {
	var first *Employee
	for _, e := range activeEmployees() {
		if !strings.EqualFold(e.WorkName, place) {
			continue
		}
		if e.Manager {
			return e, true
		}
		if first == nil || e.HiredAt.Before(first.HiredAt) {
			c := e
			first = &c
		}
	}
	if first == nil {
		return Employee{}, false
	}
	return *first, true
}

// setManager: they manage their place; nobody else there does.
func setManagerLocked(key string) {
	e := staff.Employees[key]
	if e == nil {
		return
	}
	for _, x := range staff.Employees {
		if strings.EqualFold(x.WorkName, e.WorkName) {
			x.Manager = x.Key == key
		}
	}
}

// businessDay: the day's earnings at every place (called once per game day, after the wages). (2.1.61) What each
// person brings in varies from day to day (60% to 140% of what they make on an average day); a bad day's loss comes
// out of what the manager is holding, sized by how bad it was.
func businessDay(day string) {
	byPlace := map[string][]Employee{}
	for _, e := range activeEmployees() {
		if e.makesADay() > 0 {
			byPlace[e.WorkName] = append(byPlace[e.WorkName], e)
		}
	}
	for place, es := range byPlace {
		made := 0
		got := map[string]int{}
		for _, e := range es {
			v := int(float64(e.makesADay()) * (0.6 + 0.4*(rand.Float64()+rand.Float64())))
			got[e.Key] = v
			made += v
		}
		if made <= 0 {
			continue
		}
		var cuts []struct {
			key string
			amt int
		}
		staffMu.Lock()
		l := ledgerLocked(place)
		l.add(day, "made", made, fmt.Sprintf("%d working", len(es)))
		net := made
		for _, e := range es {
			if e.Terms == "partner" && e.Cut > 0 {
				c := got[e.Key] * e.Cut / 100
				if c > 0 {
					net -= c
					l.add(day, "cut", -c, e.Name+"'s "+strconv.Itoa(e.Cut)+"% (partner)")
					cuts = append(cuts, struct {
						key string
						amt int
					}{e.Key, c})
				}
			}
		}
		l.Balance += net
		holding := l.Balance
		saveStaffLocked()
		staffMu.Unlock()
		for _, c := range cuts {
			amt := c.amt
			withNPC(c.key, func(x *NPC) { x.Bucked += amt })
			addMemory(c.key, fmt.Sprintf("Your partner's cut for the day came in: $%d.", amt))
		}
		docWrite("staff", fmt.Sprintf("%s %s: made $%d, kept $%d, holding $%d", day, place, made, net, holding))
		// a bad day now and then, out of the holdings
		if rand.Float64() >= 0.18 || holding <= 0 {
			continue
		}
		n := 1 + rand.Intn(2)
		var hit []Employee
		for i, j := range rand.Perm(len(es)) {
			if i >= n {
				break
			}
			hit = append(hit, es[j])
		}
		reason, sev := badDayReason(place, es, hit, holding)
		lo, hi := badDayShare(sev)
		loss := int(float64(holding) * (lo + rand.Float64()*(hi-lo)))
		if loss <= 0 {
			continue
		}
		staffMu.Lock()
		l = ledgerLocked(place)
		if loss > l.Balance {
			loss = l.Balance
		}
		l.Balance -= loss
		l.add(day, "loss", -loss, sevWord(sev)+": "+reason)
		for _, h := range hit {
			staff.WorkLog = append(staff.WorkLog, WorkEntry{Day: day, Key: h.Key, Name: h.Name, Place: place, Text: sevWord(sev) + ": " + reason, Loss: loss / len(hit)})
		}
		if len(staff.WorkLog) > 400 {
			staff.WorkLog = staff.WorkLog[len(staff.WorkLog)-400:]
		}
		left := l.Balance
		saveStaffLocked()
		staffMu.Unlock()
		// (2.2.11) everyone who works there knows, as it happens (the ones it hit, the rest of the staff, and the
		// manager, who answers for the takings)
		hitK := map[string]bool{}
		for _, h := range hit {
			hitK[h.Key] = true
			addMemory(h.Key, fmt.Sprintf("A bad day at work at %s (%s): %s It cost $%d of the takings.", place, strings.ToLower(sevWord(sev)), reason, loss))
		}
		mgr, hasMgr := placeManager(place)
		for _, e := range activeEmployees() {
			if !strings.EqualFold(e.WorkName, place) || hitK[e.Key] {
				continue
			}
			if hasMgr && e.Key == mgr.Key {
				addMemory(e.Key, fmt.Sprintf("As manager of %s: we took a loss today (%s): %s $%d gone from the takings; $%d left. %s will want to know what you're doing about it.", place, strings.ToLower(sevWord(sev)), reason, loss, left, playerName()))
				continue
			}
			addMemory(e.Key, fmt.Sprintf("At work at %s we lost $%d today (%s): %s", place, loss, strings.ToLower(sevWord(sev)), reason))
		}
		noticeInfo("", place, fmt.Sprintf("%s: $%d lost from the takings (%s). $%d left with the manager.", sevWord(sev), loss, truncate(reason, 90), left))
		docWrite("staff", fmt.Sprintf("%s %s: bad day (%s) cost $%d: %s", day, place, sevWord(sev), loss, reason))
	}
}

// badDayShare: how much of the holdings a bad day takes, by how bad it was (1 minor .. 4 a disaster).
func badDayShare(sev int) (float64, float64) {
	switch sev {
	case 1:
		return 0.03, 0.10
	case 3:
		return 0.25, 0.45
	case 4:
		return 0.45, 0.75
	}
	return 0.10, 0.25
}

func sevWord(sev int) string {
	switch sev {
	case 1:
		return "Minor setback"
	case 3:
		return "Serious trouble"
	case 4:
		return "Disaster"
	}
	return "Bad day"
}

// badDayReason: why money was lost and how bad it was (1 minor .. 4 a disaster), written to fit the place and the
// people it happened to.
func badDayReason(place string, es, hit []Employee, holding int) (string, int) {
	var roles, who []string
	for _, e := range es {
		roles = append(roles, e.Role+" ("+e.Desc+")")
	}
	for _, h := range hit {
		who = append(who, h.Name+" the "+h.Role)
	}
	prompt := fmt.Sprintf(`A business in Vice City (GTA VI): %s. The staff: %s. The manager is holding $%d in takings. Today something went wrong there that cost money, and it involved %s. Pick what happened, specific and believable for this kind of place and these people (a supplier shorted them, a fight scared customers off, a cop shakedown, equipment broke, someone skimmed, a robbery, bad weather, a rival undercut them...), and how bad it was: 1 a minor setback, 2 a bad day, 3 serious trouble, 4 a disaster. Mostly 1 or 2; 3 and 4 are rare and need a reason that big. One plain sentence, no quotes. Answer only JSON: {"reason":"...","severity":1}`,
		place, strings.Join(roles, "; "), holding, strings.Join(who, " and "))
	out, err := chat(intelRole(), withLang([]Msg{{Role: "user", Content: prompt}}), "IntelEngine")
	if err == nil {
		var r struct {
			Reason   string `json:"reason"`
			Severity int    `json:"severity"`
		}
		if json.Unmarshal([]byte(looseJSON(out)), &r) == nil && strings.TrimSpace(r.Reason) != "" {
			if r.Severity < 1 || r.Severity > 4 {
				r.Severity = 2
			}
			return strings.TrimSpace(r.Reason), r.Severity
		}
	}
	fallback := []struct {
		t string
		s int
	}{{"a delivery came up short and had to be paid for anyway.", 1}, {"a fight out front scared the customers off for the night.", 2}, {"equipment broke down and the place lost half the day.", 2}, {"someone's register came up short at closing.", 1}, {"the place got robbed after closing.", 3}}
	f := fallback[rand.Intn(len(fallback))]
	return who[0] + ": " + f.t, f.s
}

// giveToPlayer: money into the player's bank (PAYIN); the same answers as takeFromPlayer.
var giveToPlayer = func(amount int) int {
	for !gameActive() {
		if !isConnected() {
			return payFailed
		}
		time.Sleep(200 * time.Millisecond)
	}
	req, ch := newReq()
	noteOwnMoney() // (2.2.9)
	sendCmd("PAYIN", req, strconv.Itoa(amount))
	return awaitPay(ch, 30*time.Second, 200*time.Millisecond, gameActive, func() bool {
		worldMu.RLock()
		defer worldMu.RUnlock()
		return connected
	})
}

func collectForm(n NPC) {
	e, ok := employeeOf(n.ID)
	if !ok {
		return
	}
	staffMu.Lock()
	bal := ledgerLocked(e.WorkName).Balance
	staffMu.Unlock()
	f := &formDef{
		Title: "Collect from " + e.WorkName,
		Fields: []formField{
			{Key: "info", Label: "Kept by", Kind: "info", Value: e.Name + " (manager)"},
			{Key: "bal", Label: "Takings", Kind: "info", Value: fmt.Sprintf("$%d", bal)},
		},
		OnDone: func(btn int, _ *formDef) {
			if btn == 2 {
				return
			}
			if btn == 1 {
				addMemory(e.Key, playerName()+" came for the takings, then left them with you for now.")
				return
			}
			staffMu.Lock()
			l := ledgerLocked(e.WorkName)
			amt := l.Balance
			staffMu.Unlock()
			if amt <= 0 {
				noticeInfo("", e.WorkName, "Nothing to collect.")
				return
			}
			r := giveToPlayer(amt)
			if r != payDone && r != payLedger {
				noticeInfo("", e.WorkName, fmt.Sprintf("The $%d couldn't be put in your bank: it stays with %s.", amt, e.Name))
				return
			}
			day := ""
			if s := currentWorld(); s != nil {
				day = fmt.Sprintf("%04d-%02d-%02d", s.Clock.Yr, s.Clock.Mon, s.Clock.Day)
			}
			staffMu.Lock()
			l = ledgerLocked(e.WorkName)
			l.Balance -= amt
			l.add(day, "collected", -amt, "collected by "+playerName()+" from "+e.Name)
			saveStaffLocked()
			staffMu.Unlock()
			addMemory(e.Key, fmt.Sprintf("You handed %s the takings from %s: $%d.", playerName(), e.WorkName, amt))
			where := "into your bank"
			if r == payLedger {
				where = "(ViceNet's ledger: this game build's money can't be changed)"
			}
			noticeInfo("", e.WorkName, fmt.Sprintf("$%d collected from %s %s.", amt, e.Name, where))
		},
	}
	openForm(f)
}

func trainForm(n NPC) {
	e, ok := employeeOf(n.ID)
	if !ok {
		return
	}
	lv := e.Level
	if lv < 1 {
		lv = 1
	}
	if lv >= 5 {
		noticeInfo("", "Training", e.Name+" is fully trained already (level 5).")
		return
	}
	cost := 500 * lv
	nxt := e
	nxt.Level = lv + 1
	f := &formDef{
		Title: "Train " + e.Name,
		Fields: []formField{
			{Key: "info", Label: "Now", Kind: "info", Value: fmt.Sprintf("level %d, makes $%d a day", lv, e.makesADay())},
			{Key: "after", Label: "After", Kind: "info", Value: fmt.Sprintf("level %d, makes $%d a day", lv+1, nxt.makesADay())},
			{Key: "cost", Label: "Cost", Kind: "info", Value: fmt.Sprintf("$%d (from your money)", cost)},
		},
		OnDone: func(btn int, _ *formDef) {
			if btn != 0 {
				return
			}
			r := takeFromPlayer(cost)
			if r != payDone && r != payLedger {
				why := "the payment didn't go through"
				if r == payShort {
					why = "you don't have that much"
				}
				noticeInfo("", "Training", "Not trained: "+why+".")
				return
			}
			staffMu.Lock()
			if x := staff.Employees[e.Key]; x != nil {
				x.Level = lv + 1
				saveStaffLocked()
			}
			staffMu.Unlock()
			addMemory(e.Key, fmt.Sprintf("%s paid for your training: you're better at your job as %s now (level %d).", playerName(), e.Role, lv+1))
			noticeInfo("", "Training", fmt.Sprintf("%s is level %d: makes $%d a day now.", e.Name, lv+1, nxt.makesADay()))
		},
	}
	openForm(f)
}

func ledgerRows() []Ledger {
	staffMu.Lock()
	defer staffMu.Unlock()
	var out []Ledger
	for _, l := range staff.Ledgers {
		c := *l
		c.Entries = append([]LedgerEntry(nil), l.Entries...)
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Place < out[j].Place })
	return out
}

func workLogRows() []WorkEntry {
	staffMu.Lock()
	defer staffMu.Unlock()
	out := append([]WorkEntry(nil), staff.WorkLog...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Day > out[j].Day })
	return out
}

func init() {
	actionDefs = append(actionDefs,
		&ActionDef{Name: "CollectEarnings", Category: "Work", DefaultOn: true,
			Description: "As the manager of one of the player's places: the player asks you for the takings (\"what've we made?\", \"hand over the money\"). A form opens for them to take it.",
			Effect:      "the player gets the form to collect what you're keeping from the place; it goes into their bank", When: "you manage one of the player's places and are keeping money for it (2.1.60)",
			eligible: func(p Ped, n NPC, s *Snapshot) bool {
				e, ok := employeeOf(n.ID)
				if !ok {
					return false
				}
				m, ok := placeManager(e.WorkName)
				if !ok || m.Key != e.Key {
					return false
				}
				staffMu.Lock()
				defer staffMu.Unlock()
				l := staff.Ledgers[strings.ToLower(e.WorkName)]
				return l != nil && l.Balance > 0
			},
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				go collectForm(n)
				return "the form to collect the takings is open"
			}},
		&ActionDef{Name: "TrainEmployee", Category: "Work", DefaultOn: true,
			Description: "The player puts you through training to get better at your job (\"I'm sending you to get trained\", \"let's level you up\").",
			Effect:      "the player gets the training form ($500 times your level; you make more after)", When: "you work for the player, not as sworn staff, below level 5 (2.1.60)",
			eligible: func(p Ped, n NPC, s *Snapshot) bool {
				e, ok := employeeOf(n.ID)
				return ok && e.Terms != "sworn" && e.Level < 5
			},
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				go trainForm(n)
				return "the training form is open"
			}},
	)
}

// staffTag: an active employee's role and whether they manage their place (for the phone's contact rows).
func staffTag(key string) (string, bool) {
	e, ok := employeeOf(key)
	if !ok {
		return "", false
	}
	m, ok := placeManager(e.WorkName)
	return e.Role, ok && m.Key == e.Key
}

// isJobOffer: the player's line offers them a job.
var jobOfferRe = regexp.MustCompile(`(?i)\b(hire you|hiring you|i'?m hiring|want to hire|wanna hire|gonna hire|employ you|come work (for|with) me|work for me|work with me|work at my|job for you|got a job|have a job|want a job|need a job\?|a job offer|offer(ing)? you a (job|position|gig|spot)|on my payroll|join my (crew|team|staff|business|company|operation)|be my (employee|bodyguard|driver|manager|assistant|maid|butler|bartender|bouncer|dealer|partner)|work for my|put you to work|position for you|gig for you)\b`)

func isJobOffer(line string) bool { return jobOfferRe.MatchString(line) }

var (
	hireOfferMu sync.Mutex
	hireOfferAt = map[string]time.Time{}
)

func hireOfferNew(key string) bool {
	hireOfferMu.Lock()
	defer hireOfferMu.Unlock()
	if time.Since(hireOfferAt[key]) < 3*time.Minute {
		return false
	}
	hireOfferAt[key] = time.Now()
	return true
}
