package main

import "testing"

func TestSplitDiaryReply(t *testing.T) {
	e, m, o, g := splitDiaryReply("Today was strange.\nI keep thinking about him.\n\nMOOD: uneasy\nOPINION: Jason can't be trusted with money\nGOAL: none")
	if e != "Today was strange.\nI keep thinking about him." || m != "uneasy" || o != "Jason can't be trusted with money" || g != "" {
		t.Fatalf("got %q %q %q %q", e, m, o, g)
	}
	e, m, _, _ = splitDiaryReply("Just a plain entry.")
	if e != "Just a plain entry." || m != "" {
		t.Fatalf("plain: %q %q", e, m)
	}
}

func TestIntelEngineRoleDefault(t *testing.T) {
	d, ok := roleDef("IntelEngine")
	if !ok || d.Default.Models[0].Name != "openai/gpt-oss-120b" || d.Default.Models[0].Temperature != 0.3 || d.Default.ReasoningEffort != "low" || d.Default.MaxTokens != 4096 || d.Default.TimeoutS != 60 || !d.Default.JSONOutput || d.Default.Retries != 1 {
		t.Fatalf("IntelEngine default: %+v", d.Default)
	}
	if !msgsAskJSON([]Msg{{Role: "user", Content: `Answer only JSON: {"a":1}`}}) || msgsAskJSON([]Msg{{Role: "user", Content: "Answer the number"}}) {
		t.Fatal("msgsAskJSON")
	}
}
