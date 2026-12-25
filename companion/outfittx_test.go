package main

import (
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// A stand-in for ViceNet.asi's CLOTHLS / CLOTHSET: one person's items (16 hex), the game's clothing-only list,
// kits the game refuses, and a kit that knocks their hair off (at once, or 2 s later).
type fakeWardrobe struct {
	mu        sync.Mutex
	items     map[string]bool // kit -> on
	cloth     map[string]bool // kits the game calls clothing
	refuse    map[string]bool
	clash     string // putting this on takes the hair off...
	clashLate bool   // ...2 s later instead of at once
	hair      string
	sets      int
}

func (f *fakeWardrobe) list() []string {
	var out []string
	for k := range f.items {
		out = append(out, "00000000"+k)
	}
	return out
}

func (f *fakeWardrobe) run(stop chan struct{}) {
	for {
		select {
		case <-stop:
			return
		case c := <-cmdCh:
			p := strings.Split(c, "\t")
			switch p[0] {
			case "CLOTHLS":
				f.mu.Lock()
				var cl []string
				for k := range f.items {
					if f.cloth[k] {
						cl = append(cl, "00000000"+k)
					}
				}
				b, _ := json.Marshal(map[string]any{"ok": true, "items": f.list(), "clothes": append([]string{}, cl...)})
				f.mu.Unlock()
				deliverReply(p[1], b)
			case "CLOTHSET":
				f.mu.Lock()
				f.sets++
				first := strings.HasPrefix(p[3], "first:")
				addS := strings.TrimPrefix(p[3], "first:")
				var bad []string
				if p[4] != "-" {
					for _, r := range strings.Split(p[4], ",") {
						delete(f.items, kitOf(r))
					}
				}
				if addS != "-" {
					for _, a := range strings.Split(addS, ",") {
						k := kitOf(a)
						switch {
						case f.refuse[k]:
							bad = append(bad, k)
						case first && k == f.hair:
							f.items[k] = true
							if f.items[f.clash] { // their body first: the clashing piece is the one left out
								delete(f.items, f.clash)
								bad = append(bad, f.clash)
							}
						default:
							f.items[k] = true
							if k == f.clash && !first {
								if f.clashLate {
									go func() { time.Sleep(2 * time.Second); f.mu.Lock(); delete(f.items, f.hair); f.mu.Unlock() }()
								} else {
									delete(f.items, f.hair)
								}
							}
						}
					}
				}
				b, _ := json.Marshal(map[string]any{"ok": true, "bad": bad})
				f.mu.Unlock()
				deliverReply(p[1], b)
			}
		}
	}
}

func newFakeWardrobe(pid string) (*fakeWardrobe, func()) {
	for len(cmdCh) > 0 {
		<-cmdCh
	}
	bodyMu.Lock()
	delete(bodyKits, pid)
	bodyMu.Unlock()
	f := &fakeWardrobe{
		items:  map[string]bool{"B0D10001": true, "B0D10002": true, "4A1R0001": true, "C1074EAA": true, "C10750BB": true},
		cloth:  map[string]bool{"C1074EAA": true, "C10750BB": true, "5C1A0001": true, "70B00001": true, "C1A50001": true},
		refuse: map[string]bool{},
		hair:   "4A1R0001",
	}
	stop := make(chan struct{})
	go f.run(stop)
	return f, func() { close(stop) }
}

func TestOutfitRejectedSkirtNotWorn(t *testing.T) {
	pid := "txped1"
	f, done := newFakeWardrobe(pid)
	defer done()
	f.refuse["5C1A0001"] = true
	r := outfitTx(pid, pid, "black skirt", "", []string{"5C1A0001"}, []string{"C10750BB"}, map[string]string{"5C1A0001": "Black Skirt"}, true)
	if r.Status != "rejected" || len(r.Applied) != 0 || len(r.Rejected) != 1 {
		t.Fatalf("a refused skirt: %+v", r)
	}
	if strings.Contains(strings.ToLower(wornNames(pid)), "skirt") {
		t.Fatalf("a refused skirt is never known as worn: %q", wornNames(pid))
	}
	if outfitErr(r) == nil || !strings.Contains(outfitResultLine(r), "couldn't put on") {
		t.Fatalf("the failure is reported: %v / %q", outfitErr(r), outfitResultLine(r))
	}
}

func TestOutfitPartiallyApplied(t *testing.T) {
	pid := "txped2"
	f, done := newFakeWardrobe(pid)
	defer done()
	f.refuse["5C1A0001"] = true
	r := outfitTx(pid, pid, "black skirt and white blouse", "", []string{"5C1A0001", "70B00001"}, nil,
		map[string]string{"5C1A0001": "Black Skirt", "70B00001": "White Blouse"}, true)
	if r.Status != "partially_applied" || strings.Join(r.Applied, ",") != "White Blouse" || strings.Join(r.Rejected, ",") != "Black Skirt" {
		t.Fatalf("blouse on, skirt refused: %+v", r)
	}
	if strings.Contains(outfitResultLine(r), "now wearing Black Skirt") {
		t.Fatal("the skirt is never claimed")
	}
}

func TestOutfitDelayedHairLossRepairedBeforeCommit(t *testing.T) {
	pid := "txped3"
	f, done := newFakeWardrobe(pid)
	defer done()
	f.clash, f.clashLate = "C1A50001", true
	r := outfitTx(pid, pid, "a jacket", "", []string{"C1A50001"}, nil, map[string]string{"C1A50001": "Jacket"}, true)
	f.mu.Lock()
	hair := f.items[f.hair]
	f.mu.Unlock()
	if !hair {
		t.Fatalf("their hair (lost 2 s after) is back before the result: %+v", r)
	}
	if r.Status == "applied" || len(r.Applied) != 0 || !r.IdentityPreserved {
		t.Fatalf("the piece that took the hair isn't reported as on, and their identity is kept: %+v", r)
	}
}

func TestOutfitOneOperationAtATime(t *testing.T) {
	pid := "txped4"
	_, done := newFakeWardrobe(pid)
	defer done()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); outfitTx(pid, pid, "blouse", "", []string{"70B00001"}, nil, nil, true) }()
	time.Sleep(300 * time.Millisecond)
	if !outfitBusy(pid) {
		t.Fatal("busy while an outfit operation runs (an automatic restore waits)")
	}
	wg.Wait()
	if outfitBusy(pid) {
		t.Fatal("released when it's done")
	}
}

func TestOutfitUnverifiedLeavesKnowledge(t *testing.T) {
	pid := "txped5"
	wornMu.Lock()
	worn[wornKey(pid)] = wornSet{Names: []string{"Old Jeans"}, At: time.Now()}
	wornMu.Unlock()
	for len(cmdCh) > 0 {
		<-cmdCh
	}
	// nothing answers: the reading fails
	r := outfitTx(pid, pid, "skirt", "", []string{"5C1A0001"}, nil, nil, true)
	if r.Status != "unverified" || r.ok() {
		t.Fatalf("no reading: unverified: %+v", r)
	}
	if wornNames(pid) != "Old Jeans" {
		t.Fatalf("what's known isn't overwritten by an unchecked change: %q", wornNames(pid))
	}
}

func TestSkirtNeverPants(t *testing.T) {
	old := baseDir
	baseDir = ".."
	defer func() { baseDir = old }()
	clothOnce, clothList, cmOnce, cmIndex = sync.Once{}, nil, sync.Once{}, nil // loaded again from the repo's catalogue
	if len(clothingItems()) == 0 {
		t.Skip("no catalogue")
	}
	for i := 0; i < 20; i++ {
		it, ok := findCloth("black skirt", false, nil)
		if !ok {
			t.Skip("no skirt in the catalogue")
		}
		if legNotSkirtRe.MatchString(strings.ToLower(it.Name+" "+it.Style)) || it.Category != "Skirts" {
			t.Fatalf("a skirt request got %s (%s)", it.Name, it.Category)
		}
	}
}

func TestLegacyChangeOutfitUnreachable(t *testing.T) {
	// the respawn-based changeOutfit must not be called by any normal clothing path
	if strings.Contains(srcOf(t, "actions.go")+srcOf(t, "outfits.go")+srcOf(t, "clothstyle.go")+srcOf(t, "outfitjudge.go"), "changeOutfit(") {
		t.Fatal("the legacy respawn-based changeOutfit is called again")
	}
}

func srcOf(t *testing.T, f string) string {
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
