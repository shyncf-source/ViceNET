package main

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// (2.1.60) Employees. You hire people (HireNPC, anyone you're talking to, plus others nearby), with a role, a
// description, a daily wage, hours (or all day), a gun held or not, an outfit and a workplace, through a form in the
// text box's look (form.go). Then:
//   - payroll: when the game's day changes, the day's wages come out of your money (BuckMe) and go onto each
//     employee's balance in ViceNet; a notice says how much. The dead come off the payroll.
//   - on your side, like companions (ViceNet.asi's STAFF): your shots don't hurt them, theirs don't hurt you, they
//     join a fight you're in near them, and at work they keep to their workplace (the game's wander-in-area).
//   - in the world: during their hours, when you're near their workplace and they aren't around, they're brought
//     there; after hours they head home. Made a companion, the companion code runs them; let go, they go back to
//     work or home by their hours.
//   - FireNPC, UpdateNPCRole, GiveRaise: each with its own form. SetRoleOutfit / FixRoleOutfit: the role's outfit.
//   - their contact is shared with you (and they become persistent) when they're hired.
//   - they know their job; your companions know your staff; the SeverActions plugin page lists everyone.
// Outfits: GTA VI dresses a person from an outfit key that belongs to their body model; nothing known swaps clothes
// between different models. So a role outfit (or "like that person") goes on employees of the SAME model as the one
// wearing it (the person is swapped for a copy of themselves in it, as ChangeOutfit does); others keep their own.

type Employee struct {
	Key       string    `json:"key"`
	Name      string    `json:"name"`
	Role      string    `json:"role"`
	Desc      string    `json:"desc"`
	Pay       int       `json:"pay"`
	Start     float64   `json:"start"`
	End       float64   `json:"end"`
	AllDay    bool      `json:"all_day"`
	Armed     bool      `json:"armed"`
	Outfit    string    `json:"outfit"`                // none | role | like:<npc key> | custom (2.2.6: Pieces, their own uniform)
	Pieces    []string  `json:"pieces,omitempty"`      // (2.2.6) a custom uniform (a manager's, say), as clothing pieces
	PiecesM   bool      `json:"pieces_male,omitempty"` // whose sex those pieces were read from
	WorkName  string    `json:"work_name"`
	WorkX     float64   `json:"work_x"`
	WorkY     float64   `json:"work_y"`
	WorkZ     float64   `json:"work_z"`
	HiredAt   time.Time `json:"hired_at"`
	Status    string    `json:"status"` // active | fired | dead
	PaidTotal int       `json:"paid_total"`
	LastPaid  string    `json:"last_paid,omitempty"`
	// (2.1.60) terms: employed (the daily pay; they make money), partner (a cut of what they make, no daily pay),
	// sworn (the daily pay; they make nothing: butlers, maids, janitors)
	Terms   string `json:"terms"`
	Cut     int    `json:"cut,omitempty"`    // partner: their % of what they make
	Output  int    `json:"output,omitempty"` // what they make a day at level 1 (0: worked out from the pay)
	Level   int    `json:"level,omitempty"`  // training: 1..5
	Manager bool   `json:"manager,omitempty"`
	// (2.2.10) what the player tells the manager to do (shown when Manager is on): context for them alone
	ManagerNotes string `json:"manager_notes,omitempty"`
	// what they were before (put back when they're let go)
	PrevJob      string `json:"prev_job,omitempty"`
	PrevOutfit   string `json:"prev_outfit,omitempty"`
	PrevOutfitMK string `json:"prev_outfit_mk,omitempty"`
	HomeByJob    bool   `json:"home_by_job,omitempty"`
	EndedAt      string `json:"ended_at,omitempty"`
}

type StaffRole struct {
	Name       string `json:"name"`
	Desc       string `json:"desc"`
	OutfitKey  string `json:"outfit_key,omitempty"`
	OutfitMK   string `json:"outfit_mk,omitempty"`
	OutfitFrom string `json:"outfit_from,omitempty"`
	// (2.1.91) the uniform as clothing pieces (the game's items, as the Outfit tab uses them), and whether they
	// came off a man: put on anyone of the role, any build; a piece made for the other sex becomes the closest
	// one that fits them (CopyOutfit's matching)
	Pieces     []string `json:"pieces,omitempty"`
	PiecesMale bool     `json:"pieces_male,omitempty"`
	// (2.2.38) a men's and a women's uniform, each set from someone of that sex wearing it; a role with only one
	// gives the closest pieces that fit to the other sex (as before)
	MalePieces   []string `json:"male_pieces,omitempty"`
	FemalePieces []string `json:"female_pieces,omitempty"`
	// (2.2.11) customers come up to anyone in this role at work while the player is around (customers.go)
	CustomerFacing bool `json:"customer_facing,omitempty"`
}

type staffStore struct {
	Employees  map[string]*Employee  `json:"employees"`
	Roles      map[string]*StaffRole `json:"roles"`
	BizDay     string                `json:"biz_day,omitempty"`    // (2.1.64) the game day the daily business visit was rolled for (kept across restarts)
	BizRolled  time.Time             `json:"biz_rolled,omitempty"` // (2.2.4) when (real time) that roll was made
	LastPayDay string                `json:"last_pay_day"`
	Ledgers    map[string]*Ledger    `json:"ledgers"`               // (2.1.60) place (lower case) -> what its manager keeps
	WorkLog    []WorkEntry           `json:"work_log"`              // (2.1.60) what happened at work (the bad days)
	BizHistory []BizVisit            `json:"biz_history,omitempty"` // (2.1.93) the business visits so far (newest last)
	PlaceInfo  map[string]string     `json:"place_info,omitempty"`  // (2.2.11) place (lower case) -> what the player wrote about it
	// (2.2.38) where each place written about is (its stable identity): the text still applies when the place is
	// named differently (a workplace renamed, "La Casita" vs "La Casita, Little Havana")
	PlaceInfoAt map[string][2]float64 `json:"place_info_at,omitempty"`
}

var (
	staffMu sync.Mutex
	staff   = staffStore{Employees: map[string]*Employee{}, Roles: map[string]*StaffRole{}, Ledgers: map[string]*Ledger{}}
	staffOK bool
)

func staffPath() string { return filepath.Join(chainDir(), "employees.json") }

func loadStaff() {
	staffMu.Lock()
	defer staffMu.Unlock()
	if staffOK {
		return
	}
	staffOK = true
	if b, err := os.ReadFile(staffPath()); err == nil {
		var st staffStore
		if json.Unmarshal(b, &st) == nil {
			if st.Employees == nil {
				st.Employees = map[string]*Employee{}
			}
			if st.Roles == nil {
				st.Roles = map[string]*StaffRole{}
			}
			if st.Ledgers == nil {
				st.Ledgers = map[string]*Ledger{}
			}
			staff = st
		}
	}
	// (2.1.64) preset roles, there from the start (Left/Right on the Role field): never overwrites one you edited
	for _, r := range presetRoles {
		if _, ok := staff.Roles[strings.ToLower(r.Name)]; !ok {
			c := r
			staff.Roles[strings.ToLower(r.Name)] = &c
		}
	}
}

// presetRoles (2.1.64). A Guard gets a pistol when hired if they have no gun of their own.
var presetRoles = []StaffRole{
	{Name: "Guard", Desc: "Keeps the place safe: watches the door, checks who comes and goes, steps in when there's trouble and protects the staff, the takings and the boss"},
}

func saveStaffLocked() {
	b, err := json.MarshalIndent(staff, "", " ")
	if err != nil {
		return
	}
	tmp := staffPath() + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, staffPath())
	}
}

func saveStaff() {
	staffMu.Lock()
	saveStaffLocked()
	staffMu.Unlock()
}

// employeeOf: the active employee record for an NPC (id or key).
func employeeOf(id string) (Employee, bool) {
	loadStaff()
	k := npcKeyFor(id)
	if k == "" {
		k = id
	}
	staffMu.Lock()
	defer staffMu.Unlock()
	e, ok := staff.Employees[k]
	if !ok || e.Status != "active" {
		return Employee{}, false
	}
	return *e, true
}

func isEmployee(id string) bool { _, ok := employeeOf(id); return ok }

func activeEmployees() []Employee {
	loadStaff()
	staffMu.Lock()
	defer staffMu.Unlock()
	var out []Employee
	for _, e := range staff.Employees {
		if e.Status == "active" {
			out = append(out, *e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func roleNames() []string {
	loadStaff()
	staffMu.Lock()
	defer staffMu.Unlock()
	var out []string
	for _, r := range staff.Roles {
		out = append(out, r.Name)
	}
	sort.Strings(out)
	return out
}

func staffRoleOf(name string) (StaffRole, bool) {
	staffMu.Lock()
	defer staffMu.Unlock()
	r, ok := staff.Roles[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return StaffRole{}, false
	}
	return *r, true
}

// ---------------------------------------------------------------- times

// parseClock: "9", "9:30", "21:00", "9am", "9:30 pm" -> hours (9.5); ok false when it isn't a time.
func parseClock(s string) (float64, bool) {
	s = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), " ", ""))
	if s == "" {
		return 0, false
	}
	pm, am := strings.HasSuffix(s, "pm"), strings.HasSuffix(s, "am")
	s = strings.TrimSuffix(strings.TrimSuffix(s, "pm"), "am")
	h, m := 0, 0
	parts := strings.SplitN(s, ":", 2)
	var err error
	if h, err = strconv.Atoi(parts[0]); err != nil {
		return 0, false
	}
	if len(parts) == 2 {
		if m, err = strconv.Atoi(parts[1]); err != nil || m < 0 || m > 59 {
			return 0, false
		}
	}
	if pm && h < 12 {
		h += 12
	}
	if am && h == 12 {
		h = 0
	}
	if h < 0 || h > 24 {
		return 0, false
	}
	return float64(h) + float64(m)/60, true
}

func staffClock(h float64) string {
	hh := int(h) % 24
	mm := int(math.Round((h - math.Floor(h)) * 60))
	if mm == 60 {
		hh, mm = (hh+1)%24, 0
	}
	return fmt.Sprintf("%d:%02d", hh, mm)
}

func (e Employee) hours() string {
	if e.AllDay {
		return "all day, every day"
	}
	return staffClock(e.Start) + " to " + staffClock(e.End)
}

// onDuty: their hours include the game's time now.
func (e Employee) onDuty(s *Snapshot) bool {
	if e.AllDay {
		return true
	}
	if s == nil {
		return false
	}
	t := float64(s.Clock.H) + float64(s.Clock.M)/60
	if e.Start <= e.End {
		return t >= e.Start && t < e.End
	}
	return t >= e.Start || t < e.End // overnight
}

// ---------------------------------------------------------------- places

// workplaces: where employees are already stationed, with how many are there.
func workplaces() []struct {
	Name    string
	X, Y, Z float64
	N       int
} {
	m := map[string]*struct {
		Name    string
		X, Y, Z float64
		N       int
	}{}
	for _, e := range activeEmployees() {
		k := strings.ToLower(e.WorkName)
		if m[k] == nil {
			m[k] = &struct {
				Name    string
				X, Y, Z float64
				N       int
			}{e.WorkName, e.WorkX, e.WorkY, e.WorkZ, 0}
		}
		m[k].N++
	}
	var out []struct {
		Name    string
		X, Y, Z float64
		N       int
	}
	for _, v := range m {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].N > out[j].N })
	return out
}

const placeHere = "Here (where you are)"

// placeOptions: Here, the workplaces in use (with how many are stationed), then places matching the search.
func placeOptions(q string) []string {
	out := []string{placeHere}
	for _, w := range workplaces() {
		out = append(out, fmt.Sprintf("%s (%d stationed)", w.Name, w.N))
	}
	q = strings.ToLower(strings.TrimSpace(q))
	if q != "" {
		n := 0
		for _, p := range places {
			if strings.Contains(strings.ToLower(p.Name), q) || strings.Contains(strings.ToLower(p.District), q) {
				lbl := p.Name
				if p.District != "" {
					lbl += ", " + p.District
				}
				out = append(out, lbl)
				if n++; n >= 12 {
					break
				}
			}
		}
		// the search's matches first
		if len(out) > 1 {
			var match, rest []string
			for _, o := range out {
				if strings.Contains(strings.ToLower(o), q) {
					match = append(match, o)
				} else {
					rest = append(rest, o)
				}
			}
			out = append(match, rest...)
		}
	}
	return out
}

// resolveWork: a place option back to a name and coordinates.
func resolveWork(opt string) (string, float64, float64, float64, bool) {
	if opt == "" || opt == placeHere {
		x, y, z, label, ok := hereSpot()
		return label, x, y, z, ok
	}
	for _, w := range workplaces() {
		if strings.HasPrefix(opt, w.Name+" (") {
			return w.Name, w.X, w.Y, w.Z, true
		}
	}
	name := opt
	if i := strings.Index(opt, ", "); i >= 0 {
		name = opt[:i]
	}
	for _, p := range places {
		if strings.EqualFold(p.Name, name) {
			return opt, p.X, p.Y, p.Z, true
		}
	}
	if pl, ok := resolvePlace(opt, ""); ok {
		return pl.Name, pl.X, pl.Y, pl.Z, true
	}
	return "", 0, 0, 0, false
}

// nearbyPeopleOpts: the people within 15 m who could be hired: "id|Name".
func nearbyPeopleOpts() []string {
	s := currentWorld()
	if s == nil {
		return nil
	}
	type pd struct {
		e string
		d float64
	}
	var l []pd
	for _, p := range s.Peds {
		if !p.Human || p.Dead || p.Grp == 0xA49E591C || pedProtected(p.ID) {
			continue
		}
		d := s.distToPlayer(p)
		if d > 15 {
			continue
		}
		name := npcName(p.ID)
		if name == "someone" || name == "" {
			name = pedLabel(p)
		}
		l = append(l, pd{p.ID + "|" + name, d})
	}
	sort.Slice(l, func(i, j int) bool { return l[i].d < l[j].d })
	var out []string
	for _, x := range l {
		out = append(out, x.e)
		if len(out) >= 8 {
			break
		}
	}
	return out
}

// ---------------------------------------------------------------- the forms

func hireForm(subject NPC, role, desc string, pay int) {
	loadStaff()
	who := ""
	if subject.ID != "" {
		who = subject.ID + "|" + subject.Name
	}
	payTxt := ""
	if pay > 0 {
		payTxt = strconv.Itoa(pay)
	}
	outfits := []string{"None", "Role outfit"}
	for _, p := range nearbyPeopleOpts() {
		outfits = append(outfits, "Like "+personName(p))
	}
	f := &formDef{
		Title: "Hire",
		Fields: []formField{
			{Key: "who", Label: "Who", Kind: "people", Value: who},
			{Key: "role", Label: "Role", Kind: "text", Value: role, Options: roleNames()},
			{Key: "desc", Label: "Description", Kind: "text", Value: desc},
			{Key: "terms", Label: "Terms", Kind: "choice", Value: "Employed", Options: []string{"Employed", "Partnership", "Sworn"}},
			{Key: "pay", Label: "Pay ($ a day)", Kind: "number", Value: payTxt, When: notPartner},
			{Key: "cut", Label: "Worker's cut (%)", Kind: "number", Max: 100, Help: "of what they make, theirs to keep (up to 100)", When: isPartnerForm},
			{Key: "manager", Label: "Manager of the place?", Kind: "toggle", Value: "no"},
			{Key: "mnotes", Label: "Manager notes", Kind: "text", Help: "what you want them to do as manager (only they get it)", When: isManagerForm},
			{Key: "cust", Label: "Customer-facing?", Kind: "toggle", Value: yesNo(roleCustomerFacing(role)), Help: "customers come up to everyone in this role at work while you're around"},
			{Key: "start", Label: "Start time", Kind: "text", Value: "9:00", When: notAllDay},
			{Key: "end", Label: "End time", Kind: "text", Value: "17:00", When: notAllDay},
			{Key: "allday", Label: "24 hours?", Kind: "toggle", Value: "no"},
			{Key: "armed", Label: "Hold weapon", Kind: "toggle", Value: "no"},
			{Key: "outfit", Label: "Outfit", Kind: "choice", Value: "None", Options: outfits},
			{Key: "work", Label: "Work location", Kind: "place", Value: placeHere},
		},
		People: nearbyPeopleOpts,
		Places: placeOptions,
	}
	f.OnPick = func(ff *formDef, i int) { // a past role: its description too
		if ff.Fields[i].Key == "role" {
			if r, ok := staffRoleOf(ff.Fields[i].Value); ok {
				if r.Desc != "" {
					ff.set("desc", r.Desc)
				}
				ff.set("cust", yesNo(r.CustomerFacing)) // (2.2.11) the role's setting
			}
		}
	}
	f.OnDone = func(btn int, ff *formDef) { hireDone(btn, ff) }
	if !openForm(f) {
		noticeInfo("", "ViceNet", "Another form is open: answer it first.")
	}
}

func hireDone(btn int, f *formDef) {
	people := peopleIn(f.val("who"))
	if btn == 2 || len(people) == 0 {
		return
	}
	if btn == 1 {
		for _, p := range people {
			id := strings.SplitN(p, "|", 2)[0]
			addMemory(id, playerName()+" thought about hiring you, then decided not to after all.")
		}
		return
	}
	role := strings.TrimSpace(f.val("role"))
	if role == "" {
		role = "employee"
	}
	desc := f.val("desc")
	pay, _ := strconv.Atoi(strings.TrimPrefix(f.val("pay"), "$"))
	terms := termsKey(f.val("terms"))
	cut, _ := strconv.Atoi(strings.TrimSuffix(f.val("cut"), "%"))
	if cut < 0 {
		cut = 0
	}
	if cut > 100 {
		cut = 100
	}
	if terms == "partner" {
		pay = 0
	}
	manager := f.val("manager") == "yes"
	start, ok1 := parseClock(f.val("start"))
	end, ok2 := parseClock(f.val("end"))
	if !ok1 {
		start = 9
	}
	if !ok2 {
		end = 17
	}
	allDay := f.val("allday") == "yes"
	armed := f.val("armed") == "yes"
	wn, wx, wy, wz, ok := resolveWork(f.val("work"))
	if !ok {
		noticeInfo("", "Hire", "That work location couldn't be found: nobody was hired.")
		return
	}
	outfit := "none"
	switch o := f.val("outfit"); {
	case o == "Role outfit":
		outfit = "role"
	case strings.HasPrefix(o, "Like "):
		nm := strings.TrimPrefix(o, "Like ")
		for _, p := range nearbyPeopleOpts() {
			if personName(p) == nm {
				outfit = "like:" + strings.SplitN(p, "|", 2)[0]
			}
		}
	}
	staffMu.Lock()
	rk := strings.ToLower(role)
	if staff.Roles[rk] == nil {
		staff.Roles[rk] = &StaffRole{Name: role}
	}
	if desc != "" {
		staff.Roles[rk].Desc = desc
	} else {
		desc = staff.Roles[rk].Desc
	}
	staff.Roles[rk].CustomerFacing = f.val("cust") == "yes" // (2.2.11) the role's
	saveStaffLocked()
	staffMu.Unlock()
	var names []string
	for _, p := range people {
		id := strings.SplitN(p, "|", 2)[0]
		n := npcSnapshot(id)
		if n.Key == "" {
			getNPC(id)
			n = npcSnapshot(id)
		}
		if n.Key == "" {
			continue
		}
		// their number, and a lasting record (an employee must come back)
		if !hasContact(id) {
			setContact(id)
		}
		if n.VNID == "" {
			if _, err := persistNPC(id, "hired by "+playerName()); err == nil {
				n = npcSnapshot(id)
			}
		}
		e := &Employee{Key: n.Key, Name: n.Name, Role: role, Desc: desc, Pay: pay, Start: start, End: end, AllDay: allDay,
			Armed: armed, Outfit: outfit, WorkName: wn, WorkX: wx, WorkY: wy, WorkZ: wz, HiredAt: time.Now(), Status: "active",
			Terms: terms, Cut: cut, Level: 1, PrevJob: jobOf(n), PrevOutfit: n.Outfit, PrevOutfitMK: n.OutfitMK}
		if old, had := employeeRecord(n.Key); had && old.Status != "active" && old.PrevJob != "" {
			e.PrevJob = old.PrevJob // hired again: what they did before the first time
		}
		staffMu.Lock()
		staff.Employees[n.Key] = e
		if manager {
			e.ManagerNotes = strings.TrimSpace(f.val("mnotes")) // (2.2.10)
		}
		if manager {
			setManagerLocked(n.Key)
		}
		saveStaffLocked()
		staffMu.Unlock()
		setJob(n.Key, fmt.Sprintf("%s for %s (at %s)", role, playerName(), wn))
		weapon := "You don't carry a gun on the job."
		if armed {
			weapon = "You hold your gun out on the job, at all times."
		}
		payTerms := fmt.Sprintf("Pay: $%d a day, paid when the day turns.", pay)
		switch terms {
		case "partner":
			payTerms = fmt.Sprintf("You're a partner: no daily pay, you take %d%% of what you bring in.", cut)
		case "sworn":
			payTerms = fmt.Sprintf("You're sworn to them: $%d a day, and your job is service, not bringing money in.", pay)
		}
		mgr := ""
		if manager {
			mgr = " You manage the place: you keep the takings until " + playerName() + " comes for them."
		}
		mem := fmt.Sprintf("%s hired you as their %s. %s %s Hours: %s. Your workplace: %s. %s%s Before this you were: %s.",
			playerName(), role, strings.TrimSpace(desc+"."), payTerms, e.hours(), wn, weapon, mgr, firstNonEmpty(e.PrevJob, "not working for anyone"))
		if desc == "" {
			mem = strings.Replace(mem, " . ", " ", 1)
		}
		addMemory(n.Key, mem)
		employmentMeta(n.Key)
		emitEvent("employee_hired", map[string]any{"role": role, "pay": pay, "work": wn}, n.ID, "player", EmitOpts{Text: n.Name + " was hired by " + playerName() + " as " + role + " at " + wn, Importance: 3})
		names = append(names, n.Name)
		if strings.EqualFold(role, "Guard") { // (2.1.64) a guard without a gun of their own gets a pistol
			sendCmd("ACT", "arm_if_unarmed", n.ID, noID, "")
			addMemory(n.Key, "As your boss's guard, you carry a gun on the job ("+playerName()+" made sure you have one).")
		}
		if outfit != "none" {
			go applyEmployeeOutfit(n.Key)
		}
	}
	if len(names) > 0 {
		noticeInfo("", "Hired", fmt.Sprintf("%s: %s, $%d a day, %s, at %s.", strings.Join(names, ", "), role, pay, hoursText(allDay, start, end), wn))
		docWrite("staff", fmt.Sprintf("hired %s as %s ($%d/day) at %s", strings.Join(names, ", "), role, pay, wn))
		staffNudge()
	}
}

func hoursText(all bool, s, e float64) string {
	return Employee{AllDay: all, Start: s, End: e}.hours()
}

func fireForm(n NPC) {
	e, ok := employeeOf(n.ID)
	if !ok {
		return
	}
	f := &formDef{
		Title: "Fire " + e.Name,
		Fields: []formField{
			{Key: "info", Label: "Now", Kind: "info", Value: fmt.Sprintf("%s, $%d a day, at %s", e.Role, e.Pay, e.WorkName)},
			{Key: "why", Label: "Reason (optional)", Kind: "text"},
		},
		OnDone: func(btn int, ff *formDef) {
			if btn != 0 {
				if btn == 1 {
					addMemory(e.Key, playerName()+" almost fired you, then changed their mind.")
				}
				return
			}
			fireEmployee(e.Key, ff.val("why"))
		},
	}
	openForm(f)
}

func fireEmployee(key, why string) bool {
	staffMu.Lock()
	e, ok := staff.Employees[key]
	if !ok || e.Status != "active" {
		staffMu.Unlock()
		return false
	}
	e.Status = "fired"
	if s := currentWorld(); s != nil {
		e.EndedAt = fmt.Sprintf("%04d-%02d-%02d", s.Clock.Yr, s.Clock.Mon, s.Clock.Day)
	}
	e.Manager = false
	saveStaffLocked()
	name, role := e.Name, e.Role
	cp := *e
	staffMu.Unlock()
	go afterJob(cp) // (2.1.60) their own clothes, their old job (and home) back
	m := playerName() + " fired you from your job as their " + role + "."
	if strings.TrimSpace(why) != "" {
		m += " Why: " + strings.TrimSpace(why) + "."
	}
	addMemory(key, m)
	employmentMeta(key)
	if n := npcSnapshot(key); n.ID != "" {
		sendCmd("STAFF", n.ID, "0", "0", "0,0,0", "0")
	}
	noticeInfo("", "Fired", name+" no longer works for you.")
	emitEvent("employee_fired", map[string]any{"role": role}, npcSnapshot(key).ID, "player", EmitOpts{Text: name + " was fired by " + playerName(), Importance: 3})
	return true
}

func roleForm(n NPC) {
	e, ok := employeeOf(n.ID)
	if !ok {
		return
	}
	f := &formDef{
		Title: "Change " + e.Name + "'s job",
		Fields: []formField{
			{Key: "role", Label: "Role", Kind: "text", Value: e.Role, Options: roleNames()},
			{Key: "desc", Label: "Description", Kind: "text", Value: e.Desc},
			{Key: "terms", Label: "Terms", Kind: "choice", Value: termsLabel(e.Terms), Options: []string{"Employed", "Partnership", "Sworn"}},
			{Key: "pay", Label: "Pay ($ a day)", Kind: "number", Value: map[bool]string{true: strconv.Itoa(e.Pay), false: ""}[e.Pay > 0], When: notPartner},
			{Key: "cut", Label: "Worker's cut (%)", Kind: "number", Max: 100, Help: "of what they make, theirs to keep (up to 100)", Value: map[bool]string{true: strconv.Itoa(e.Cut), false: ""}[e.Cut > 0], When: isPartnerForm},
			{Key: "manager", Label: "Manager of the place?", Kind: "toggle", Value: map[bool]string{true: "yes", false: "no"}[e.Manager]},
			{Key: "mnotes", Label: "Manager notes", Kind: "text", Value: e.ManagerNotes, Help: "what you want them to do as manager (only they get it)", When: isManagerForm},
			{Key: "cust", Label: "Customer-facing?", Kind: "toggle", Value: yesNo(roleCustomerFacing(e.Role)), Help: "customers come up to everyone in this role at work while you're around"},
			{Key: "start", Label: "Start time", Kind: "text", Value: staffClock(e.Start), When: notAllDay},
			{Key: "end", Label: "End time", Kind: "text", Value: staffClock(e.End), When: notAllDay},
			{Key: "allday", Label: "24 hours?", Kind: "toggle", Value: map[bool]string{true: "yes", false: "no"}[e.AllDay]},
			{Key: "armed", Label: "Hold weapon", Kind: "toggle", Value: map[bool]string{true: "yes", false: "no"}[e.Armed]},
			{Key: "work", Label: "Work location", Kind: "place", Value: fmt.Sprintf("%s (%d stationed)", e.WorkName, countAt(e.WorkName))},
		},
		Places: placeOptions,
	}
	f.OnPick = func(ff *formDef, i int) {
		if ff.Fields[i].Key == "role" {
			if r, ok := staffRoleOf(ff.Fields[i].Value); ok {
				if r.Desc != "" {
					ff.set("desc", r.Desc)
				}
				ff.set("cust", yesNo(r.CustomerFacing)) // (2.2.11) the role's setting
			}
		}
	}
	f.OnDone = func(btn int, ff *formDef) {
		if btn != 0 {
			return
		}
		editJob(e, jobEdit{Role: ff.val("role"), Desc: ff.val("desc"), Terms: ff.val("terms"), Pay: ff.val("pay"), Cut: ff.val("cut"),
			Manager: ff.val("manager") == "yes", Start: ff.val("start"), End: ff.val("end"), AllDay: ff.val("allday") == "yes",
			Armed: ff.val("armed") == "yes", Work: ff.val("work"), ManagerNotes: ff.val("mnotes"), NotesSet: true,
			Customer: ff.val("cust") == "yes", CustSet: true})
	}
	openForm(f)
}

// jobEdit (2.2.6): a change of job, from the in-game form or the dashboard (strings as the form has them).
type jobEdit struct {
	Role, Desc, Terms, Pay, Cut, Start, End, Work string
	Manager, AllDay, Armed                        bool
	ManagerNotes                                  string // (2.2.10)
	NotesSet                                      bool   // ManagerNotes was given (empty clears it)
	Customer, CustSet                             bool   // (2.2.11) the role is customer-facing (when CustSet)
}

// editJob: the job changed (role, pay, hours, terms, workplace, manager), told to them and saved.
func editJob(e Employee, j jobEdit) {
	{
		role := firstNonEmpty(strings.TrimSpace(j.Role), e.Role)
		start, ok1 := parseClock(j.Start)
		end, ok2 := parseClock(j.End)
		wn, wx, wy, wz, okW := "", 0.0, 0.0, 0.0, false
		if strings.TrimSpace(j.Work) != "" {
			wn, wx, wy, wz, okW = resolveWork(j.Work)
		}
		staffMu.Lock()
		x := staff.Employees[e.Key]
		if x == nil {
			staffMu.Unlock()
			return
		}
		x.Role, x.Desc = role, j.Desc
		if ok1 {
			x.Start = start
		}
		if ok2 {
			x.End = end
		}
		x.AllDay, x.Armed = j.AllDay, j.Armed
		if j.Terms != "" {
			x.Terms = termsKey(j.Terms)
		}
		if c, err := strconv.Atoi(strings.TrimSuffix(j.Cut, "%")); err == nil && c >= 0 && c <= 100 {
			x.Cut = c
		}
		if p, err := strconv.Atoi(strings.TrimPrefix(j.Pay, "$")); err == nil && p >= 0 {
			x.Pay = p
		}
		if x.Terms == "partner" {
			x.Pay = 0
		}
		if okW {
			x.WorkName, x.WorkX, x.WorkY, x.WorkZ = wn, wx, wy, wz
		}
		if j.Manager {
			setManagerLocked(x.Key)
		} else {
			x.Manager = false
		}
		if j.NotesSet {
			x.ManagerNotes = strings.TrimSpace(j.ManagerNotes)
		}
		rk := strings.ToLower(role)
		if staff.Roles[rk] == nil {
			staff.Roles[rk] = &StaffRole{Name: role}
		}
		if x.Desc != "" {
			staff.Roles[rk].Desc = x.Desc
		}
		if j.CustSet {
			staff.Roles[rk].CustomerFacing = j.Customer
		}
		cp := *x
		saveStaffLocked()
		staffMu.Unlock()
		employmentMeta(e.Key)
		setJob(e.Key, fmt.Sprintf("%s for %s (at %s)", cp.Role, playerName(), cp.WorkName))
		addMemory(e.Key, fmt.Sprintf("%s changed your job: you're their %s now. %s Hours: %s. Workplace: %s.", playerName(), cp.Role, cp.Desc, cp.hours(), cp.WorkName))
		noticeInfo("", "Job changed", fmt.Sprintf("%s: %s, %s, at %s.", cp.Name, cp.Role, cp.hours(), cp.WorkName))
		staffNudge()
	}
}

// what the terms field says: which of the pay / cut / makes fields go with it
func isPartnerForm(f *formDef) bool { return termsKey(f.val("terms")) == "partner" }

// isManagerForm (2.2.10): the Manager notes field shows once Manager is on.
func isManagerForm(f *formDef) bool { return f.val("manager") == "yes" }
func notPartner(f *formDef) bool    { return !isPartnerForm(f) }

// notAllDay (2.1.91): the start and end times only while "24 hours?" is off; hidden, they keep their values
func notAllDay(f *formDef) bool { return f.val("allday") != "yes" }
func notSworn(f *formDef) bool  { return termsKey(f.val("terms")) != "sworn" }

func countAt(work string) int {
	n := 0
	for _, e := range activeEmployees() {
		if strings.EqualFold(e.WorkName, work) {
			n++
		}
	}
	return n
}

func raiseForm(n NPC, said int) {
	e, ok := employeeOf(n.ID)
	if !ok {
		return
	}
	v := ""
	if said > 0 {
		v = strconv.Itoa(said)
	}
	if e.Terms == "partner" {
		raiseCutForm(e, said)
		return
	}
	f := &formDef{
		Title: "Raise for " + e.Name,
		Fields: []formField{
			{Key: "info", Label: "Now", Kind: "info", Value: fmt.Sprintf("$%d a day (%s)", e.Pay, e.Role)},
			{Key: "pay", Label: "New pay ($ a day)", Kind: "number", Value: v},
		},
		OnDone: func(btn int, ff *formDef) {
			if btn == 2 {
				return
			}
			if btn == 1 {
				addMemory(e.Key, playerName()+" turned down giving you a raise.")
				return
			}
			np, err := strconv.Atoi(strings.TrimPrefix(ff.val("pay"), "$"))
			if err != nil || np <= 0 {
				noticeInfo("", "Raise", "No new pay was filled in: nothing changed.")
				return
			}
			staffMu.Lock()
			if x := staff.Employees[e.Key]; x != nil {
				x.Pay = np
				saveStaffLocked()
			}
			staffMu.Unlock()
			word := "a raise"
			if np < e.Pay {
				word = "a pay cut"
			}
			employmentMeta(e.Key)
			addMemory(e.Key, fmt.Sprintf("%s gave you %s: $%d a day now (it was $%d).", playerName(), word, np, e.Pay))
			noticeInfo("", "Pay", fmt.Sprintf("%s now makes $%d a day (was $%d).", e.Name, np, e.Pay))
		},
	}
	openForm(f)
}

// raiseCutForm: a partner's raise is a bigger cut.
func raiseCutForm(e Employee, said int) {
	v := ""
	if said > 0 && said <= 100 {
		v = strconv.Itoa(said)
	}
	openForm(&formDef{
		Title: "Bigger cut for " + e.Name,
		Fields: []formField{
			{Key: "info", Label: "Now", Kind: "info", Value: fmt.Sprintf("%d%% of what they make (partner, %s)", e.Cut, e.Role)},
			{Key: "cut", Label: "New cut (%)", Kind: "number", Max: 100, Help: "of what they make, theirs to keep (up to 100)", Value: v},
		},
		OnDone: func(btn int, ff *formDef) {
			if btn == 2 {
				return
			}
			if btn == 1 {
				addMemory(e.Key, playerName()+" turned down giving you a bigger cut.")
				return
			}
			nc, err := strconv.Atoi(strings.TrimSuffix(ff.val("cut"), "%"))
			if err != nil || nc < 0 || nc > 100 {
				noticeInfo("", "Cut", "No new cut (0 to 100%) was filled in: nothing changed.")
				return
			}
			staffMu.Lock()
			if x := staff.Employees[e.Key]; x != nil {
				x.Cut = nc
				saveStaffLocked()
			}
			staffMu.Unlock()
			employmentMeta(e.Key)
			addMemory(e.Key, fmt.Sprintf("%s changed your partner's cut: %d%% now (it was %d%%).", playerName(), nc, e.Cut))
			noticeInfo("", "Cut", fmt.Sprintf("%s's cut is %d%% now (was %d%%).", e.Name, nc, e.Cut))
		},
	})
}

// ---------------------------------------------------------------- outfits

// applyEmployeeOutfitManual (2.2.28): you asked for this one person to be dressed: it's tried even if dressing
// them took part of their face or hair off before (if it does again, the repair gives them their own look back
// and they aren't dressed automatically after).
func applyEmployeeOutfitManual(key string) string {
	withNPC(key, func(x *NPC) { x.DressBreaks = false })
	return applyEmployeeOutfit(key)
}

// applyEmployeeOutfit: the employee's outfit (the role's, or someone's they were told to look like) when it fits
// their model; "" or why not.
func applyEmployeeOutfit(key string) string {
	msg := applyEmployeeOutfitRaw(key)
	if _, ok := employeeOf(key); ok {
		setUniformState(key, msg) // (2.2.38) the uniform's real state, whoever put it on
	}
	return msg
}

func applyEmployeeOutfitRaw(key string) string {
	e, ok := employeeOf(key)
	if !ok {
		return "not an employee"
	}
	n := npcSnapshot(key)
	if n.DressBreaks { // (2.2.28) dressing them takes part of their face or hair off
		return "not dressed: putting clothes on " + n.Name + " takes part of their face or hair off (they keep their own look)"
	}
	// (2.1.91) by clothing pieces, any build: only the pieces' sex matters (CopyOutfit's matching). The old way
	// (a copy of them respawned in an outfit key) only worked on the same body model, a limit the game doesn't
	// have for clothes.
	switch {
	case e.Outfit == "custom":
		if len(e.Pieces) == 0 {
			return "no custom outfit set"
		}
		if err := copyPieces(n.ID, e.Pieces, e.PiecesM); err != nil {
			return "their outfit couldn't be put on: " + err.Error()
		}
		return ""
	case e.Outfit == "role":
		if r, have := staffRoleOf(e.Role); have && len(rolePiecesFor(r, pedIsMale(n.ID))) > 0 {
			if err := copyPieces(n.ID, rolePiecesFor(r, pedIsMale(n.ID)), r.PiecesMale); err != nil {
				return "the role's outfit couldn't be put on: " + err.Error()
			}
			return ""
		}
	case strings.HasPrefix(e.Outfit, "like:"):
		src := strings.TrimPrefix(e.Outfit, "like:")
		if err := copyOutfit(n.ID, src); err == nil {
			return ""
		}
	}
	var ok2 bool
	var okey, omk string
	switch {
	case e.Outfit == "role":
		r, have := staffRoleOf(e.Role)
		if !have || r.OutfitKey == "" {
			return "the role has no outfit yet"
		}
		okey, omk, ok2 = r.OutfitKey, r.OutfitMK, true
	case strings.HasPrefix(e.Outfit, "like:"):
		src := strings.TrimPrefix(e.Outfit, "like:")
		k, good := readOutfit(src)
		if !good {
			return "that person's outfit couldn't be read"
		}
		okey, ok2 = k, true
		if w := currentWorld(); w != nil {
			if p, have := w.ped(src); have {
				omk = p.MK
			}
		}
	}
	if !ok2 {
		return ""
	}
	if !sameModel(omk, n.ModelKey) || omk == "" {
		return "the role's outfit was set before 2.1.91 (as a whole look, one body model only): set it again from someone wearing it and it goes on everyone"
	}
	return wearOutfit(key, okey, omk)
}

// wearOutfit: they're swapped for a copy of themselves dressed in that outfit key (same model only).
func wearOutfit(key, okey, omk string) string {
	withNPC(key, func(x *NPC) { x.Outfit, x.OutfitMK = okey, omk })
	saveNPCStore()
	n := npcSnapshot(key)
	s := currentWorld()
	if s == nil {
		return ""
	}
	p, ok := s.ped(n.ID)
	if !ok || p.Dead || p.Veh {
		return "" // they come back in it next time they're brought in
	}
	old := n.ID
	id, err := spawnAt("SPAWN", n.ModelKey, p.X, p.Y, p.Z, p.H, okey)
	if err != nil {
		return "the outfit couldn't be put on (" + err.Error() + ")"
	}
	for t0 := time.Now(); time.Since(t0) < 3*time.Second; time.Sleep(200 * time.Millisecond) {
		if w := currentWorld(); w != nil {
			if _, seen := w.ped(id); seen {
				break
			}
		}
	}
	comp := isCompanionNPC(n)
	despawnPed(old) // (2.2.10) checked: never two of them
	linkEntity(n.Key, id)
	keepAlive(id)
	if comp {
		sendCmd("ACT", companionCmd(), id, noID, "")
	}
	staffForget(n.Key)
	return ""
}

// setRoleOutfit: the outfit this employee wears becomes their role's; the others of that role with the same model put it on.
func setRoleOutfit(key string) string {
	e, ok := employeeOf(key)
	if !ok {
		return ""
	}
	n := npcSnapshot(key)
	// (2.1.91) the pieces they have on (the Outfit tab's list): those are the role's outfit now, for everyone
	var pieces []string
	if items, err := listWorn(n.ID); err == nil {
		pieces = pieceItems(wornPieces(items))
	}
	k, good := readOutfit(n.ID)
	if !good && len(pieces) == 0 {
		return "their outfit couldn't be read"
	}
	mk := n.ModelKey
	if w := currentWorld(); w != nil {
		if p, have := w.ped(n.ID); have {
			mk = p.MK
		}
	}
	staffMu.Lock()
	rk := strings.ToLower(e.Role)
	if staff.Roles[rk] == nil {
		staff.Roles[rk] = &StaffRole{Name: e.Role}
	}
	staff.Roles[rk].OutfitKey, staff.Roles[rk].OutfitMK, staff.Roles[rk].OutfitFrom = k, mk, e.Name
	staff.Roles[rk].Pieces, staff.Roles[rk].PiecesMale = pieces, n.Male
	if n.Male { // (2.2.38) the uniform for their sex; the other one stays as it was
		staff.Roles[rk].MalePieces = pieces
	} else {
		staff.Roles[rk].FemalePieces = pieces
	}
	var keys []string
	for _, x := range staff.Employees {
		if x.Status != "active" || !strings.EqualFold(x.Role, e.Role) || x.Key == key {
			continue
		}
		x.Outfit = "role"
		keys = append(keys, x.Key)
	}
	saveStaffLocked()
	staffMu.Unlock()
	// (2.1.91) everyone else in the role puts it on, whatever their build (a man's piece on a woman, or the
	// other way round, becomes the closest one that fits)
	for _, k2 := range keys {
		go applyEmployeeOutfit(k2)
	}
	msg := fmt.Sprintf("%s's outfit is now the %s %s outfit (%d pieces).", e.Name, map[bool]string{true: "men's", false: "women's"}[n.Male], e.Role, len(pieces))
	if len(keys) > 0 {
		msg += fmt.Sprintf(" %d other %s(s) put it on.", len(keys), e.Role)
	}
	noticeInfo("", "Role outfit", msg)
	return msg
}

// ---------------------------------------------------------------- payroll

func payrollTick(s *Snapshot) {
	if s == nil || s.Clock.Yr == 0 {
		return
	}
	day := fmt.Sprintf("%04d-%02d-%02d", s.Clock.Yr, s.Clock.Mon, s.Clock.Day)
	staffMu.Lock()
	if staff.LastPayDay == "" {
		staff.LastPayDay = day
		saveStaffLocked()
		staffMu.Unlock()
		return
	}
	if staff.LastPayDay == day {
		staffMu.Unlock()
		return
	}
	staff.LastPayDay = day
	var due []*Employee
	total := 0
	for _, e := range staff.Employees {
		if e.Status == "active" && e.Pay > 0 && e.LastPaid != day && e.Terms != "partner" { // partners: a cut, no wage
			due = append(due, e)
			total += e.Pay
		}
	}
	saveStaffLocked()
	staffMu.Unlock()
	go businessDay(day) // (2.1.60) what each place made today
	if total == 0 {
		return
	}
	go func() {
		r := takeFromPlayer(total)
		switch r {
		case payDone, payLedger:
			staffMu.Lock()
			for _, e := range due {
				e.LastPaid, e.PaidTotal = day, e.PaidTotal+e.Pay
			}
			saveStaffLocked()
			staffMu.Unlock()
			for _, e := range due {
				pay := e.Pay
				withNPC(e.Key, func(x *NPC) { x.Bucked += pay })
				addMemory(e.Key, fmt.Sprintf("Payday: %s paid you $%d for the day.", playerName(), pay))
			}
			saveNPCStore()
			noticeInfo("", "Payroll", fmt.Sprintf("$%d paid in wages to %d employee%s.", total, len(due), plural(len(due))))
			docWrite("staff", fmt.Sprintf("payroll %s: $%d to %d", day, total, len(due)))
		default:
			why := "the payment didn't go through"
			if r == payShort {
				why = "you don't have that much"
			}
			for _, e := range due {
				addMemory(e.Key, fmt.Sprintf("Payday came and %s didn't pay you your $%d.", playerName(), e.Pay))
			}
			noticeInfo("", "Payroll", fmt.Sprintf("Wages of $%d weren't paid: %s.", total, why))
			docWrite("staff", fmt.Sprintf("payroll %s failed: $%d (%s)", day, total, why))
		}
	}()
}

// ---------------------------------------------------------------- in the world

var (
	staffSent     = map[string]string{} // key -> the last STAFF line sent
	staffSentAt   = map[string]time.Time{}
	staffFollow   = map[string]bool{}
	staffSpawnAt  = map[string]time.Time{}
	staffDressed  = map[string]bool{} // (2.2.11) put in their work outfit since they were last (re)spawned; (2.2.38) only once it's really on
	staffUniform  = map[string]uniformState{}
	staffKeptAt   = map[string]time.Time{}
	staffHomeSent = map[string]bool{}
	staffKick     = make(chan struct{}, 1)
)

func staffNudge() {
	select {
	case staffKick <- struct{}{}:
	default:
	}
}

func staffForget(key string) {
	staffMu.Lock()
	delete(staffSent, key)
	staffMu.Unlock()
}

func runStaff() {
	t := time.NewTicker(4 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-t.C:
		case <-staffKick:
		}
		if !gameActive() {
			continue
		}
		s := currentWorld()
		if s == nil {
			continue
		}
		payrollTick(s)
		staffWorld(s)
		bizTick(s) // (2.1.60) IntelEngine events at your workplaces
	}
}

func staffWorld(s *Snapshot) {
	for _, e := range activeEmployees() {
		n := npcSnapshot(e.Key)
		if n.Key == "" {
			continue
		}
		if n.Deceased {
			employeeDied(e, "dead")
			continue
		}
		p, here := s.ped(n.ID)
		if here && p.Dead {
			employeeDied(e, "killed")
			continue
		}
		// (2.1.61) on a visit (IntelEngine, or coming to you): the visit has them. Bringing them "back to work"
		// while their body was out driving over made a second copy, and the first went on as a nameless stranger
		// ("Vy Wu" sitting in her car, saying nothing).
		if v := visitOf(e.Key); v != nil && v.State != "arrived" && v.State != "failed" {
			continue
		}
		duty := e.onDuty(s)
		comp := isCompanionNPC(n)
		staffMu.Lock()
		wasComp := staffFollow[e.Key]
		staffFollow[e.Key] = comp
		staffMu.Unlock()
		if !here {
			// (2.1.61) kept in the world: an employee the game removed (or never brought in) is made again where
			// they should be: at work on their hours, at home off them. Only once you're close enough for the game
			// to have that spot loaded (200 m), so nobody is dropped into an empty map; one at a time, not too often.
			gone := n.ID == "" || n.Despawned
			if gone {
				staffMu.Lock()
				delete(staffDressed, e.Key) // (2.2.11) a new body when they're back: dressed again
				delete(staffUniform, e.Key)
				staffMu.Unlock()
			}
			if gone && !comp {
				sx, sy, sz, ok := e.WorkX, e.WorkY, e.WorkZ, duty
				if !duty {
					if h := homeOf(n); h != nil && h.X != 0 && !h.Homeless {
						sx, sy, sz, ok = h.X, h.Y, h.Z, true
					}
				}
				if ok && math.Hypot(s.Player.X-sx, s.Player.Y-sy) < 200 {
					staffMu.Lock()
					last := staffSpawnAt[e.Key]
					go1 := time.Since(last) > 30*time.Second
					if go1 {
						staffSpawnAt[e.Key] = time.Now()
					}
					staffMu.Unlock()
					if go1 {
						go bringBack(e, sx, sy, sz, duty)
					}
				}
			}
			continue
		}
		// (2.1.61) still theirs to keep: the game's hold on them is renewed every minute
		staffMu.Lock()
		renew := time.Since(staffKeptAt[e.Key]) > time.Minute
		if renew {
			staffKeptAt[e.Key] = time.Now()
		}
		staffMu.Unlock()
		if renew {
			sendCmd("ACT", "keep", n.ID, noID, "")
		}
		mode := "2"
		if duty && !comp {
			mode = "1"
		}
		armed := "0"
		if e.Armed {
			armed = "1"
		}
		line := fmt.Sprintf("%s %s %s %.1f,%.1f,%.1f 15", n.ID, mode, armed, e.WorkX, e.WorkY, e.WorkZ)
		staffMu.Lock()
		resend := staffSent[e.Key] != line || time.Since(staffSentAt[e.Key]) > 30*time.Second
		if resend {
			staffSent[e.Key], staffSentAt[e.Key] = line, time.Now()
		}
		homeSent := staffHomeSent[e.Key]
		staffMu.Unlock()
		if resend {
			sendCmd("STAFF", n.ID, mode, armed, fmt.Sprintf("%.1f,%.1f,%.1f", e.WorkX, e.WorkY, e.WorkZ), "15")
		}
		// (2.2.11) on the clock and here, they wear the work outfit: at the start of the game too (they stood around
		// in their own clothes until they'd been a companion once). Once per body.
		if duty && !comp && e.Outfit != "" && e.Outfit != "none" {
			staffMu.Lock()
			// (2.2.38) "dressed" only once the uniform is really on: before, they counted as in it the moment
			// it was tried (a refused uniform still told everyone around they wore it), and a failure was never
			// tried again on that body. Now: applying → applied / failed (tried again after 2 min, 3 times) /
			// incompatible (dressing them takes their face or hair: never tried by itself)
			us := staffUniform[e.Key]
			need := !staffDressed[e.Key] && us.State != "applying" && us.State != "incompatible" &&
				(us.State != "failed" || (time.Since(us.At) > 2*time.Minute && us.Tries < 3))
			if need {
				staffUniform[e.Key] = uniformState{State: "applying", At: time.Now(), Tries: us.Tries + 1}
			}
			staffMu.Unlock()
			if need {
				go func(k string) {
					time.Sleep(2 * time.Second) // a fresh ped: let the game finish making it
					msg := applyEmployeeOutfit(k)
					if msg != "" {
						docWrite("staff", npcName(k)+": work outfit: "+msg)
					}
				}(e.Key)
			}
		}
		// let go as a companion: back to work or home by their hours
		if wasComp && !comp {
			if e.Outfit != "" && e.Outfit != "none" { // (2.2.6) let go as a companion: back in their work outfit
				go func(k string) {
					if msg := applyEmployeeOutfit(k); msg != "" {
						docWrite("staff", npcName(k)+": work outfit: "+msg)
					}
				}(e.Key)
			}
			if duty {
				travel(n, e.WorkX, e.WorkY, e.WorkZ, false) // (2.1.62) on foot when it's close, their car when it's far
				docWrite("staff", n.Name+": no longer with you: back to work at "+e.WorkName)
			} else if h := homeOf(n); h != nil && h.X != 0 {
				travel(n, h.X, h.Y, h.Z, false)
				docWrite("staff", n.Name+": no longer with you: off duty, heading home")
			}
		}
		// off duty (not with you): they head home once
		if !duty && !comp && !homeSent {
			if h := homeOf(n); h != nil && h.X != 0 && math.Hypot(p.X-e.WorkX, p.Y-e.WorkY) < 40 {
				travel(n, h.X, h.Y, h.Z, false) // (2.1.62) their car when home is far
			}
			staffMu.Lock()
			staffHomeSent[e.Key] = true
			staffMu.Unlock()
		}
		if duty {
			staffMu.Lock()
			staffHomeSent[e.Key] = false
			staffMu.Unlock()
		}
	}
}

// bringBack: an employee the game removed, made again at work (on their hours) or at home (off them), a little off
// the spot.
func bringBack(e Employee, x, y, z float64, atWork bool) {
	n := npcSnapshot(e.Key)
	if n.ModelKey == "" {
		return
	}
	where := "home"
	if atWork {
		where = "work at " + e.WorkName
	}
	// (2.2.11) somewhere around the place, not all on one spot: 4 to 25 m out in a random direction, on the game's
	// own safe ground (pavement, a real floor); the old fixed offset stacked the whole crew on top of each other
	sx, sy, sz := x+2, y+2, z+0.5
	if atWork {
		for try := 0; try < 3; try++ {
			a, d := rand.Float64()*2*math.Pi, 4+rand.Float64()*21
			if px, py, pz, _, ok := pedSafeSpot(x+d*math.Cos(a), y+d*math.Sin(a), z); ok && math.Hypot(px-x, py-y) < 35 {
				sx, sy, sz = px, py, pz+0.3
				break
			}
		}
	}
	id, err := spawnPersonAt(n, sx, sy, sz, rand.Float64()*360)
	if err != nil {
		docWrite("staff", n.Name+": couldn't be brought back to "+where+" ("+err.Error()+")")
		return
	}
	linkEntity(n.Key, id)
	keepAlive(id)
	withNPC(n.Key, func(x *NPC) { x.Despawned = false })
	staffForget(n.Key)
	staffMu.Lock()
	delete(staffDressed, n.Key)
	delete(staffUniform, n.Key)
	staffMu.Unlock()
	docWrite("staff", n.Name+": back in the world, at "+where)
	staffNudge()
}

func employeeDied(e Employee, how string) {
	staffMu.Lock()
	x := staff.Employees[e.Key]
	if x == nil || x.Status != "active" {
		staffMu.Unlock()
		return
	}
	x.Status = "dead"
	saveStaffLocked()
	staffMu.Unlock()
	employmentMeta(e.Key)
	noticeInfo("", "Payroll", fmt.Sprintf("%s (%s) was %s: off the payroll.", e.Name, e.Role, how))
	docWrite("staff", e.Name+" died: off the payroll")
}

// ---------------------------------------------------------------- what people know

// employeeNote: an employee's job, for their own prompt.
func employeeNote(id string) []string {
	return employeeNoteKey(npcKeyFor(id))
}

// employeeNoteKey: the same by NPC key, with no NPC-store lock (it goes into every bio).
func employeeNoteKey(key string) []string {
	if key == "" {
		return nil
	}
	e, ok := employeeByKey(key)
	if !ok {
		if old, had := employeeRecordByKey(key); had && old.Status == "fired" {
			return []string{fmt.Sprintf("You USED to work for %s as their %s at %s, until they let you go%s. That job is over. What you do now: %s.",
				playerName(), old.Role, old.WorkName, map[bool]string{true: " (" + old.EndedAt + ")", false: ""}[old.EndedAt != ""], firstNonEmpty(old.PrevJob, "you're between jobs"))}
		}
		return nil
	}
	s := currentWorld()
	duty := "off duty right now"
	if e.onDuty(s) {
		duty = "on duty right now"
	}
	gun := ""
	if e.Armed {
		gun = " You hold your gun out on the job."
	}
	d := ""
	if e.Desc != "" {
		d = " (" + e.Desc + ")"
	}
	terms := fmt.Sprintf("$%d a day", e.Pay)
	switch e.Terms {
	case "partner":
		terms = fmt.Sprintf("a partner, taking %d%% of what you bring in", e.Cut)
	case "sworn":
		terms = fmt.Sprintf("sworn to them, $%d a day", e.Pay)
	}
	mgr := ""
	m, hasM := placeManager(e.WorkName)
	if hasM && m.Key != e.Key { // (2.1.61) who they answer to there
		mgr = fmt.Sprintf(" Your manager at %s is %s (%s).", e.WorkName, m.Name, m.Role)
	}
	var mates []string // (2.1.61) who they work with
	for _, o := range activeEmployees() {
		if o.Key != e.Key && strings.EqualFold(o.WorkName, e.WorkName) {
			x := o.Name + " (" + o.Role
			if hasM && o.Key == m.Key {
				x += ", the manager"
			}
			mates = append(mates, x+")")
		}
	}
	if len(mates) > 0 {
		mgr += " You work there with " + strings.Join(mates, ", ") + "."
	} else {
		mgr += " Nobody else of " + playerName() + "'s works there with you."
	}
	if hasM && m.Key == e.Key {
		staffMu.Lock()
		bal := 0
		if l := staff.Ledgers[strings.ToLower(e.WorkName)]; l != nil {
			bal = l.Balance
		}
		staffMu.Unlock()
		mgr += fmt.Sprintf(" You manage %s and you're holding $%d in takings for %s.", e.WorkName, bal, playerName())
	}
	before := ""
	if e.PrevJob != "" {
		before = " Before this job you were " + e.PrevJob + "; that's what you used to do."
	}
	out := []string{fmt.Sprintf("[JOB] What you do NOW: you work for %s as their %s%s (%s), %s, at %s; %s.%s%s%s You're on %s's side: you'd never hurt them, and you back them up in a fight.",
		playerName(), e.Role, d, terms, e.hours(), e.WorkName, duty, gun, mgr, before, playerName())}
	if hasM && m.Key == e.Key {
		out = append(out, managerNote(e, mates))
	}
	return out
}

// managerNote (2.2.10): what managing the place means for them, and the player's own notes for the manager.
func managerNote(e Employee, mates []string) string {
	t := fmt.Sprintf("[MANAGER] You run %s for %s: the staff answer to you. Managing is your job, not a title: you keep everyone working their role and on shift, handle the customers, trouble and visitors yourself, keep the takings safe, call out slacking, and tell %s what matters (money, problems, who's not pulling their weight) without being asked. When %s is there you report to him like a manager does: short, about the place first.", e.WorkName, playerName(), playerName(), playerName())
	if len(mates) == 0 {
		t += " Nobody else works there yet."
	}
	if strings.TrimSpace(e.ManagerNotes) != "" {
		t += " " + playerName() + "'s instructions for you as manager (they're for you alone, and you follow them): " + strings.TrimSpace(e.ManagerNotes)
	}
	return t
}

// staffNote: what the player's companions know about the staff (a short roster), and what anyone at a workplace
// sees going on there.
func staffNote(n NPC) []string {
	es := activeEmployees()
	if len(es) == 0 {
		return nil
	}
	if isCompanionNPC(n) {
		by := map[string][]string{}
		var order []string
		for _, e := range es {
			if by[e.WorkName] == nil {
				order = append(order, e.WorkName)
			}
			by[e.WorkName] = append(by[e.WorkName], e.Name+" ("+e.Role+")")
		}
		var parts []string
		for _, w := range order {
			l := by[w]
			if len(l) > 6 {
				l = append(l[:6], fmt.Sprintf("%d more", len(by[w])-6))
			}
			parts = append(parts, w+": "+strings.Join(l, ", "))
		}
		return []string{playerName() + "'s people on the payroll: " + strings.Join(parts, "; ") + "."}
	}
	return nil
}

// ---------------------------------------------------------------- actions

func init() {
	actionDefs = append(actionDefs,
		&ActionDef{Name: "HireNPC", Category: "Work", DefaultOn: true, Params: `{"role": "optional: the job the player offered", "pay": "optional: dollars a day the player said", "description": "optional: what the job is"}`,
			Description: "The player offers you a job (\"come work for me\", \"I've got a job for you\", \"I need you on my crew at the club\"). Use it right away, on the line where you answer the offer, EVEN IF you still have questions (pay, hours, what the work is): ask them in your line and choose this anyway. It opens a form for the player to fill in the role, pay, hours and where you work; nothing is settled until they accept it.",
			Effect:      "the player gets the hiring form, filled in with you (and anything they already said)", When: "not already working for the player (2.1.60)",
			eligible: func(p Ped, n NPC, s *Snapshot) bool {
				return !isEmployee(n.ID) && p.Human && !p.Dead && !p.Combat // anyone
			},
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				pay := amountParam(prm["pay"])
				if pay == 0 {
					pay = lastPlayerAmount(n)
				}
				go hireForm(n, prm["role"], prm["description"], pay)
				return n.Name + " is up for the job: the hiring form is open"
			}},
		&ActionDef{Name: "FireNPC", Category: "Work", DefaultOn: true,
			Description: "The player fires you (\"you're fired\", \"you don't work for me anymore\", \"clear out your stuff\"): a form opens for them to confirm.",
			Effect:      "the player gets the firing form", When: "you work for the player (2.1.60)",
			eligible: func(p Ped, n NPC, s *Snapshot) bool { return isEmployee(n.ID) },
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				go fireForm(n)
				return "the form to fire " + n.Name + " is open"
			}},
		&ActionDef{Name: "UpdateNPCRole", Category: "Work", DefaultOn: true,
			Description: "The player changes your job: a new role, hours, workplace or duties (\"I'm moving you to security\", \"you'll work nights now\").",
			Effect:      "the player gets the form to change your job", When: "you work for the player (2.1.60)",
			eligible: func(p Ped, n NPC, s *Snapshot) bool { return isEmployee(n.ID) },
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				go roleForm(n)
				return "the form to change " + n.Name + "'s job is open"
			}},
		&ActionDef{Name: "GiveRaise", Category: "Work", DefaultOn: true, Params: `{"pay": "optional: the new daily pay the player said, in dollars"}`,
			Description: "The player gives you a raise (or changes your pay): \"I'm bumping you to 300 a day\".",
			Effect:      "the player gets the raise form, with the new pay they said filled in", When: "you work for the player (2.1.60)",
			eligible: func(p Ped, n NPC, s *Snapshot) bool { return isEmployee(n.ID) },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				said := amountParam(prm["pay"])
				if said == 0 {
					said = lastPlayerAmount(n)
				}
				go raiseForm(n, said)
				return "the raise form for " + n.Name + " is open"
			}},
		&ActionDef{Name: "SetRoleOutfit", Category: "Work", DefaultOn: true,
			Description: "The player tells you the outfit you're wearing is the uniform for your role (\"make this the outfit for everyone on the door\").",
			Effect:      "your outfit becomes your role's: the others in your role put it on (a piece for the other sex becomes the closest one that fits)", When: "you work for the player (2.1.60)",
			eligible: func(p Ped, n NPC, s *Snapshot) bool { return isEmployee(n.ID) && !p.Veh },
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				return setRoleOutfit(n.Key)
			}},
		&ActionDef{Name: "FixRoleOutfit", Category: "Work", DefaultOn: true,
			Description: "The player tells you to put your role's outfit back on (\"fix your uniform\", \"get back in your work clothes\").",
			Effect:      "you change back into your role's outfit", When: "you work for the player and your role has an outfit (2.1.60)",
			eligible: func(p Ped, n NPC, s *Snapshot) bool {
				e, ok := employeeOf(n.ID)
				if !ok || p.Veh {
					return false
				}
				r, have := staffRoleOf(e.Role)
				return have && (r.OutfitKey != "" || len(r.Pieces) > 0)
			},
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				staffMu.Lock()
				if x := staff.Employees[n.Key]; x != nil {
					x.Outfit = "role"
					saveStaffLocked()
				}
				staffMu.Unlock()
				if why := applyEmployeeOutfitManual(n.Key); why != "" {
					noticeInfo("", "Role outfit", n.Name+": "+why)
					return ""
				}
				return n.Name + " is back in the role's outfit"
			}},
	)
	for _, d := range []MetaDef{
		{Plugin: "employment", Key: "employer", Type: "text", Default: "", Description: "Who they work for (2.1.60)"},
		{Plugin: "employment", Key: "role", Type: "text", Default: "", Description: "Their job for the player"},
		{Plugin: "employment", Key: "pay", Type: "number", Default: 0.0, Min: 0, Max: 1000000, Description: "Dollars a day"},
		{Plugin: "employment", Key: "workplace", Type: "text", Default: "", Description: "Where they work"},
		{Plugin: "employment", Key: "status", Type: "text", Default: "", Description: "active, fired or dead"},
		{Plugin: "employment", Key: "terms", Type: "text", Default: "", Description: "employed, partner or sworn"},
		{Plugin: "employment", Key: "previous_job", Type: "text", Default: "", Description: "The job they had for the player before they were let go"},
	} {
		_ = metaDefine(d)
	}
	go func() {
		for !isConnected() {
			time.Sleep(2 * time.Second)
		}
		loadStaff()
		runStaff()
	}()
}

// ---------------------------------------------------------------- the dashboard (SeverActions plugin page)

func staffAPI(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/fw/employees", func(w http.ResponseWriter, r *http.Request) {
		loadStaff()
		s := currentWorld()
		type row struct {
			Employee
			Where  string `json:"where"`
			Home   string `json:"home"`
			OnDuty bool   `json:"on_duty"`
			Model  string `json:"model"`
			Makes  int    `json:"makes"`
			IsMgr  bool   `json:"is_manager"`
			// (2.2.38) the work uniform's real state on them now
			Uniform uniformState `json:"uniform"`
		}
		var rows []row
		ust := uniformStates()
		staffMu.Lock()
		all := make([]Employee, 0, len(staff.Employees))
		for _, e := range staff.Employees {
			all = append(all, *e)
		}
		var roles []StaffRole
		lpd := staff.LastPayDay
		for _, x := range staff.Roles {
			roles = append(roles, *x)
		}
		staffMu.Unlock()
		sort.Slice(all, func(i, j int) bool {
			if all[i].Status != all[j].Status {
				return all[i].Status == "active"
			}
			return all[i].Name < all[j].Name
		})
		sort.Slice(roles, func(i, j int) bool { return roles[i].Name < roles[j].Name })
		for _, e := range all {
			n := npcSnapshot(e.Key)
			rw := row{Employee: e, Where: "not around", Model: n.ModelName, Makes: e.makesADay(), Uniform: ust[e.Key]}
			if rw.Uniform.State == "" {
				rw.Uniform.State = map[bool]string{true: "not_configured", false: "pending"}[e.Outfit == "" || e.Outfit == "none"]
			}
			if e.Status == "active" {
				if m, ok := placeManager(e.WorkName); ok && m.Key == e.Key {
					rw.IsMgr = true
				}
			}
			if h := homeOf(n); h != nil {
				rw.Home = h.Text
			}
			if s != nil {
				rw.OnDuty = e.onDuty(s)
				if p, ok := s.ped(n.ID); ok {
					d := math.Hypot(p.X-e.WorkX, p.Y-e.WorkY)
					switch {
					case p.Dead:
						rw.Where = "dead"
					case d < 25:
						rw.Where = "at work"
					default:
						rw.Where = fmt.Sprintf("%.0f m from you", s.distToPlayer(p))
					}
				}
			}
			rows = append(rows, rw)
		}
		type place struct {
			Ledger
			Manager string `json:"manager"`
			Staff   int    `json:"staff"`
			Makes   int    `json:"makes"`
			Info    string `json:"info"` // (2.2.11)
		}
		var placesOut []place
		seen := map[string]bool{}
		for _, l := range ledgerRows() {
			pl := place{Ledger: l}
			if m, ok := placeManager(l.Place); ok {
				pl.Manager = m.Name
			}
			for _, e := range activeEmployees() {
				if strings.EqualFold(e.WorkName, l.Place) {
					pl.Staff++
					pl.Makes += e.makesADay()
				}
			}
			seen[strings.ToLower(l.Place)] = true
			placesOut = append(placesOut, pl)
		}
		for _, wp := range workplaces() { // places with staff but nothing in the books yet
			if seen[strings.ToLower(wp.Name)] {
				continue
			}
			pl := place{Ledger: Ledger{Place: wp.Name}, Staff: wp.N}
			if m, ok := placeManager(wp.Name); ok {
				pl.Manager = m.Name
			}
			for _, e := range activeEmployees() {
				if strings.EqualFold(e.WorkName, wp.Name) {
					pl.Makes += e.makesADay()
				}
			}
			placesOut = append(placesOut, pl)
		}
		for i := range placesOut {
			placesOut[i].Info = placeInfo(placesOut[i].Place)
		}
		writeJSON(w, map[string]any{"employees": rows, "roles": roles, "last_pay_day": lpd, "places": placesOut, "work_log": workLogRows()})
	})
	// (2.2.38) several employees at once: fire, put the role's uniform back on, or set an outfit mode
	mux.HandleFunc("POST /api/v1/employees/bulk", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Keys []string `json:"keys"`
			Do   string   `json:"do"` // fire | fix_outfit | outfit_none
		}
		if readJSON(r, &in) != nil || len(in.Keys) == 0 {
			fail(w, 400, "keys and do")
			return
		}
		done, failed := 0, []string{}
		for _, k := range in.Keys {
			e, ok := employeeOf(k)
			if !ok || e.Status != "active" {
				failed = append(failed, k+": not an employee")
				continue
			}
			switch in.Do {
			case "fire":
				if fireEmployee(k, "") {
					done++
				} else {
					failed = append(failed, e.Name)
				}
			case "fix_outfit":
				staffMu.Lock()
				if x := staff.Employees[k]; x != nil {
					x.Outfit = "role"
					saveStaffLocked()
				}
				staffMu.Unlock()
				go applyEmployeeOutfitManual(k)
				done++
			case "outfit_none":
				staffMu.Lock()
				if x := staff.Employees[k]; x != nil {
					x.Outfit = "none"
					saveStaffLocked()
				}
				delete(staffDressed, k)
				delete(staffUniform, k)
				staffMu.Unlock()
				done++
			default:
				fail(w, 400, "do is fire, fix_outfit or outfit_none")
				return
			}
		}
		writeJSON(w, map[string]any{"ok": true, "done": done, "failed": failed, "message": fmt.Sprintf("%d done", done)})
	})
	mux.HandleFunc("POST /api/fw/employees/{key}", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Do  string `json:"do"`
			Pay *int   `json:"pay"`
			Cut *int   `json:"cut"`
		}
		var raw json.RawMessage
		_ = readJSON(r, &raw)
		_ = json.Unmarshal(raw, &in)
		key := r.PathValue("key")
		var msg string
		switch in.Do {
		case "directions": // (2.1.61) their location on your map, GPS to it, following them
			m, err := startLivePin(key)
			if err != nil {
				fail(w, 400, err.Error())
				return
			}
			msg = m
		case "set": // (2.1.61) pay, cut (what they make is never set by hand: 2.1.63)
			staffMu.Lock()
			x := staff.Employees[key]
			if x == nil || x.Status != "active" {
				staffMu.Unlock()
				fail(w, 400, "not an employee")
				return
			}
			if in.Pay != nil && *in.Pay >= 0 && x.Terms != "partner" {
				x.Pay = *in.Pay
			}
			if in.Cut != nil && *in.Cut >= 0 && *in.Cut <= 100 {
				x.Cut = *in.Cut
			}
			cp := *x
			saveStaffLocked()
			staffMu.Unlock()
			employmentMeta(key)
			msg = fmt.Sprintf("%s: makes $%d on an average day, pay $%d, cut %d%%", cp.Name, cp.makesADay(), cp.Pay, cp.Cut)
		case "fire":
			if !fireEmployee(key, "") {
				fail(w, 400, "not an employee")
				return
			}
			msg = "fired"
		case "edit": // (2.2.6) the whole job from the dashboard (the same as the in-game Edit NPC Job form)
			e, ok := employeeOf(key)
			if !ok || e.Status != "active" {
				fail(w, 400, "not an employee")
				return
			}
			var j struct {
				Role, Desc, Terms, Start, End, Work string
				Pay, Cut                            *int
				Manager, AllDay, Armed              *bool
				ManagerNotes                        *string `json:"manager_notes"`   // (2.2.10)
				CustomerFacing                      *bool   `json:"customer_facing"` // (2.2.11) the role's
			}
			_ = json.Unmarshal(raw, &j)
			ed := jobEdit{Role: j.Role, Desc: firstNonEmpty(j.Desc, e.Desc), Terms: j.Terms, Start: j.Start, End: j.End, Work: j.Work,
				Manager: e.Manager, AllDay: e.AllDay, Armed: e.Armed}
			if j.ManagerNotes != nil {
				ed.ManagerNotes, ed.NotesSet = *j.ManagerNotes, true
			}
			if j.CustomerFacing != nil {
				ed.Customer, ed.CustSet = *j.CustomerFacing, true
			}
			if j.Pay != nil {
				ed.Pay = strconv.Itoa(*j.Pay)
			}
			if j.Cut != nil {
				ed.Cut = strconv.Itoa(*j.Cut)
			}
			if j.Manager != nil {
				ed.Manager = *j.Manager
			}
			if j.AllDay != nil {
				ed.AllDay = *j.AllDay
			}
			if j.Armed != nil {
				ed.Armed = *j.Armed
			}
			editJob(e, ed)
			msg = "job saved"
		case "outfit": // (2.2.6) role | none | custom (what they wear now becomes theirs) | like:<key>
			e, ok := employeeOf(key)
			if !ok || e.Status != "active" {
				fail(w, 400, "not an employee")
				return
			}
			var j struct{ Mode string }
			_ = json.Unmarshal(raw, &j)
			switch {
			case j.Mode == "custom":
				n := npcSnapshot(key)
				items, err := listWorn(n.ID)
				if err != nil {
					fail(w, 400, "they need to be in the game near you to read what they're wearing")
					return
				}
				pieces := pieceItems(wornPieces(items))
				if len(pieces) == 0 {
					fail(w, 400, "no clothing read on them")
					return
				}
				staffMu.Lock()
				if x := staff.Employees[key]; x != nil {
					x.Outfit, x.Pieces, x.PiecesM = "custom", pieces, n.Male
				}
				saveStaffLocked()
				staffMu.Unlock()
				msg = fmt.Sprintf("%s's own outfit now (%d pieces): kept on them instead of the %s outfit", e.Name, len(pieces), e.Role)
			case j.Mode == "role" || j.Mode == "none" || strings.HasPrefix(j.Mode, "like:"):
				staffMu.Lock()
				if x := staff.Employees[key]; x != nil {
					x.Outfit = j.Mode
				}
				saveStaffLocked()
				staffMu.Unlock()
				msg = "outfit: " + j.Mode
				if j.Mode != "none" {
					msg = firstNonEmpty(applyEmployeeOutfitManual(key), msg)
				}
			default:
				fail(w, 400, "mode is role, none, custom or like:<key>")
				return
			}
		case "set_role_outfit":
			msg = setRoleOutfit(key)
		case "fix_outfit":
			staffMu.Lock()
			if x := staff.Employees[key]; x != nil {
				x.Outfit = "role"
				saveStaffLocked()
			}
			staffMu.Unlock()
			msg = firstNonEmpty(applyEmployeeOutfitManual(key), "done")
		default:
			fail(w, 400, "unknown")
			return
		}
		writeJSON(w, map[string]any{"ok": true, "message": msg})
	})
	// (2.2.11) what the player wrote about one of their places ("" clears it)
	mux.HandleFunc("POST /api/fw/workplaces", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Place string `json:"place"`
			Info  string `json:"info"`
		}
		if readJSON(r, &in) != nil || strings.TrimSpace(in.Place) == "" {
			fail(w, 400, "place is needed")
			return
		}
		setPlaceInfo(in.Place, in.Info)
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /api/fw/roles", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Role     string `json:"role"`
			Do       string `json:"do"`
			Managers bool   `json:"managers"`
			On       bool   `json:"on"` // (2.2.11) do:"customer_facing"
		}
		_ = readJSON(r, &in)
		staffMu.Lock()
		rk := strings.ToLower(strings.TrimSpace(in.Role))
		x := staff.Roles[rk]
		if x == nil {
			staffMu.Unlock()
			fail(w, 404, "no such role")
			return
		}
		if in.Do == "clear_outfit" {
			x.OutfitKey, x.OutfitMK, x.OutfitFrom, x.Pieces = "", "", "", nil
			x.MalePieces, x.FemalePieces = nil, nil
		}
		if in.Do == "clear_outfit_male" || in.Do == "clear_outfit_female" { // (2.2.38) one sex's uniform
			if in.Do == "clear_outfit_male" {
				x.MalePieces = nil
			} else {
				x.FemalePieces = nil
			}
			x.Pieces, x.PiecesMale = x.FemalePieces, false
			if len(x.MalePieces) > 0 {
				x.Pieces, x.PiecesMale = x.MalePieces, true
			}
			saveStaffLocked()
			staffMu.Unlock()
			writeJSON(w, map[string]any{"ok": true, "message": x.Name + ": uniform cleared"})
			return
		}
		if in.Do == "customer_facing" { // (2.2.11)
			x.CustomerFacing = in.On
			saveStaffLocked()
			staffMu.Unlock()
			writeJSON(w, map[string]any{"ok": true, "message": map[bool]string{true: x.Name + ": customer-facing", false: x.Name + ": not customer-facing"}[in.On]})
			return
		}
		// (2.2.6) the role's outfit on everyone in it ("everyone": on every employee, whatever their role);
		// managers keep their own look unless "managers too"
		var keys []string
		if in.Do == "apply_role" || in.Do == "apply_all" {
			if len(x.Pieces) == 0 && (in.Do == "apply_all" || x.OutfitKey == "") {
				staffMu.Unlock()
				fail(w, 400, "the role has no outfit yet: set it from someone wearing it")
				return
			}
			for _, e := range staff.Employees {
				if e.Status != "active" || (e.Manager && !in.Managers) {
					continue
				}
				if in.Do == "apply_role" && !strings.EqualFold(e.Role, x.Name) {
					continue
				}
				if in.Do == "apply_all" && !strings.EqualFold(e.Role, x.Name) {
					// everyone else gets this role's outfit as a copy of their own (their role keeps its outfit)
					e.Outfit, e.Pieces, e.PiecesM = "custom", append([]string(nil), x.Pieces...), x.PiecesMale
				} else {
					e.Outfit = "role"
				}
				keys = append(keys, e.Key)
			}
		}
		saveStaffLocked()
		staffMu.Unlock()
		for _, k := range keys {
			go applyEmployeeOutfit(k)
		}
		writeJSON(w, map[string]any{"ok": true, "message": fmt.Sprintf("%d put it on", len(keys))})
	})
}

// employmentMeta: the employment fields on their record (the dashboard's "Plugin data"), from the employee record.
func employmentMeta(key string) {
	staffMu.Lock()
	e, ok := staff.Employees[key]
	var cp Employee
	if ok {
		cp = *e
	}
	staffMu.Unlock()
	if !ok {
		return
	}
	_, _ = metaSet(key, "employment.employer", playerName(), true)
	_, _ = metaSet(key, "employment.role", cp.Role, true)
	_, _ = metaSet(key, "employment.pay", float64(cp.Pay), true)
	_, _ = metaSet(key, "employment.workplace", cp.WorkName, true)
	_, _ = metaSet(key, "employment.status", cp.Status, true)
	_, _ = metaSet(key, "employment.terms", cp.Terms, true)
}

// employeeRecord: their record, whatever its status.
func employeeRecord(id string) (Employee, bool) {
	loadStaff()
	k := npcKeyFor(id)
	if k == "" {
		k = id
	}
	staffMu.Lock()
	defer staffMu.Unlock()
	e, ok := staff.Employees[k]
	if !ok {
		return Employee{}, false
	}
	return *e, true
}

// jobOf / setJob: the occupation in their bio (and quick bio), what they say they do.
func jobOf(n NPC) string {
	if n.Bio != nil && n.Bio.Occupation != "" {
		return n.Bio.Occupation
	}
	if n.Quick != nil && n.Quick.Occupation != "" {
		return n.Quick.Occupation
	}
	return n.Occupation
}

func setJob(key, job string) {
	withNPC(key, func(x *NPC) {
		x.Occupation = job
		if x.Bio != nil {
			x.Bio.Occupation = job
		}
		if x.Quick != nil {
			x.Quick.Occupation = job
		}
	})
	saveNPCStore()
}

// afterJob: let go: their own clothes back on (or a fresh look of their own when theirs isn't known), their old job
// back in their bio (with what they used to do for the player noted), a home the job gave them put back, and the
// previous job in their employment data.
func afterJob(e Employee) {
	if e.Outfit != "none" && e.Outfit != "" {
		n := npcSnapshot(e.Key)
		if e.PrevOutfit != "" && sameModel(e.PrevOutfitMK, n.ModelKey) {
			_ = wearOutfit(e.Key, e.PrevOutfit, e.PrevOutfitMK)
		} else if s := currentWorld(); s != nil {
			if _, here := s.ped(n.ID); here {
				// (2.1.77) their own clothes back on with the clothes system (the old way respawned them as a new ped)
				if err := putOriginalBack(n.ID); err != nil {
					withNPC(e.Key, func(x *NPC) { x.Outfit, x.OutfitMK = "", "" })
				}
			} else {
				withNPC(e.Key, func(x *NPC) { x.Outfit, x.OutfitMK = "", "" })
			}
		}
	}
	prev := firstNonEmpty(e.PrevJob, "between jobs")
	setJob(e.Key, fmt.Sprintf("%s (used to work for %s as their %s at %s)", prev, playerName(), e.Role, e.WorkName))
	if e.HomeByJob {
		_, _ = resetHome(e.Key)
	}
	_, _ = metaSet(e.Key, "employment.previous_job", fmt.Sprintf("%s for %s at %s", e.Role, playerName(), e.WorkName), true)
	_, _ = metaSet(e.Key, "employment.role", "", true)
	_, _ = metaSet(e.Key, "employment.workplace", "", true)
}

// employeeStays (2.1.62): an employee on their hours, not your companion and not out on a visit: their workplace
// comes first. Their usual day, leaving by car after being let go, a meet-up: none of it takes them off it (they
// kept walking to their car and back to their spot instead of settling in).
func employeeStays(n NPC) (Employee, bool) {
	e, ok := employeeOf(n.Key)
	if !ok || e.WorkX == 0 && e.WorkY == 0 {
		return Employee{}, false
	}
	s := currentWorld()
	if s == nil || !e.onDuty(s) || n.Following || n.Guard || isCompanionNPC(n) {
		return Employee{}, false
	}
	if v := visitOf(e.Key); v != nil && v.State != "arrived" && v.State != "failed" {
		return Employee{}, false
	}
	return e, true
}

// occupationNow (2.1.62): what they do, for the bio in every prompt (texts, reactions, visits, memories): an
// employee's job for the player first (with what they did before); a former employee's says they used to.
func occupationNow(n NPC) string {
	occ := ""
	if n.Bio != nil {
		occ = n.Bio.Occupation
	}
	if e, ok := employeeByKey(n.Key); ok {
		now := fmt.Sprintf("%s for %s at %s", e.Role, playerName(), e.WorkName)
		if e.Desc != "" {
			now += " (" + e.Desc + ")"
		}
		if strings.Contains(strings.ToLower(occ), strings.ToLower(e.Role)) {
			return occ + ". Right now: " + now + "."
		}
		before := firstNonEmpty(e.PrevJob, occ)
		if before != "" {
			return now + ". Before this job: " + before + "."
		}
		return now + "."
	}
	return occ
}

// employeeByKey: the active record by NPC key alone (no NPC-store lock: safe from inside prompt building).
func employeeByKey(key string) (Employee, bool) {
	if key == "" {
		return Employee{}, false
	}
	loadStaff()
	staffMu.Lock()
	defer staffMu.Unlock()
	e, ok := staff.Employees[key]
	if !ok || e.Status != "active" {
		return Employee{}, false
	}
	return *e, true
}

func employeeRecordByKey(key string) (Employee, bool) {
	loadStaff()
	staffMu.Lock()
	defer staffMu.Unlock()
	e, ok := staff.Employees[key]
	if !ok {
		return Employee{}, false
	}
	return *e, true
}

// jobSection (2.1.64): their job for the player, as its own section of the bio, so it's in EVERY prompt that
// carries the bio (talking, texting, reactions, visits, the Game Master, memories): they kept forgetting.
func jobSection(n NPC) string {
	lines := employeeNoteKey(n.Key)
	if len(lines) == 0 {
		return ""
	}
	h := "### Your job (this is true now: you already work for " + playerName() + "; never act as if you're still waiting to be hired)\n"
	if _, ok := employeeByKey(n.Key); !ok {
		h = "### Your old job\n"
	}
	out := h + strings.TrimPrefix(strings.Join(lines, "\n"), "[JOB] ") + "\n"
	if e, ok := employeeByKey(n.Key); ok {
		if b := bizNoteStaff(n.Key, e.WorkName); b != "" { // (2.1.64) what's going on at work right now
			out += b + "\n"
		}
	}
	return out
}

// placeInfo (2.2.11): what the player wrote about a place of theirs ("" none).
//
// (2.2.38) "About the Place" is authoritative for the place itself, found by its identity, not only its exact name:
// by name first, then by where it is (any place written about within 60 m of this one).
func placeInfo(place string) string {
	k := strings.ToLower(strings.TrimSpace(place))
	staffMu.Lock()
	t := staff.PlaceInfo[k]
	staffMu.Unlock()
	if t != "" || k == "" {
		return t
	}
	x, y, ok := bizPlaceXY(place)
	if !ok {
		return ""
	}
	backfillPlaceInfoAt()
	return placeInfoAt(x, y)
}

// backfillPlaceInfoAt: places written about before 2.2.38 get their position (from the staff working there).
func backfillPlaceInfoAt() {
	staffMu.Lock()
	var miss []string
	for nk := range staff.PlaceInfo {
		if _, ok := staff.PlaceInfoAt[nk]; !ok {
			miss = append(miss, nk)
		}
	}
	staffMu.Unlock()
	for _, nk := range miss {
		if x, y, ok := bizPlaceXY(nk); ok {
			staffMu.Lock()
			if staff.PlaceInfoAt == nil {
				staff.PlaceInfoAt = map[string][2]float64{}
			}
			staff.PlaceInfoAt[nk] = [2]float64{x, y}
			saveStaffLocked()
			staffMu.Unlock()
		}
	}
}

// placeInfoAt: what the player wrote about the place at x, y (within 60 m).
func placeInfoAt(x, y float64) string {
	staffMu.Lock()
	defer staffMu.Unlock()
	best, bd := "", 60.0
	for nk, at := range staff.PlaceInfoAt {
		if d := math.Hypot(at[0]-x, at[1]-y); d < bd && staff.PlaceInfo[nk] != "" {
			best, bd = staff.PlaceInfo[nk], d
		}
	}
	return best
}

func setPlaceInfo(place, info string) {
	k := strings.ToLower(strings.TrimSpace(place))
	x, y, at := bizPlaceXY(place)
	staffMu.Lock()
	if staff.PlaceInfo == nil {
		staff.PlaceInfo = map[string]string{}
	}
	if staff.PlaceInfoAt == nil {
		staff.PlaceInfoAt = map[string][2]float64{}
	}
	if t := strings.TrimSpace(info); t == "" {
		delete(staff.PlaceInfo, k)
		delete(staff.PlaceInfoAt, k)
	} else {
		staff.PlaceInfo[k] = t
		if at {
			staff.PlaceInfoAt[k] = [2]float64{x, y}
		}
	}
	saveStaffLocked()
	staffMu.Unlock()
	docWrite("staff", "about "+place+": "+map[bool]string{true: "cleared", false: "saved"}[strings.TrimSpace(info) == ""])
}

// placeInfoNote (2.2.11): for anyone within 80 m of one of the player's places the player wrote about.
func placeInfoNote(n NPC) []string {
	s := currentWorld()
	if s == nil || n.ID == "" {
		return nil
	}
	p, ok := s.ped(n.ID)
	if !ok {
		return nil
	}
	var out []string
	for _, w := range workplaces() {
		if math.Hypot(p.X-w.X, p.Y-w.Y) > 80 {
			continue
		}
		if t := placeInfo(w.Name); t != "" {
			out = append(out, fmt.Sprintf("[PLACE] %s, one of %s's businesses, where you are. What it REALLY is (from %s; this overrides what its name or sign suggests): %s", w.Name, playerName(), playerName(), t))
		}
	}
	return out
}

// roleCustomerFacing (2.2.11): customers come up to people in this role.
func roleCustomerFacing(role string) bool {
	r, ok := staffRoleOf(role)
	return ok && r.CustomerFacing
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// (2.2.38) uniform lifecycle per employee body: not_configured, pending, applying, applied, failed, incompatible,
// rolled_back (dressing them took their face or hair, so it was taken off again).
type uniformState struct {
	State string    `json:"state"`
	Why   string    `json:"why,omitempty"`
	At    time.Time `json:"at"`
	Tries int       `json:"tries"`
}

// setUniformState: the result of putting the uniform on ("" = on, else why not).
func setUniformState(key, msg string) {
	staffMu.Lock()
	defer staffMu.Unlock()
	us := staffUniform[key]
	us.At, us.Why = time.Now(), msg
	switch {
	case msg == "":
		us.State, us.Tries = "applied", 0
		staffDressed[key] = true
	case strings.Contains(msg, "face or hair"):
		us.State = "incompatible"
	case strings.Contains(msg, "no outfit") || strings.Contains(msg, "no custom outfit"):
		us.State = "not_configured"
	default:
		us.State = "failed"
	}
	staffUniform[key] = us
}

// uniformStates: for the dashboard.
func uniformStates() map[string]uniformState {
	staffMu.Lock()
	defer staffMu.Unlock()
	out := map[string]uniformState{}
	for k, v := range staffUniform {
		out[k] = v
	}
	return out
}

// rolePiecesFor (2.2.38): the role's uniform for a man or a woman: their own if set, else the other one (made to
// fit by CopyOutfit's matching), else the one set before 2.2.38.
func rolePiecesFor(r StaffRole, male bool) []string {
	if male && len(r.MalePieces) > 0 {
		return r.MalePieces
	}
	if !male && len(r.FemalePieces) > 0 {
		return r.FemalePieces
	}
	if len(r.MalePieces) > 0 {
		return r.MalePieces
	}
	if len(r.FemalePieces) > 0 {
		return r.FemalePieces
	}
	return r.Pieces
}
