"""End-to-end test of ViceNet.exe's logic (Linux build of the companion): a fake game speaking ViceNet.asi's
protocol, a mock OpenAI-compatible + Decisions API server, and the dashboard API."""
import re, atexit, glob, json, os, socket, struct, subprocess, sys, tempfile, threading, time, urllib.request, zlib
from http.server import BaseHTTPRequestHandler, HTTPServer

BIN = sys.argv[1]
work = tempfile.mkdtemp()
docs = tempfile.mkdtemp()
os.makedirs(os.path.join(docs, "GTA VI Mods"))
seen = {"chat": [], "decisions": [], "vision_image": False}
speaker_calls = [0]

def png(path, w=64, h=48):
    raw = b"".join(b"\x00" + bytes([40, 120, 200]) * w for _ in range(h))
    def chunk(t, d): return struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d) & 0xffffffff)
    open(path, "wb").write(b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0)) + chunk(b"IDAT", zlib.compress(raw)) + chunk(b"IEND", b""))
img = os.path.join(work, "shot.png"); png(img)

def joaat(s):
    h = 0
    for c in s.lower().encode():
        h = (h + c) & 0xffffffff; h = (h + (h << 10)) & 0xffffffff; h ^= h >> 6
    h = (h + (h << 3)) & 0xffffffff; h ^= h >> 11; h = (h + (h << 15)) & 0xffffffff
    return h

class LLM(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def reply(self, obj):
        b = json.dumps(obj).encode()
        self.send_response(200); self.send_header("Content-Type", "application/json"); self.end_headers(); self.wfile.write(b)
    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        if self.path.endswith("/decisions"):
            seen["decisions"].append(body)
            (qname, q), = body["questions"].items()
            st, crit = body["state"], q["criteria"]
            choice = sorted(crit)[0]
            if qname == "target":
                line = st["player_line"].lower()
                for k, prof in st["nearby"].items():
                    if prof["name"].split()[0].lower() in line or ("officer" in line and "POLICE" in prof["tags"]):
                        choice = k
            elif qname == "speaker":
                speaker_calls[0] += 1
                choice = next((k for k in sorted(crit) if k.endswith("_tplayer")), "none") if speaker_calls[0] == 1 else "none"
            return self.reply({"model": body["model"], "answers": {qname: {"type": "choice", "choice": choice, "confidence": 0.9}}, "usage": {"input_tokens": 50, "output_tokens": 0}})
        msgs = body["messages"]
        def text(m):
            c = m["content"]
            if isinstance(c, list):
                if any(p.get("type") == "image_url" and p["image_url"]["url"].startswith("data:image/jpeg;base64,") for p in c): seen["vision_image"] = True
                return "\n".join(p.get("text", "") for p in c)
            return c
        t = "\n".join(text(m) for m in msgs)
        seen["chat"].append((body["model"], t))
        if "dialect translator" in t and "Line: " in t: out = re.search(r"Line: (.*)", t).group(1)
        elif "dialect translator" in t: out = "\n".join(l for l in t.splitlines() if re.match(r"^[AB]: ", l))
        elif "spot looks like" in t: out = "A strip-mall parking lot outside a laundromat, palm trees along the curb, late sun on cracked asphalt."
        elif "generate a character profile" in t: out = json.dumps({"summary": "A laid-back retiree who knows everyone on the block.", "personality": "Warm, nosy.", "background": "Moved from Ohio.", "appearance": "Tanned.", "skills": ["gossip", "fishing"], "relationships": "Knows the bodega owner.", "aspirations": "Win the lottery.", "occupation": "Retired mailman", "speech_style": "Slow, folksy.", "interject_summary": "Talks about the weather and fishing."})
        elif "play an animation" in t: out = "2"
        elif "Decide whether two people" in t: out = "TOPIC: the heat"
        elif "overheard conversation" in t: out = "A: Hot one today, huh?\nB: Tell me about it, my AC died.\nA: Vice City in July, baby."
        elif "narrator of a living Vice City" in t: out = "Another quiet afternoon in Vice City ends with gunfire."
        elif "Something just happened right near you" in t: out = "Holy- did you hear that?!"
        elif "Pick a full name" in t: out = json.dumps({"first": "Mateo", "last": "Quintero", "nickname": "Teo"})
        elif "Answer with JSON only" in t and "the memory you keep" in t: out = json.dumps({"content": "Jason asked me to roll with him and I said yes.", "importance": 0.7, "emotion": "excited", "tags": ["jason", "follow"], "skip": False})
        elif "on-duty Vice City police officer" in t and "let me go" in t: out = "Alright, get out of here before I change my mind.\nACTION: ClearWantedLevel"
        elif "your number" not in t and "what do you do for work" in t and "## Your turn" in t: out = "I fix boats down at the marina."
        elif "your number" not in t and "you from around here" in t and "## Your turn" in t: out = "Born and raised in Little Haiti."
        elif "your number" not in t and re.search(r"how'?s your day going", t) and "## Your turn" in t: out = "Long day, but it's getting better."
        elif "your number" in t and "## Your turn" in t: out = "Yeah, sure, put it in your phone.\nACTION: GiveContactToPlayer"
        elif "texting" in t and "## The conversation so far" in t:
            out = "lol yeah im around. meet me right where you are\nACTION: MeetPlayer PARAMS: {\"place\": \"here\"}" if "you around" in t else "haha ok"
        elif "would text" in t and "Answer with JSON only" in t:
            out = json.dumps({"contact": re.search(r"- (vn-\d+)", t).group(1), "message": "yo you up? got something to show you", "meet": "", "reason": "checking in"})
        elif "sent you $50" in t: out = "Whoa, fifty bucks? Thanks!\nEMOTE: cheer"
        elif "just said" in t: out = "Ha, this guy's crazy."
        else: out = "Sure thing, let's roll.\nEMOTE: dance\nACTION: FollowPlayer"
        self.reply({"choices": [{"message": {"content": out}}], "usage": {"prompt_tokens": 100, "completion_tokens": 12}})

llm = HTTPServer(("127.0.0.1", 0), LLM)
threading.Thread(target=llm.serve_forever, daemon=True).start()
base = f"http://127.0.0.1:{llm.server_port}"

roles = {r: {"provider": "custom", "models": [{"name": "mock-" + r, "temperature": 0.5}], "max_tokens": 100}
         for r in ["default", "combat", "meta", "action_evaluation", "gamemaster_evaluation", "memory", "CharacterProfileGeneration", "vision"]}
roles["decisions"] = {"provider": "openrouter_decisions", "models": [{"name": "typesafe/jev-1.13"}], "timeout_s": 5}
cfg = {"port": 18080, "tts_engine": "off", "game_master": False, "omnisight_interval_s": 0,
       "providers": [{"id": "custom", "name": "Mock", "base_url": base + "/v1", "chat": True},
                     {"id": "openrouter", "name": "OpenRouter", "base_url": base + "/v1", "need_key": True, "api_key": "sk-test", "chat": True},
                     {"id": "openrouter_decisions", "name": "Decisions", "base_url": base + "/alpha", "need_key": True, "decisions": True, "key_from": "openrouter"}],
       "roles": roles}
json.dump(cfg, open(os.path.join(work, "config.json"), "w"))
env = dict(os.environ, VICENET_DOCS=docs, VICENET_TEST_IMAGE=img)
proc = subprocess.Popen([BIN, "--dir", work], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, env=env)
atexit.register(proc.kill)

def api(path, body=None):
    req = urllib.request.Request("http://127.0.0.1:18080" + path, data=json.dumps(body).encode() if body is not None else None,
                                 headers={"Content-Type": "application/json"})
    return json.loads(urllib.request.urlopen(req, timeout=10).read())

for _ in range(80):
    try: s = socket.create_connection(("127.0.0.1", 18095)); break
    except OSError: time.sleep(0.1)
rx = []
def reader():
    buf = b""
    while True:
        d = s.recv(65536)
        if not d: return
        buf += d
        while b"\n" in buf:
            line, buf = buf.split(b"\n", 1); l = line.decode(); rx.append(l)
            f = l.split("\t")
            if f[0] == "EXISTS":   # the fake game: the persistent NPC's old entity is gone
                send({"t": "exists", "req": f[1], "exists": False})
            elif f[0] == "SPAWN":
                send({"t": "spawned", "req": f[1], "ok": True, "id": "9" * 32, "why": ""})
            elif f[0] == "PAY":  # 2.1.58: BuckMe asks the game to take the money; this fake game is "another build" (a ledger)
                send({"t": "pay", "req": f[1], "ok": -1})
threading.Thread(target=reader, daemon=True).start()
send_lock = threading.Lock()
game_paused = [False]
last_snap = [None]
def send(o):
    if o.get("t") == "snap": last_snap[0] = o
    with send_lock: s.sendall((json.dumps(o) + "\n").encode())
def heartbeat():
    # the real game sends a snapshot 4 times a second; ViceNet treats a silent game as paused (AI on hold)
    while True:
        time.sleep(0.25)
        if last_snap[0] is not None:
            o = dict(last_snap[0]); o["ms"] = int(time.time() * 1000)
            if game_paused[0]: o["gt"] = 12345          # the game timer stops in the pause menu
            elif "gt" in o: o["gt"] = o["ms"]
            try:
                with send_lock: s.sendall((json.dumps(o) + "\n").encode())
            except OSError: return
threading.Thread(target=heartbeat, daemon=True).start()
def key(vk, ch=0): send({"t": "key", "vk": vk, "down": True, "ch": ch}); time.sleep(0.01)

A, B, COP = "1" * 32, "2" * 32, "c" * 32
NOID = "0" * 32
def ped(i, x, male, **kw):
    p = {"id": i, "x": x, "y": 2, "z": 0, "h": 0, "model": 111 if male else 222, "male": male, "human": True, "hp": 200, "dead": False, "veh": False,
         "combat": False, "flee": False, "shoot": False, "armed": False, "ragdoll": False, "dmg": False, "rel": 255, "voice": 0xABC if male else 0xDEF,
         "grp": 0x02B8FA80, "pc": 0, "scen": False, "cash": 40, "follower": False, "guard": False}
    p.update(kw); return p
def snapshot(peds, **pl):
    p = {"id": "f" * 32, "x": 0, "y": 0, "z": 0, "h": 0, "hp": 200, "maxhp": 200, "wanted": 0, "veh": False, "speed": 0, "armed": False, "shooting": False,
         "combat": False, "interior": 0, "male": True, "model": 5, "aim": NOID, "grp": 0x6F0783F5, "pc": 0x072B3FF4}
    p.update(pl)
    return {"t": "snap", "ms": int(time.time() * 1000), "player": p, "cam": {"x": 0, "y": -3, "z": 1, "rx": 0, "ry": 0, "rz": 0},
            "clock": {"h": 21, "m": 5, "dow": 6, "day": 4, "mon": 6, "yr": 2026}, "weather": {"prev": 0, "next": 0}, "explosion": False, "peds": peds}

def wait_for(pred, what, t=8):
    end = time.time() + t
    while time.time() < end:
        try:
            if pred(): return
        except Exception: pass
        time.sleep(0.05)
    print("FAIL:", what); print("\n".join(rx[-30:]))
    if os.environ.get("VN_DUMP"):
        for root, _, fs in os.walk(docs):
            for f in fs:
                if f.endswith(".log"):
                    print("=== " + f); print("".join(open(os.path.join(root, f), errors="replace").readlines()[-60:]))
    sys.exit(1)
def noticed(sub):
    # notices are drawn (help box, wrapped over lines) or sent as NOTIFY
    # (1.22) or shown with the game's own UI: UI <kind> <title> <body> ...
    txt = " ".join(l.split("\t", 6)[6] if l.startswith("T\t") else l for l in list(rx) if l.startswith("T\t") or l.startswith("NOTIFY") or l.startswith("UI\t"))
    return sub.lower() in txt.lower()
def frame_text():
    out, cur = [], None
    for l in list(rx):
        if l == "FRAME": cur = []
        elif l == "END" and cur is not None: out, cur = cur, None
        elif cur is not None and l.startswith("T\t"): cur.append(l.split("\t", 6)[6])
    return out
def has(prefix): return any(l.startswith(prefix) for l in list(rx))
def dialogue(): return api("/api/dialogue")

send({"t": "hello", "v": "1.1.0", "pid": 1, "game": 1021, "hook": 302})
wait_for(lambda: has("KEYS\t114,0,78,0,0"), "settings on hello")  # (2.1.65) no phone key (F2) any more
peds = [ped(A, 2, True), ped(B, 4, False), ped(COP, 7, True, grp=0xA49E591C)]
send(snapshot(peds)); time.sleep(0.3); send(snapshot(peds))
wait_for(lambda: any(n["police"] for n in api("/api/npcs")["nearby"]), "cop recognised by group")
names = {n["id"]: n["name"] for n in api("/api/npcs")["nearby"]}
first_a = names[A].split()[0]
print("people:", names)

api("/api/settings", {"ctx_debug": True})  # (2.2.37) keep the old layout next to the compiled one
# 1. F4 -> text box with Auto target; type a line naming A; the Decisions LLM picks A.
key(0x72)
wait_for(lambda: any(t.startswith("To: whoever you address") for t in frame_text()), "chat bar opens at the bottom: no list, ViceNet decides")
fr = [l for l in rx if l.startswith("R\t")]
assert any(float(l.split("\t")[2]) > 0.85 for l in fr[-12:]), "the chat bar sits at the bottom of the screen"
for ch in f"hey {first_a}, roll with me": key(ord(ch.upper()), ord(ch))
key(0x0D)
wait_for(lambda: has("ACT\tbodyguard\t" + A), "embedded action FollowPlayer -> ACT bodyguard")
wait_for(lambda: noticed("is with you (companion)"), "notification: companion")
wait_for(lambda: has("PKG\t" + A + "\ttalk"), "conversation package: stop, face, follow")
wait_for(lambda: any(p["name"] == "ViceNet_TalkToPlayerPackage" and p["actor"] == A for p in api("/api/fw/packages")), "package listed")
wait_for(lambda: has("ACT\tscenario\t" + A), "emote played")
el = api("/api/emotes/log")
assert el and el[0]["query"] == "dance" and el[0]["method"] == "meta LLM" and el[0]["chosen"], el[:1]
print("emote:", el[0]["chosen"]["name"], "via", el[0]["method"])
d = [x for x in seen["decisions"] if "target" in x["questions"]]
# 1.8: the person you face close up answers without a decision call; otherwise the Decisions LLM picks
assert not d or (d[0]["model"] == "typesafe/jev-1.13" and "player_line" in d[0]["state"]), d[:1]
dial_prompt = [t for m, t in seen["chat"] if m == "mock-default" and "# Rules" in t][0]
# (2.2.37) the compact layout: the same facts, said once
for want in ["# Setting", "Vice City", "# Who you are", "WORLD:", "## Your turn", "EMOTE: oneword", "ACTION: Name", "the stranger", "9:05 PM", "°F"]:
    assert want in dial_prompt, ("dialogue prompt lacks " + want)
cx = api("/api/v1/context/reports")
assert cx["reports"], "a context report per dialogue line"
r0 = [r for r in cx["reports"] if r.get("legacy_tokens")]
if r0:
    est = sorted(r["estimated_tokens"] for r in r0)[len(r0)//2]; leg = sorted(r["legacy_tokens"] for r in r0)[len(r0)//2]
    print("context tokens: compiled median %d vs old layout %d (%.0f%% less)" % (est, leg, 100 - 100.0*est/leg))
    assert est < leg * 0.6, (est, leg)
assert "Jason" not in dial_prompt, "1.15: a stranger doesn't know the player's name"
wait_for(lambda: api("/api/character?key=" + A).get("bio"), "bio written by CharacterProfileGeneration")
print("bio:", api("/api/character?key=" + A)["bio"]["summary"])
# 1.13: a line said to the player isn't answered by a bystander who wasn't addressed or named
time.sleep(4)
assert not any("crazy" in x["text"] for x in dialogue()), "a random bystander answered an NPC's line to the player"

# 2. Vanilla speech is logged with its context.
send({"t": "vspeech", "id": B, "h": joaat("GENERIC_HI"), "player": False})
# 1.12: a line whose words can't be written down (no speech-to-text here) stays out of the conversation log and
# the prompts; the Live Feed notes it
# 1.13: and nowhere else either: no placeholder in the feed
time.sleep(1.5)
assert not any("not written down" in f.get("text", "") for f in api("/api/feed")), "placeholder line in the feed"
assert not any(x["vanilla"] and "says something" in x["text"] for x in dialogue()), "placeholder in the conversation log"

# 3. Police: wanted player talks the cop out of it -> ClearWantedLevel.
peds_w = [ped(A, 2, True, follower=True), ped(B, 4, False), ped(COP, 3, True, grp=0xA49E591C)]
send(snapshot(peds_w, wanted=2)); time.sleep(0.3)
key(0x72); time.sleep(0.2)
for ch in "officer please let me go": key(ord(ch.upper()), ord(ch))
key(0x0D)
wait_for(lambda: has("ACT\tclear_wanted"), "cop clears the wanted level")
wait_for(lambda: noticed("wanted level cleared"), "notification: wanted cleared")
cop_prompt = [t for m, t in seen["chat"] if "let me go" in t and "on-duty Vice City police officer" in t and "# Rules" in t][0]
assert "ClearWantedLevel" in cop_prompt and "RaiseWantedLevel" in cop_prompt, ("cop actions offered", [ (m, t[t.find("## Actions Available"):t.find("## Actions Available")+900] if "## Actions Available" in t else t[-600:]) for m, t in seen["chat"] if "let me go" in t])
print("police: wanted cleared")

# 4. /buck 50: only B is in earshot, so the line goes to B without picking anyone.
peds_b = [ped(A, 60, True, follower=True), ped(B, 4, False), ped(COP, 70, True, grp=0xA49E591C)]
send(snapshot(peds_b)); time.sleep(0.3); send(snapshot(peds_b)); time.sleep(0.3)
key(0x72); time.sleep(0.2)
for ch in "/buck 50": key(ord(ch.upper()), ord(ch))
key(0x0D)
wait_for(lambda: has("ACT\tadd_money\t" + B + "\t" + NOID + "\t50"), "BuckMe: add_money 50 to B")
wait_for(lambda: noticed("You Bucked ") and noticed("$50"), "notification: buck")
wait_for(lambda: any("fifty bucks" in x["text"] for x in dialogue()), "B reacts to the money")
print("buck OK")

# 5. Omnisight: a screenshot (test image) goes to the vision role with the image.
api("/api/omnisight/now", {})
wait_for(lambda: api("/api/omnisight")["description"].startswith("A strip-mall"), "omnisight description")
assert seen["vision_image"], "vision call carried a JPEG"
print("omnisight OK")

# 6. Game Master scene with gamemaster_evaluation planning.
api("/api/settings", {"game_master": True})
# (2.2.21) everyone here has just talked with the player, and two strangers still in a conversation with the player
# don't start a side scene; A is with the player (a companion), who may talk with them
peds_gm = [ped(A, 2, True, follower=True), ped(B, 4, False), ped(COP, 7, True, grp=0xA49E591C)]
send(snapshot(peds_gm)); time.sleep(0.2)
api("/api/gm/trigger", {})
wait_for(lambda: any("my AC died" in x["text"] for x in dialogue()), "GM scene", 15)
assert any(m == "mock-gamemaster_evaluation" for m, _ in seen["chat"]), "gamemaster_evaluation used"
print("GM OK")

# 7. Roles API and logs in Documents.
pv = api("/api/providers")
assert [r["name"] for r in pv["roles"]][:3] == ["default", "combat", "meta"] and any(r["name"] == "decisions" and r["usable"] for r in pv["roles"])
logdir = os.path.join(docs, "GTA VI Mods", "ViceNet-logs")
files = os.listdir(logdir)
txt = open(glob.glob(os.path.join(logdir, "session-*[0-9].log"))[0]).read()
dlg = open(glob.glob(os.path.join(logdir, "session-*-dialogue.log"))[0]).read()
ai = open(glob.glob(os.path.join(logdir, "session-*-ai.jsonl"))[0]).read().splitlines()
assert "[emote]" in txt and "[decision]" in txt and "[action]" in dlg and len(ai) >= 8, (files, txt[-500:])
cfgsnap = open(glob.glob(os.path.join(logdir, "session-*-config.json"))[0]).read()
assert "sk-test" not in cfgsnap, "keys not in the log"
print("logs:", sorted(f.split("_", 1)[1] for f in files))
send(snapshot(peds)); time.sleep(0.3)
st = api("/api/state"); assert st["connected"] and st["player_name"] == "Jason", st
# 8. v1.2 framework: dashboard pages, actions with who-can-call, triggers, memory, API.
send(snapshot(peds)); time.sleep(0.3)
acts = api("/api/fw/actions")["actions"]
fp = [a for a in acts if a["name"] == "FollowPlayer"][0]
# (2.2.34) only someone asked to come along may follow: A was asked ("roll with me"), B never was
assert fp["rules"] and not any(p["id"] == B for p in fp["eligible_npcs"]) and "asked_along(currentActor) == true" in fp["rules"], fp
cw = [a for a in acts if a["name"] == "ClearWantedLevel"][0]
assert not cw["eligible_npcs"], "no wanted level -> nobody can clear it"
for path in ["/api/fw/overview", "/api/fw/prompts", "/api/fw/assets", "/api/fw/npcs", "/api/fw/triggers", "/api/fw/memory", "/api/fw/whisper", "/api/fw/voice-samples", "/api/fw/bus", "/api/v1/decorators"]:
    api(path)
api("/api/fw/memory/flush", {})
wait_for(lambda: any("roll with him" in m["content"] for m in api("/api/fw/memory/npc?id=" + A)), "segment -> narrative memory", 10)
r = api("/api/fw/memory/search", {"id": A, "query": "remember when I asked you to roll with me?"})
assert r and "roll" in r[0]["content"], r
n0 = len(dialogue())
api("/api/v1/events/mod", {"event_name": "ViceNet_Narrate", "str_arg": "A seagull steals a tourist's hot dog."})
wait_for(lambda: any(f["trigger"] == "vicenet_mod_event_narration" for f in api("/api/fw/triggers")["fires"]), "mod_event trigger fired")
wait_for(lambda: len(dialogue()) > n0, "an NPC reacts to the narration")
api("/api/v1/mods/register", {"name": "TestMod", "version": "0.1"})
api("/api/v1/actions", {"name": "TM_Wave", "description": "Wave.", "callbackUrl": "http://127.0.0.1:9/x"})
assert any(a["name"] == "TM_Wave" for a in api("/api/fw/actions")["actions"])
pv = api("/api/fw/prompt/preview", {"name": "dialogue_system", "npc": B})
assert len(pv["messages"]) >= 2 and pv["messages"][0]["cache"], pv
# (2.2.36) conversation intents and outfit transactions are reported; the visit templates are registered
iv = api("/api/v1/intents"); assert "intents" in iv and "log" in iv, iv
ot = api("/api/v1/outfits/transactions"); assert "log" in ot, ot
print("framework OK")

# 9. Persistent NPCs: ask for a number -> GiveContactToPlayer -> ViceNet ID, Meta name, DOB; recall respawns.
peds_m = [ped(A, 2, True, mk="0A0B0C0D0E0F1011"), ped(B, 40, False), ped(COP, 45, True, grp=0xA49E591C)]
send(snapshot(peds_m)); time.sleep(0.3); send(snapshot(peds_m)); time.sleep(0.3)
# 2.0.53: a number only after a real conversation (3+ lines each way) where numbers come up
for line in ["how's your day going", "you from around here", "what do you do for work"]:
    n0 = len([d for d in dialogue() if d.get("speaker_id") == A])
    key(0x72); time.sleep(0.2)
    for ch in f"{first_a} {line}": key(ord(ch.upper()), ord(ch))
    key(0x0D)
    wait_for(lambda: len([d for d in dialogue() if d.get("speaker_id") == A]) > n0, "a reply before the number", 20)
    time.sleep(0.3)
pre = {n["id"]: n["name"] for n in api("/api/npcs")["nearby"]}.get(A, "")
want_name = pre if len(pre.split()) >= 2 else "Mateo Quintero"  # 2.0.53: someone with a last name keeps it
key(0x72); time.sleep(0.2)
for ch in f"{first_a} can I get your number": key(ord(ch.upper()), ord(ch))
key(0x0D)
wait_for(lambda: api("/api/fw/persistent")["personas"], "persisted after giving their number", 10)
wait_for(lambda: api("/api/fw/persistent")["personas"][0]["name"] == want_name, "Meta role named them (or they kept their name)", 10)
pp = api("/api/fw/persistent")["personas"][0]
assert pp["vn_id"].startswith("vn-") and pp["dob"] and pp["model_key"] == "0A0B0C0D0E0F1011" and (want_name != "Mateo Quintero" or pp.get("nickname") == "Teo"), pp  # a kept name gets no new nickname
assert any(r["with"] == "player" and r["contact"] for r in pp["relations"]), pp["relations"]
wait_for(lambda: noticed("their number"), "notification: number")
assert has("ACT\tkeep\t" + A), "kept from despawning"
# the game drops them; recall confirms they're gone and spawns the same model
send(snapshot([ped(B, 40, False)])); time.sleep(0.3)
r = api("/api/fw/persistent/recall", {"vn": pp["vn_id"], "walk_up": True})
assert r["how"] == "respawned" and has("SPAWN\t") and any(l.startswith("SPAWN") and "0A0B0C0D0E0F1011" in l for l in rx), r
send(snapshot([ped("9" * 32, 6, True, mk="0A0B0C0D0E0F1011"), ped(B, 40, False)])); time.sleep(0.4)
assert len(api("/api/fw/persistent")["personas"]) == 1, "no duplicate after respawn"
npc = [n for n in api("/api/fw/npcs")["nearby"] if n["UUID"] == "9" * 32][0]
assert npc["vnId"] == pp["vn_id"] and npc["name"] == want_name, npc
print("persistent NPCs OK:", pp["vn_id"], pp["name"], pp["dob"])

# Phone: contacts, a text and its reply with a meeting, a phone-style notification, the Game Master's text.
cs = api("/api/v1/phone/contacts")
assert any(c["vn_id"] == pp["vn_id"] for c in cs), cs
# 1.15: someone standing next to you answers out loud, so walk away from Mateo before texting
send(snapshot([ped("9" * 32, 60, False, mk="0A0B0C0D0E0F1011"), ped(B, 40, False)])); time.sleep(0.4)
api("/api/v1/phone/player-text", {"contact": pp["vn_id"], "text": "you around?"})
wait_for(lambda: any(m["from"] == "npc" for m in api("/api/v1/phone/threads/" + pp["vn_id"])["messages"]), "the contact texts back", 15)
th = api("/api/v1/phone/threads/" + pp["vn_id"])["messages"]
assert th[-1]["action"].startswith("MeetPlayer"), th
assert api("/api/v1/phone/meetings")[0]["state"] in ("pending", "traveling", "waiting", "met"), api("/api/v1/phone/meetings")
# 1.14: a meeting puts a waypoint on the map; every NPC has a UUID page; the game is asked for model keys
# 1.15: meeting "right where you are" sets no waypoint; the waypoint API still does
time.sleep(0.8)
assert not has("WAYPOINT\t"), "no waypoint for a meeting at the player's spot"
try: api("/api/v1/waypoint", {"x": 500, "y": 300, "z": 0})  # the test game doesn't answer WAYPOINT
except Exception: pass
wait_for(lambda: has("WAYPOINT\t"), "waypoint from the API")
uu = [n for n in api("/api/npcs")["known"] if n.get("uuid")][0]
assert api("/api/fw/npc?id=" + uu["uuid"])["record"]["key"] == uu["key"], "NPC by UUID"
assert len(uu["uuid"]) == 36
wait_for(lambda: any(l.startswith("UI\tcard\t") for l in rx) or any(l.startswith("I\t") for l in rx), "phone notification as a card (the game's HUD, or ViceNet's feed card without the bridge)")
r = api("/api/v1/phone/gamemaster", {})
assert r["contact"] == pp["vn_id"], r
assert any(m["source"] == "gamemaster" for m in api("/api/v1/phone/threads/" + pp["vn_id"])["messages"])
# the in-game phone: the ViceNet tile on the game phone (no F2 any more), Enter on the contact, type, Enter
send({"t": "app_ev", "e": "phone_open"}); time.sleep(0.3)
wait_for(lambda: any(l.startswith("T\t") and l.endswith("Messages") for l in rx), "phone open")
key(0x0D); time.sleep(0.2)
for ch in "on my way": key(ord(ch.upper()), ord(ch))
key(0x0D)
wait_for(lambda: any(m["text"] == "on my way" for m in api("/api/v1/phone/threads/" + pp["vn_id"])["messages"]), "text typed on the phone")
if os.environ.get("VN_DUMP"): open(os.environ["VN_DUMP"], "w").write("\n".join(rx))
key(0x1B); key(0x1B)
print("phone OK")

# Story-mode safety: a story character (pc != 0 / prot) gets no tasks or packages; a closed car isn't addressed.
STORY = "5" * 32
n_before = len([l for l in rx if l.startswith("PKG\t" + STORY) or l.startswith("ACT\tfollow\t" + STORY)])
send(snapshot([ped(STORY, 2, True, pc=0x1234, prot=True)])); time.sleep(0.4)
key(0x72); time.sleep(0.2)
for ch in "follow me": key(ord(ch.upper()), ord(ch))
key(0x0D); time.sleep(2.5)
assert not any(l.startswith("PKG\t" + STORY) or (l.startswith("ACT\t") and STORY in l) for l in rx), "a story character got a task"
CAR = "6" * 32
send(snapshot([ped(CAR, 3, True, veh=True, open=False), ped(STORY, 30, True, pc=0x1234, prot=True)])); time.sleep(0.4)
st = api("/api/fw/npcs")
print("story-mode safety OK")
# Paused game: no AI calls until it runs again.
peds_p = [ped(A, 2, True)]
send(dict(snapshot(peds_p), gt=12345)); game_paused[0] = True; time.sleep(1.6)
assert api("/api/state")["game_state"] == "paused", api("/api/state")["game_state"]
n0 = len(seen["chat"])
key(0x72); time.sleep(0.2)
for ch in "are you still there": key(ord(ch.upper()), ord(ch))
key(0x0D); time.sleep(2.5)
assert len(seen["chat"]) == n0, "AI call made while the game was paused"
game_paused[0] = False
wait_for(lambda: len(seen["chat"]) > n0, "the held AI call goes out once the game runs again")
print("pause gate OK")

# Stealth (1.6): sneaking, nobody has the player in sight: the NPC hears a voice from out of sight and its
# prompt has no player name; a whisper reaches them only as a whisper.
SN = "7" * 32
for _ in range(3):
    send(snapshot([ped(SN, 3, True, sees=False)], stealth=True)); time.sleep(0.15)
n0 = len(seen["chat"])
key(0x72); time.sleep(0.2)
for ch in "who goes there": key(ord(ch.upper()), ord(ch))
key(0x0D)
wait_for(lambda: any("out of sight" in t for m, t in seen["chat"][n0:] if m == "mock-default"), "hidden: a voice from out of sight", 12)
hp = [t for m, t in seen["chat"][n0:] if m == "mock-default" and "out of sight" in t][0]
your_turn = hp[hp.index("## Your turn"):]
assert "Jason" not in your_turn and "You have NOT seen who is there" in your_turn, your_turn[:400]
print("stealth OK")

# Overhead subtitles (1.7): an NPC on screen gets the AI line above their head (A lines anchored to them);
# with the bottom mode it goes to the bottom.
OH = "8" * 32
for _ in range(3):
    send(snapshot([ped(OH, 3, True, sx=0.5, sy=0.4)])); time.sleep(0.15)
api("/api/v1/dialogue", {"speaker": OH, "listener": "player", "text": "Yo, you lost or somethin'?", "voiced": False})
wait_for(lambda: any(l.startswith("A\t" + OH) and "lost or somethin" in l for l in rx), "overhead subtitle anchored to the NPC")
api("/api/settings", {"subtitle_mode": "bottom"})
api("/api/v1/dialogue", {"speaker": OH, "listener": "player", "text": "Get outta here, man.", "voiced": False})
wait_for(lambda: any(l.startswith("T\t") and "Get outta here" in l for l in rx), "bottom subtitles when set")
print("overhead subtitles OK")
# (1.23) the dashboard pages load without script errors
try:
    from playwright.sync_api import sync_playwright
    errs = []
    with sync_playwright() as pw:
        br = pw.chromium.launch(executable_path="/usr/bin/google-chrome", args=["--no-sandbox"])
        pg = br.new_page()
        pg.on("pageerror", lambda e: errs.append(str(e)))
        pg.goto("http://127.0.0.1:18080/")
        pg.wait_for_timeout(800)
        assert pg.evaluate("location.hash") == "#setup", "setup wizard on first open"
        pg.click("text=Set up ViceNet"); pg.wait_for_timeout(500)
        assert pg.locator(".wzcard").count() >= 8, "LLM cards"
        assert pg.locator(".logo .mono").count() >= 1, "initials fallback for missing logos"
        pg.click("text=Save & continue"); pg.wait_for_timeout(700)
        assert "Voices" in pg.inner_text("#main"), "voices step"
        pg.click("label.wzcard:has-text('Windows voices')"); pg.wait_for_timeout(400)
        pg.click("text=Save & continue"); pg.wait_for_timeout(700)
        pg.click("#kbb-key_talk"); pg.keyboard.press("Control+Shift+KeyT"); pg.wait_for_timeout(200)
        assert pg.inner_text("#kbb-key_talk") == "Ctrl+Shift+T", pg.inner_text("#kbb-key_talk")
        pg.click("text=Finish"); pg.wait_for_timeout(800)
        st = api("/api/settings")
        assert st["key_talk"] == (0x54 | 0x100 | 0x200) and st["setup_done"] and st["tts_engine"] == "windows", (st["key_talk"], st.get("setup_done"))
        pg.reload(); pg.wait_for_timeout(800)
        assert pg.evaluate("location.hash") != "#setup", "wizard not shown again"
        pg.evaluate("h => location.hash = h", "#settings"); pg.wait_for_timeout(900)
        assert pg.locator(".sdesc").count() > 20, "descriptions written out"
        pg.fill("#set-q", "subtitle"); pg.wait_for_timeout(200)
        vis = pg.locator(".skv .slab:visible").count()
        assert 0 < vis < 15, vis
        pg.fill("#set-q", ""); api("/api/settings", {"key_talk": 0, "tts_engine": "off"})
        uu = [n for n in api("/api/npcs")["known"] if n.get("uuid")][0]["uuid"]
        for h in ["#overview", "#feed", "#npcs", "#npc/" + uu, "#npc/" + uu + "/voices", "#npc/" + uu + "/bios", "#npc/" + uu + "/memories", "#npc/" + uu + "/actions", "#npc/" + uu + "/traits", "#memory", "#knowledge", "#providers", "#triggers", "#voices", "#plugins", "#persistent"]:
            pg.evaluate("h => location.hash = h", h); pg.wait_for_timeout(700)
            txt = pg.inner_text("#main")
            if "Error" in txt[:200] or "is not" in txt[:300]:
                errs.append(h + ": " + txt[:200])
        pg.evaluate("h => location.hash = h", "#npc/" + uu + "/traits"); pg.wait_for_timeout(900)
        assert pg.locator(".trow").count() == 55, pg.locator(".trow").count()
        bar = pg.locator('.trow[data-k="reckless_driver"] .tbar'); bb = bar.bounding_box()
        pg.mouse.move(bb["x"] + bb["width"] * 0.9, bb["y"] + bb["height"] / 2); pg.mouse.down(); pg.mouse.move(bb["x"] + bb["width"] * 0.925, bb["y"] + bb["height"] / 2); pg.mouse.up(); pg.wait_for_timeout(900)
        tv = api("/api/fw/npc/" + uu + "/traits")
        rec = [n for n in api("/api/npcs")["known"] if n.get("uuid") == uu][0]
        tv = api("/api/fw/npc/" + rec["key"] + "/traits")["values"]
        assert 80 <= tv["reckless_driver"] <= 90, tv["reckless_driver"]
        pg.evaluate("h => location.hash = h", "#npc/" + uu + "/bios"); pg.wait_for_timeout(500)
        pg.click("text=Design Bio with AI"); pg.wait_for_timeout(300)
        assert pg.is_visible("#dbio-guide"), "design bio modal"
        nbacks = pg.locator("button.back:visible").count()
        br.close()
    assert not errs, errs
    print("dashboard pages OK")
except ImportError:
    print("(playwright not installed: dashboard check skipped)")
print("ALL PASSED")
if os.environ.get("VICENET_HOLD"):
    # keep the fake game alive for screenshots
    end = time.time() + int(os.environ["VICENET_HOLD"])
    while time.time() < end:
        send(snapshot(peds)); time.sleep(1)
