package main

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestJinja(t *testing.T) {
	cases := []struct {
		tpl  string
		vars map[string]any
		want string
	}{
		{"Hi {{ name }}!", map[string]any{"name": "Lucia"}, "Hi Lucia!"},
		{"{% if n > 2 %}big{% elif n == 2 %}two{% else %}small{% endif %}", map[string]any{"n": 2}, "two"},
		{"{% for x in xs %}{{ loop.index }}:{{ x }}{% if not loop.last %}, {% endif %}{% endfor %}", map[string]any{"xs": []string{"a", "b"}}, "1:a, 2:b"},
		{"{% set y = n * 3 + 1 %}{{ y }} {{ n / 2 }} {{ 7 % 3 }} {{ 7 // 2 }}", map[string]any{"n": 4}, "13 2.0 1 3"},
		{"{{ \"a\" ~ 1 }} {{ [1,2,3] | length }} {{ name | upper }} {{ missing | default(\"x\") }}", map[string]any{"name": "jo"}, "a1 3 JO x"},
		{"{{ m.k }} {{ m[\"k\"] }} {{ l[1] }} {{ l[-1] }}", map[string]any{"m": map[string]any{"k": "v"}, "l": []any{1, 2, 3}}, "v v 2 3"},
		{"{% if \"b\" in l and not (x or false) %}yes{% endif %}", map[string]any{"l": []any{"a", "b"}, "x": false}, "yes"},
		{"{{ 'q' if t else 'r' }}{# comment #}", map[string]any{"t": true}, "q"},
		{"A\n{% if true %}\n  B\n{% endif %}\nC", nil, "A\n  B\nC"},
		{"x {%- if true -%} y {%- endif -%} z", nil, "xyz"},
		{"{% for k, v in m %}{{ k }}={{ v }};{% endfor %}", map[string]any{"m": map[string]any{"b": 2, "a": 1}}, "a=1;b=2;"},
		{"{{ join(split(\"a,b\", \",\"), \"+\") }} {{ length(\"abc\") }} {{ x is defined }} {{ y is none }}", map[string]any{"x": 1}, "a+b 3 true true"},
		{"{% raw %}{{ not rendered }}{% endraw %}", nil, "{{ not rendered }}"},
	}
	for _, c := range cases {
		got, err := renderString("t", c.tpl, c.vars)
		if err != nil || got != c.want {
			t.Errorf("%q => %q (%v), want %q", c.tpl, got, err, c.want)
		}
	}
	for _, bad := range []string{"{% if x %}", "{{ x ", "{% for x %}{% endfor %}", "{{ nope(1) }}"} {
		if _, err := renderString("t", bad, nil); err == nil {
			t.Errorf("%q should fail", bad)
		}
	}
	// actors print as their name
	if got, _ := renderString("t", "{{ player }} / {{ player.name }}", map[string]any{"player": playerInfo()}); got != playerName()+" / "+playerName() {
		t.Errorf("player prints as %q", got)
	}
}

func TestYAMLRoundTrip(t *testing.T) {
	for _, a := range actionDefs {
		f := builtinFile(a)
		var back ActionFile
		if err := yamlDecode(yamlEncode(f), &back); err != nil {
			t.Fatalf("%s: %v\n%s", a.Name, err, yamlEncode(f))
		}
		if back.Name != f.Name || len(back.EligibilityRules) != len(f.EligibilityRules) || back.Executor.Type != "builtin" {
			t.Fatalf("%s round trip: %+v", a.Name, back)
		}
	}
	src := "name: x # comment\nlist:\n  - a\n  - 'b c'\n  - {k: 1, j: [x, \"y\"]}\ntext: |\n  line 1\n  line 2\nfold: >-\n  one\n  two\nnum: 1.5\nnested:\n  - name: n\n    vals:\n      - 1\n"
	v, err := yamlParse(src)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(v)
	want := `{"fold":"one two","list":["a","b c",{"j":["x","y"],"k":1}],"name":"x","nested":[{"name":"n","vals":[1]}],"num":1.5,"text":"line 1\nline 2\n"}`
	if string(b) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}
}

// The YAML eligibility rules of the built-in actions must say the same as the v1.1 Go rules.
func TestBuiltinRulesMatchGo(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 300; i++ {
		me := Ped{ID: strings.Repeat("e", 32), Human: true, HP: 200, Male: true, X: 2,
			Veh: rng.Intn(2) == 0, Combat: rng.Intn(3) == 0, Flee: rng.Intn(4) == 0, Ragdoll: rng.Intn(5) == 0, Scen: rng.Intn(3) == 0, Follower: false}
		peds := []Ped{me}
		if rng.Intn(2) == 0 {
			peds = append(peds, Ped{ID: strings.Repeat("f", 32), Human: true, HP: 200, X: 4})
		}
		s := snap(peds...)
		s.Player.Veh = rng.Intn(2) == 0
		s.Player.Wanted = rng.Intn(3)
		s.Player.Combat = rng.Intn(4) == 0
		if rng.Intn(4) == 0 {
			me.X = 10
			s.Peds[0] = me
		}
		setWorld(s)
		observeNPCs(s)
		police, follow, guard := rng.Intn(3) == 0, rng.Intn(3) == 0, rng.Intn(4) == 0
		withNPC(me.ID, func(n *NPC) {
			n.Police, n.Following, n.Guard = police, follow, guard && follow
			if rng.Intn(2) == 0 {
				n.Items = nil
			} else {
				n.Items = []string{"lighter"}
			}
		})
		n := npcSnapshot(me.ID)
		for _, a := range actionDefs {
			goRule := a.eligible(s.Peds[0], n, s)
			yaml, detail := evalRules(parseRuleDSL(builtinRules[a.Name]), me.ID)
			if goRule != yaml {
				t.Fatalf("%s: Go %v, YAML %v (%+v) npc %+v player %+v", a.Name, goRule, yaml, detail, n, s.Player)
			}
		}
	}
}

func TestTriggers(t *testing.T) {
	tr, err := parseTrigger(`name: t1
eventCriteria:
  - eventType: mod_event
    schemaConditions:
      - fieldPath: event_name
        operator: equals
        value: hello
        caseSensitive: false
      - fieldPath: num_arg
        operator: greater_equal
        value: 5
  - eventType: death
response:
  type: notification
  content: "{{ event_json.str_arg }} from {{ event_type }}"
audience: player
`)
	if err != nil {
		t.Fatal(err)
	}
	ev := func(typ string, data map[string]any) Event { return Event{Type: typ, Data: data, Time: time.Now()} }
	if !criteriaMatch(tr.EventCriteria, ev("mod_event", map[string]any{"event_name": "HELLO", "num_arg": 7})) {
		t.Error("should match mod_event")
	}
	if criteriaMatch(tr.EventCriteria, ev("mod_event", map[string]any{"event_name": "hello", "num_arg": 2})) {
		t.Error("num_arg 2 < 5")
	}
	if !criteriaMatch(tr.EventCriteria, ev("death", nil)) {
		t.Error("the second criteria (OR) should match death")
	}
	ops := []struct {
		op   string
		v, w any
		want bool
	}{{"contains", "big gun", "gun", true}, {"not_contains", "x", "y", true}, {"regex", "abc123", `\d+$`, true}, {"starts_with", "abc", "ab", true},
		{"length_greater", []any{1, 2}, 1, true}, {"has_field", "x", nil, true}, {"less_than", 3, 2, false}}
	for _, o := range ops {
		got := condMatch(SchemaCondition{FieldPath: "f", Operator: o.op, Value: o.w}, map[string]any{"f": jValue(o.v)})
		if got != o.want {
			t.Errorf("%s %v %v = %v", o.op, o.v, o.w, got)
		}
	}
	if _, err := parseTrigger("name: bad\neventCriteria:\n  eventType: no_such_event\nresponse:\n  type: notification\n  content: x\n"); err == nil {
		t.Error("unknown event types are rejected")
	}
	if len(triggerList()) < len(exampleTriggers) {
		t.Errorf("example triggers not loaded: %d %v", len(triggerList()), trigErrs)
	}
}

func TestPackages(t *testing.T) {
	p := Ped{ID: strings.Repeat("7", 32), Human: true, HP: 200}
	s := snap(p)
	setWorld(s)
	observeNPCs(s)
	for len(cmdCh) > 0 {
		<-cmdCh
	}
	updateConfig(func(c *Config) { c.TalkPackage = true; c.TalkPackageIdleS = 1 })
	applyTalkPackage(p.ID, "player")
	if !hasPackage(p.ID, TalkToPlayerPackage) || !strings.Contains(packageText(p.ID), "ENGAGED") {
		t.Fatal("talk package missing")
	}
	got := ""
	for len(cmdCh) > 0 && !strings.HasPrefix(got, "PKG") {
		got = <-cmdCh
	}
	if !strings.HasPrefix(got, "PKG\t"+p.ID+"\ttalk") {
		t.Fatalf("plugin command %q", got)
	}
	if v, _ := renderString("t", `{% if has_package(npc.UUID, "ViceNet_TalkToPlayerPackage") %}[ENGAGED]{% endif %}`, map[string]any{"npc": actorInfo(p.ID)}); v != "[ENGAGED]" {
		t.Fatalf("decorator: %q", v)
	}
	registerPackage(p.ID, "ModPkg", 90, 0, false, "hold", "", "test")
	if names := packageNames(p.ID); len(names) != 2 || names[0] != "ModPkg" {
		t.Fatalf("priority order: %v", names)
	}
	unregisterPackage(p.ID, "ModPkg")
	// expiry: drop the talk package after its idle time
	scheduleRemoval(p.ID, TalkToPlayerPackage, -time.Second)
	go runPackages()
	deadline := time.Now().Add(3 * time.Second)
	for hasPackage(p.ID, TalkToPlayerPackage) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if hasPackage(p.ID, TalkToPlayerPackage) {
		t.Fatal("not removed after idle time")
	}
}

func TestMemoryRecall(t *testing.T) {
	p := Ped{ID: strings.Repeat("9", 32), Human: true, HP: 200}
	s := snap(p)
	setWorld(s)
	observeNPCs(s)
	storeMemory(p.ID, "Jason gave me a lighter and asked about my cousin in the Keys.", MemoryOpts{Importance: 0.6, Emotion: "grateful", Actors: []string{"Jason"}})
	storeMemory(p.ID, "It rained all morning and the bus was late.", MemoryOpts{Importance: 0.3, Emotion: "bored"})
	storeMemory(p.ID, "A cop yelled at me for jaywalking downtown.", MemoryOpts{Importance: 0.5, Emotion: "annoyed"})
	r := recallExplain(p.ID, "do you still have that lighter I gave you?", 3, true)
	if len(r) != 3 || !strings.Contains(r[0].Content, "lighter") {
		t.Fatalf("%+v", r)
	}
	if r[0].Parts["semantic"] <= r[1].Parts["semantic"] {
		t.Fatalf("semantic score: %+v", r)
	}
	// segmentation: 5 events (2.1.28: the minimum), then closed by force -> one segment queued
	withNPC(p.ID, func(n *NPC) { n.History = append(n.History, Line{Speaker: "x", Text: "y"}) })
	updateConfig(func(c *Config) { c.MemorySummaries = true })
	for i := 0; i < 5; i++ {
		// (2.2.40) lines that matter (ordinary talk is short-term only and makes no memory)
		memoryObserve(Event{ID: int64(880000 + i), Type: "dialogue", Text: "line", Data: map[string]any{"dialogue": "I promise I'll pay you back the money"}, Originator: p.ID, Time: time.Now(), X: p.X, Y: p.Y, Z: p.Z})
	}
	closeSegments(true)
	// other tests leave their own segments queued (hand-overs, hands): this person's is the one checked
	found := false
	for !found {
		select {
		case sg := <-segQueue:
			if sg.Actor != memKey(p.ID) {
				continue
			}
			found = true
			if len(sg.Obs) != 5 {
				t.Fatalf("segment %+v", sg)
			}
		default:
			t.Fatal("no segment")
		}
	}
	if got := knowledgeFor(p.ID, "can you buck me some money"); len(got) == 0 {
		t.Fatal("BuckMe knowledge should apply")
	}
}

func TestAPI(t *testing.T) {
	mux := http.NewServeMux()
	apiV1(mux)
	webV2(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	call := func(method, path string, body any) (int, map[string]any) {
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		req, _ := http.NewRequest(method, srv.URL+path, bytes.NewReader(b))
		req.Header.Set("X-ViceNet-Mod", "TestMod")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		var raw json.RawMessage
		_ = json.NewDecoder(resp.Body).Decode(&raw)
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out
	}
	p := Ped{ID: strings.Repeat("4", 32), Human: true, HP: 200, X: 1}
	s := snap(p)
	setWorld(s)
	observeNPCs(s)
	if c, _ := call("POST", "/api/v1/mods/register", map[string]any{"name": "TestMod", "version": "1"}); c != 200 || !modLoaded("testmod") {
		t.Fatal("register mod")
	}
	if c, o := call("POST", "/api/v1/decorators", map[string]any{"name": "mod_heat", "mode": "value", "value": 42}); c != 200 {
		t.Fatal(o)
	}
	if _, o := call("POST", "/api/v1/templates/render", map[string]any{"template": "{{ mod_heat }} {{ decnpc(npc_id).name }} {{ is_plugin_loaded(\"TestMod\") }}", "vars": map[string]any{"npc_id": p.ID}}); !strings.HasPrefix(jString(o["text"]), "42 ") || !strings.HasSuffix(jString(o["text"]), " true") {
		t.Fatal(o)
	}
	if c, o := call("POST", "/api/v1/schemas", map[string]any{"eventType": "tm_bribe", "displayName": "Bribe", "fields": []any{map[string]any{"name": "amount", "type": "number", "required": true}},
		"formatTemplates": map[string]string{"compact": "{{ originator_name }} paid a bribe of ${{ data.amount }}"}}); c != 200 {
		t.Fatal(o)
	}
	if c, _ := call("POST", "/api/v1/events", map[string]any{"eventType": "tm_bribe", "data": map[string]any{}}); c != 400 {
		t.Fatal("missing required field should fail")
	}
	if c, o := call("POST", "/api/v1/events", map[string]any{"eventType": "tm_bribe", "data": map[string]any{"amount": 50}, "originator": p.ID, "shortLived": true}); c != 200 || !strings.Contains(jString(o["text"]), "bribe of $50") {
		t.Fatal(o)
	}
	if c, o := call("POST", "/api/v1/actions", map[string]any{"name": "TM_Dance", "description": "Dance for {{ player.name }}.", "callbackUrl": "http://127.0.0.1:9/x",
		"eligibilityRules": []any{map[string]any{"conditions": []any{map[string]any{"decoratorName": "is_in_vehicle", "arguments": []any{"currentActor"}, "comparisonOperator": "==", "expectedValue": false}}, "logicalOperator": "AND", "required": true}}}); c != 200 {
		t.Fatal(o)
	}
	found := false
	for _, a := range eligibleFor(p.ID) {
		if a.Name == "TM_Dance" && strings.Contains(renderDescription(a, p.ID), playerName()) {
			found = true
		}
	}
	if !found {
		t.Fatal("API action not eligible")
	}
	if c, o := call("POST", "/api/v1/packages", map[string]any{"actor": p.ID, "packageName": "TM_Pkg", "behaviour": "hold", "removeAfterSeconds": 30}); c != 200 || !hasPackage(p.ID, "TM_Pkg") {
		t.Fatal(o)
	}
	if c, o := call("POST", "/api/v1/triggers", map[string]any{"yaml": "name: tm_trig\neventCriteria:\n  eventType: tm_bribe\nresponse:\n  type: notification\n  content: bribed\n"}); c != 200 {
		t.Fatal(o)
	}
	if c, o := call("POST", "/api/v1/actors/"+p.ID+"/memories", map[string]any{"content": "Somebody paid me off.", "importance": 0.9}); c != 200 {
		t.Fatal(o)
	}
	if c, _ := call("GET", "/api/fw/overview", nil); c != 200 {
		t.Fatal("overview")
	}
	for _, path := range []string{"/api/fw/prompts", "/api/fw/assets", "/api/fw/npcs", "/api/fw/actions", "/api/fw/triggers", "/api/fw/memory", "/api/fw/whisper", "/api/fw/voice-samples", "/api/fw/packages", "/api/fw/bus", "/api/v1/decorators", "/api/v1/schemas"} {
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("%s: %v %v", path, err, resp.StatusCode)
		}
		resp.Body.Close()
	}
	if c, o := call("POST", "/api/fw/prompt/preview", map[string]any{"name": "dialogue_system"}); c != 200 {
		t.Fatal(o)
	}
}

func TestVoiceReference(t *testing.T) {
	n := NPC{Key: "pc:072B3FF4", GameVoice: 0x1234ABCD}
	if k, _ := referenceFor(n); k != "" {
		t.Fatal("no files yet")
	}
	pcm := &PCM{Rate: 24000, Data: make([]int16, 24000*3)}
	for i := range pcm.Data {
		pcm.Data[i] = int16((i * 37) % 2000)
	}
	dir := filepath.Join(voicesDir(), "game", "1234ABCD")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "a.wav"), makeWAV(pcm), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "b.wav"), makeWAV(resample(pcm, 22050)), 0o644)
	k, files := referenceFor(n)
	if k != "game:1234ABCD" || len(files) != 2 {
		t.Fatal(k, files)
	}
	wav, secs, err := referenceWAV(files, 15)
	if err != nil || secs < 6 || secs > 7 || len(wav) < 1000 {
		t.Fatal(err, secs)
	}
	_ = os.WriteFile(filepath.Join(voicesDir(), "npc", "pc_072B3FF4.wav"), makeWAV(pcm), 0o644)
	if k, _ := referenceFor(n); k != "npc:pc:072B3FF4" {
		t.Fatal("the character's own reference wins:", k)
	}
}

func TestPersistenceAndRelations(t *testing.T) {
	p := Ped{ID: strings.Repeat("5", 32), Human: true, HP: 200, X: 2, MK: "0123456789ABCDEF", Grp: int64(joaat("GANG_1"))}
	q := Ped{ID: strings.Repeat("6", 32), Human: true, HP: 200, X: 4, MK: "1111111111111111"}
	s := snap(p, q)
	setWorld(s)
	observeNPCs(s)
	// a bystander who chimes in once is not persisted
	bumpRelation(q.ID, "player", 1, 0.5, "")
	time.Sleep(50 * time.Millisecond)
	if isPersisted(q.ID) {
		t.Fatal("a one-line bystander must not become persistent")
	}
	if relationLevel(getRelation(q.ID, "player")) != "met once" {
		t.Fatal(relationLevel(getRelation(q.ID, "player")))
	}
	// giving the number persists them, once
	vn, err := persistNPC(p.ID, "gave their number")
	if err != nil || !strings.HasPrefix(vn, "vn-") {
		t.Fatal(vn, err)
	}
	vn2, _ := persistNPC(p.ID, "again")
	if vn2 != vn || len(personas()) != 1 {
		t.Fatalf("duplicate persist: %s %s %d", vn, vn2, len(personas()))
	}
	n := npcSnapshot(p.ID)
	if n.Key != "vn:"+vn || n.ModelKey != p.MK || n.VNID != vn {
		t.Fatalf("%+v", n)
	}
	// the next snapshot keeps the same record for that ped
	observeNPCs(s)
	if npcSnapshot(p.ID).Key != "vn:"+vn || len(personas()) != 1 {
		t.Fatal("re-observed as a new person")
	}
	info := actorInfo(p.ID)
	if info["relationshipGroup"] != "GANG_1" || info["vnId"] != vn || jString(info["relationshipGroupMeaning"]) == "" {
		t.Fatalf("%v", info)
	}
	if v, _ := renderString("t", `{{ get_relationship_group(npc.UUID) }}|{{ is_persisted(npc.UUID) }}|{{ get_persistent_id(npc.UUID) }}`, map[string]any{"npc": info}); v != "GANG_1|true|"+vn {
		t.Fatal(v)
	}
	// friendship grows; an acquaintance of a persistent NPC is persisted, nobody twice
	for i := 0; i < 14; i++ {
		bumpRelation(q.ID, p.ID, 1, 1, "")
		time.Sleep(time.Millisecond)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !isPersisted(q.ID) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !isPersisted(q.ID) || len(personas()) != 2 {
		t.Fatalf("acquaintance of a persistent NPC: %v %d %+v", isPersisted(q.ID), len(personas()), getRelation(q.ID, p.ID))
	}
	setContact(p.ID)
	if !hasContact(p.ID) || len(eligibleFor(p.ID)) == 0 {
		t.Fatal("contact")
	}
	for _, a := range eligibleFor(p.ID) {
		if a.Name == "GiveContactToPlayer" {
			t.Fatal("already has their number: the action shouldn't be offered")
		}
	}
	if tag := nameTag(p.ID); !strings.HasSuffix(tag, ", Gang Member") {
		t.Fatal(tag)
	}
	// location text
	li := locationOf(p.ID)
	if li.Country != "United States" || !strings.Contains(li.Text(), "Leonida") {
		t.Fatal(li.Text())
	}
}

func TestTodoEventsAndNativeGuard(t *testing.T) {
	mux := http.NewServeMux()
	api(mux)
	webTodo(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	get := func(path string) string {
		resp, err := http.Get(srv.URL + path)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("%s: %v", path, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	if b := strings.TrimSpace(get("/api/events")); !strings.HasPrefix(b, "[") {
		t.Fatalf("events must be a list, got %q", b)
	}
	var todo []TodoItem
	if err := json.Unmarshal([]byte(get("/api/fw/todo")), &todo); err != nil || len(todo) < 4 {
		t.Fatalf("todo: %v %d", err, len(todo))
	}
	if todo[0].ID != "llm" || todo[0].Provider == "" {
		t.Fatalf("first item: %+v", todo[0])
	}
	disableNative("45784518c096eba4", "native 0x45784518C096EBA4: faulted (0xC0000005)")
	disableNative("45784518C096EBA4", "again")
	n := 0
	for _, x := range C().DisabledNatives {
		if strings.EqualFold(x, "0x45784518C096EBA4") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("disabled natives: %v", C().DisabledNatives)
	}
	if m := nativeFaultRe.FindStringSubmatch("[12:00:01] native 0xEEBC537984918413: faulted (0xC0000005)"); m == nil || m[1] != "0xEEBC537984918413" {
		t.Fatal("fault line not parsed")
	}
}

func TestSpatialVoice(t *testing.T) {
	// live position stream: a speaker 2 m to the right of a north-facing camera, then 35 m away
	handleGameLine([]byte(`{"t":"spos","ms":1,"cam":{"x":0,"y":0,"z":0,"rz":0},"p":[{"id":"sp1","x":2,"y":0.1,"z":0}]}`))
	l, r, m := spatialFor("sp1", 1)
	if !(r > l*1.5) || m > 0.1 {
		t.Fatalf("near right: l=%.2f r=%.2f m=%.2f", l, r, m)
	}
	handleGameLine([]byte(`{"t":"spos","ms":2,"cam":{"x":0,"y":0,"z":0,"rz":0},"p":[{"id":"sp1","x":0,"y":35,"z":0}]}`))
	l2, r2, m2 := spatialFor("sp1", 1)
	if !(l2 < 0.15 && r2 < 0.15 && m2 > 0.5) || l2 < 0 {
		t.Fatalf("far: l=%.2f r=%.2f m=%.2f", l2, r2, m2)
	}
	handleGameLine([]byte(`{"t":"spos","ms":3,"cam":{"x":0,"y":0,"z":0,"rz":0},"p":[{"id":"sp1","x":0,"y":80,"z":0}]}`))
	if l3, r3, _ := spatialFor("sp1", 1); l3 != 0 || r3 != 0 {
		t.Fatalf("beyond hearing range should be silent: %.3f %.3f", l3, r3)
	}
	var mx spatialMixer
	in := make([]int16, 400)
	for i := range in {
		in[i] = 10000
	}
	out := make([]int16, 800)
	mx.mix(in, out, 1, 0.5, 0)
	if out[798] < 9000 || out[799] > 5500 {
		t.Fatalf("mix: %d %d", out[798], out[799])
	}
}

func TestPiper(t *testing.T) {
	u, err := piperVoiceURL("en_US-l2arctic-medium")
	if err != nil || u != "https://huggingface.co/rhasspy/piper-voices/resolve/v1.0.0/en/en_US/l2arctic/medium/en_US-l2arctic-medium.onnx" {
		t.Fatal(u, err)
	}
	if u, _ := piperVoiceURL("en_GB-northern_english_male-medium"); !strings.Contains(u, "/en/en_GB/northern_english_male/medium/") {
		t.Fatal(u)
	}
	// a fake piper: prints 0.1 s of raw audio and checks it got the speaker id
	bin := filepath.Join(piperDir(), "bin", "piper")
	_ = os.MkdirAll(filepath.Dir(bin), 0o755)
	_ = os.MkdirAll(filepath.Join(piperDir(), "voices"), 0o755)
	_ = os.WriteFile(bin, []byte("#!/bin/sh\ncat >/dev/null\necho \"$@\" > \"$(dirname \"$0\")/args\"\nhead -c 4410 /dev/zero\n"), 0o755)
	for _, m := range []string{"en_US-joe-medium", "en_US-amy-medium", "en_US-l2arctic-medium"} {
		_ = os.WriteFile(filepath.Join(piperDir(), "voices", m+".onnx"), []byte("x"), 0o644)
	}
	_ = os.WriteFile(filepath.Join(piperDir(), "voices", "en_US-joe-medium.onnx.json"), []byte(`{"audio":{"sample_rate":22050},"num_speakers":1}`), 0o644)
	_ = os.WriteFile(filepath.Join(piperDir(), "voices", "en_US-amy-medium.onnx.json"), []byte(`{"audio":{"sample_rate":22050},"num_speakers":1}`), 0o644)
	_ = os.WriteFile(filepath.Join(piperDir(), "voices", "en_US-l2arctic-medium.onnx.json"), []byte(`{"audio":{"sample_rate":22050},"num_speakers":24,"speaker_id_map":{"ABA":0,"EBVS":5}}`), 0o644)
	male := piperVoicePool(true)
	if len(male) < 3 || male[0] != "en_US-joe-medium" {
		t.Fatalf("male pool %v", male)
	}
	n := NPC{Key: "k1", Male: true, Appearance: Appearance{Heritage: "Cuban-American"}}
	v := piperAccentVoice(n)
	if !strings.HasPrefix(v, "en_US-l2arctic-medium#E") {
		t.Fatalf("accent voice %q", v)
	}
	pcm, err := piperSpeech("Hola, what's up?", "en_US-l2arctic-medium#EBVS")
	if err != nil || pcm.Rate != 22050 || len(pcm.Data) != 2205 {
		t.Fatalf("piper: %v %+v", err, pcm)
	}
	args, _ := os.ReadFile(filepath.Join(piperDir(), "bin", "args"))
	if !strings.Contains(string(args), "--speaker 5") {
		t.Fatalf("args %s", args)
	}
	if npcAccent(NPC{Appearance: Appearance{Description: "a Black man in his 40s"}}) != "" {
		t.Fatal("no Piper accent voice for Black American NPCs")
	}
}

func TestClosedCarsAndStoryPeds(t *testing.T) {
	no, yes := false, true
	s := &Snapshot{At: time.Now()}
	s.Peds = []Ped{{ID: "car1", X: 3, Human: true, Veh: true, Open: &no}, {ID: "bike1", X: 6, Human: true, Veh: true, Open: &yes}}
	worldMu.Lock()
	old := world
	world = s
	worldMu.Unlock()
	defer func() { worldMu.Lock(); world = old; worldMu.Unlock() }()
	if !sealedIn(s.Peds[0]) || sealedIn(s.Peds[1]) {
		t.Fatal("sealed")
	}
	cs := earshot(s, 8, "")
	if len(cs) != 2 || cs[0].ID != "bike1" {
		t.Fatalf("a closed car goes last: %v", cs)
	}
	s.Peds = s.Peds[:1]
	if id, why := selectTarget("hey you"); id != "" {
		t.Fatalf("nobody in a closed car should be addressed: %s (%s)", id, why)
	}
	s.Peds = []Ped{{ID: "story1", X: 2, Human: true, Prot: true}}
	n := len(cmdCh)
	sendCmd("ACT", "follow", "story1", noID, "")
	sendCmd("PKG", "story1", "talk", "player")
	if len(cmdCh) != n {
		t.Fatal("story characters must not get tasks or packages")
	}
	sendCmd("PKG", "story1", "clear", noID)
	if len(cmdCh) != n+1 {
		t.Fatal("clearing is allowed")
	}
	<-cmdCh
	if cleanKey(" Bearer sk-or-v1-abc\n\u200b") != "sk-or-v1-abc" {
		t.Fatal(cleanKey(" Bearer sk-or-v1-abc\n"))
	}
}

func TestConfigCopyIsDeep(t *testing.T) {
	updateConfig(func(c *Config) {
		for i := range c.Providers {
			if c.Providers[i].ID == "groq" {
				c.Providers[i].APIKey = "gsk_realkey_1234567890"
			}
		}
	})
	c := C()
	for i := range c.Providers {
		c.Providers[i].APIKey = mask(c.Providers[i].APIKey) // what the session log does with its copy
	}
	c.Roles["default"] = Role{Provider: "x"}
	p, _ := providerByID("groq")
	if p.APIKey != "gsk_realkey_1234567890" {
		t.Fatalf("masking a copy changed the real key: %q", p.APIKey)
	}
	if C().Roles["default"].Provider == "x" {
		t.Fatal("roles shared")
	}
	b, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(b), "gsk_realkey_1234567890") {
		t.Fatal("key not saved to config.json")
	}
	loadConfig(baseDir)
	if p, _ := providerByID("groq"); p.APIKey != "gsk_realkey_1234567890" {
		t.Fatal("key not kept across a restart")
	}
}

func TestGameVoiceFX(t *testing.T) {
	p := &PCM{Rate: 24000, Data: make([]int16, 24000)}
	for i := range p.Data {
		p.Data[i] = int16(12000 * math.Sin(float64(i)*2*math.Pi*220/24000))
	}
	for _, in := range []bool{false, true} {
		q := gameVoiceFX(p, in)
		if len(q.Data) < len(p.Data) || q.Rate != p.Rate {
			t.Fatal("length")
		}
		r := rms(q)
		if r < 600 || r > 12000 {
			t.Fatalf("level %.0f (indoors %v)", r, in)
		}
	}
	if gameVoiceFX(nil, false) != nil {
		t.Fatal("nil")
	}
}
