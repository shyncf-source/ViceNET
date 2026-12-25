package main

import (
	"strings"
	"testing"
)

func TestQuestTemplates(t *testing.T) {
	if len(questTemplates) != 32 {
		t.Fatalf("%d templates, want 32", len(questTemplates))
	}
	seen := map[string]bool{}
	for _, q := range questTemplates {
		if seen[q.ID] {
			t.Errorf("template id %s twice", q.ID)
		}
		seen[q.ID] = true
		if err := checkTemplateBlocks(q.Blocks); err != nil {
			t.Errorf("template %s: %v", q.ID, err)
		}
		if strings.TrimSpace(q.Seed) == "" || strings.TrimSpace(q.Name) == "" {
			t.Errorf("template %s: no name or seed", q.ID)
		}
	}
	for _, b := range questBlocks {
		if objHandlers[b.Type] == nil {
			t.Errorf("block %s has no objective handler", b.Type)
		}
	}
	if checkBlocks([]string{"DeliverItem", "AcquireItem"}) == nil {
		t.Error("DeliverItem before AcquireItem allowed")
	}
	if checkBlocks([]string{"GoToLocation"}) == nil {
		t.Error("one part allowed")
	}
	sh := &intelShape{Blocks: []string{"AcquireItem", "DeliverItem"}}
	if err := sh.check("```json\n{\"objectives\":[{\"type\":\"AcquireItem\"},{\"type\":\"DeliverItem\"}]}\n```"); err != nil {
		t.Errorf("right shape refused: %v", err)
	}
	if err := sh.check(`{"objectives":[{"type":"AcquireItem"},{"type":"GoToLocation"},{"type":"DeliverItem"}]}`); err == nil {
		t.Error("wrong shape passed")
	}
	if !strings.Contains(sh.promptText(), "exactly 2 steps") {
		t.Error("shape not in the prompt")
	}
	for i := 0; i < 20; i++ {
		if _, ok := randomTemplate(); !ok {
			t.Fatal("no random template")
		}
	}
}
