package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGameSlotsFromCatalogue(t *testing.T) {
	d := t.TempDir()
	cat := "# GTA VI clothing items\n# item\tcategory\tslots\tfits\tname\n" +
		"AAAA0001\tE1452659\t025DD593\tLJ\tT-shirts & shirts\n" +
		"AAAA0002\t5E5F46BD\t106D71BA\tJ\tHoodies\n" +
		"AAAA0003\t6F58734F\t022BD537\tJ\tJackets\n" +
		"AAAA0004\t983D1002\t025DD593 7B3AF719 1B69504D\tL\tDresses\n" +
		"AAAA0005\t53215604\t7B3AF719\tLJ\tPants & jeans\n"
	if err := os.WriteFile(filepath.Join(d, "clothing_catalogue.tsv"), []byte(cat), 0o644); err != nil {
		t.Fatal(err)
	}
	old := itemSlots
	itemSlots = map[string][]string{}
	defer func() { itemSlots = old }()
	if n := readSlotCatalogue(filepath.Join(d, "clothing_catalogue.tsv")); n != 5 {
		t.Fatalf("read %d", n)
	}
	slotOnce.Do(func() {})
	if s := itemSlots["AAAA0004"]; len(s) != 2 {
		t.Fatalf("1B69504D must be left out: %v", s)
	}
	// the game's slots decide: a dress (shirt+legs slots) replaces the shirt and the pants, not the jacket
	if !pieceConflicts("AAAA0004", "Dresses", "AAAA0001", "T-shirts & shirts") || !pieceConflicts("AAAA0004", "Dresses", "AAAA0005", "Pants & jeans") {
		t.Fatal("dress must replace shirt and pants")
	}
	if pieceConflicts("AAAA0004", "Dresses", "AAAA0003", "Jackets") || pieceConflicts("AAAA0002", "Hoodies", "AAAA0003", "Jackets") {
		t.Fatal("no shared slot: both stay on")
	}
	// unknown slots: the category rule
	if !pieceConflicts("BBBB0001", "Hoodies", "BBBB0002", "Sweatshirts") {
		t.Fatal("category fallback")
	}
}
