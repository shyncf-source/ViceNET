// A companion's put-away long gun shows on their back, worn on the game's own gun strap. Build 1.0.2.1 only;
// read from the game's code and tried in game 2026-12-19. With empty hands the gun already sits on their back (attach
// point 9 or 10); the game only shows it there for the player, through visibility channel 4. Here that channel is
// switched on the way the game does it for the player, so its own show callback and physics run too.
// The strap: the game has its own routine that hangs one on a person without touching their clothes, picks the fit for
// what they're wearing and turns on the body's strap adjustment, but runs it for Jason and Lucia only (a check of the
// model, RVA 0x1786370). Here the same three calls are made for a companion: on while the gun shows, off when it's
// drawn, in a vehicle, with no long gun and when they stop being a companion. Companions only, never anyone else.
bool handShort(uint32_t h);  // handover.h
namespace backgun {
constexpr uint32_t kPool = 0x0ABBE2E8u, kPoints = 0x0670EC90u;  // weapon objects by id; attach point -> place in the list
const NhSite kWeapons = {"WEAPONS_OF_PED", 0x050E1520u, {0x89, 0xc8, 0x25, 0x00, 0x00, 0x3e, 0x00, 0x3d, 0x00, 0x00, 0x06, 0x00, 0x75, 0x3a, 0x81, 0xe1, 0xff, 0xff, 0x01, 0x00}, 20};
const NhSite kWeaponOf = {"WEAPON_OF_OBJECT", 0x0523F870u, {0x48, 0x83, 0xec, 0x28, 0xe8, 0x57, 0xa7, 0xcf, 0xff, 0x48, 0x85, 0xc0, 0x74, 0x0c, 0x48, 0x8b, 0x80, 0x08, 0x1f, 0x00}, 20};
const NhSite kSetVisible = {"SET_VISIBLE_CHANNEL", 0x00BA2F00u, {0x41, 0x57, 0x41, 0x56, 0x41, 0x54, 0x56, 0x57, 0x55, 0x53, 0x48, 0x83, 0xec, 0x20, 0x44, 0x8b, 0xb9, 0x9c, 0x00, 0x00}, 20};
const NhSite kSlotShown = {"HOLSTER_SLOT_SHOWN", 0x032EDEC0u, {0x56, 0x57, 0x55, 0x53, 0x48, 0x83, 0xec, 0x28, 0x89, 0xcd, 0x48, 0x89, 0xd1, 0x44, 0x89, 0xce, 0x4c, 0x89, 0xc7, 0x48}, 20};
const NhSite kPhysics = {"WEAPON_PHYSICS_ON", 0x01CA2270u, {0x56, 0x48, 0x83, 0xec, 0x20, 0x45, 0x31, 0xc0, 0x48, 0x89, 0xce, 0xe8, 0x10, 0xd5, 0xaa, 0x00, 0x48, 0x8b, 0x4e, 0x38}, 20};
const NhSite kOwnBody = {"WEAPON_HAS_OWN_BODY", 0x04FF6600u, {0x89, 0xc8, 0x25, 0x00, 0x00, 0x3e, 0x00, 0x3d, 0x00, 0x00, 0x08, 0x00, 0x75, 0x1e, 0x81, 0xe1, 0xff, 0xff, 0x01, 0x00}, 20};
const NhSite kClothes = {"CLOTHES_OF_PED", 0x04EDA820u, {0x89, 0xc8, 0x25, 0x00, 0x00, 0x3e, 0x00, 0x3d, 0x00, 0x00, 0x06, 0x00, 0x75, 0x3a, 0x81, 0xe1, 0xff, 0xff, 0x01, 0x00}, 20};
const NhSite kWhichStrap = {"STRAP_FOR_PED", 0x019667B0u, {0x41, 0x56, 0x56, 0x57, 0x53, 0x48, 0x83, 0xec, 0x38, 0x48, 0x89, 0xcf, 0x48, 0x85, 0xc9, 0x0f, 0x84, 0x90, 0x00, 0x00}, 20};
const NhSite kSetStrap = {"SET_STRAP", 0x017865C0u, {0x41, 0x57, 0x41, 0x56, 0x41, 0x55, 0x41, 0x54, 0x56, 0x57, 0x55, 0x53, 0x48, 0x83, 0xec, 0x28, 0x44, 0x8b, 0x91, 0x74}, 20};
const NhSite kBodyStrap = {"BODY_STRAP", 0x01786510u, {0x53, 0x48, 0x83, 0xec, 0x20, 0x89, 0xd3, 0xe8, 0x24, 0x95, 0x61, 0x03, 0x48, 0x85, 0xc0, 0x0f, 0x84, 0x88, 0x00, 0x00}, 20};
const NhSite kNeeded = {"WEAPON_PART_NEEDED", 0x005C7BE0u, {0x8b, 0x89, 0x9c, 0x00, 0x00, 0x00, 0xe9, 0x05, 0x00, 0x00, 0x00}, 11};
const NhSite kNeededBody = {"WEAPON_PART_NEEDED_BODY", 0x005C7BF0u, {0x56, 0x57, 0x53, 0x48, 0x83, 0xec, 0x20, 0x89, 0xce, 0xe8}, 10};
int g_s[12] = {-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1};
bool g_acted = false;  // onBack changed something
uint32_t g_seen = 0;   // ... and the gun that can be seen there now (weapon hash, 0: none)
bool g_on = false;  // BACKGUN <0|1> from ViceNet.exe (the back_guns setting; off by default)
bool g_off = false, g_strapOff = false;  // after a fault: not tried again until the game restarts

template <class T> T rd(uint64_t a) { return *reinterpret_cast<const T*>(a); }
uint64_t objectOf(uint32_t id) {  // a weapon object by its id (0: gone)
    uint64_t pool = rd<uint64_t>(uint64_t(vhsGameBase()) + kPool);
    uint32_t i = id & 0x1FFFFu;
    if (i == 0x1FFFFu || !pool || !readable(pool, 0x38)) return 0;
    uint64_t base = rd<uint64_t>(pool), flags = rd<uint64_t>(pool + 0x28);
    if (!base || !flags || i >= rd<uint32_t>(pool + 0xC) || !readable(flags + i * 4ull, 4)) return 0;
    if ((rd<uint32_t>(flags + i * 4ull) & 0x7FE0000u) != (id & 0x7FE0000u)) return 0;
    uint64_t o = base + uint64_t(i) * rd<uint32_t>(pool + 8);
    return readable(o, 0xA8) && rd<uint32_t>(o + 0x9C) ? o : 0;
}

// ---- the gun stays there
// Every 1.3 s the game goes over everyone's weapon part (the one that owns the gun objects) and takes it away from
// whoever doesn't need it; the gun on the back goes with it. Its question "still needed?" (RVA 0x5C7BE0) says yes for a
// gun in the hand, for a person whose running task asked for the part in this frame (which is why guns stayed after a
// fight) and for the player; a gun on the back doesn't count, as people never wear one there. The question is a function
// pointer in the game's table of parts, in plain data. Ours answers yes (3) for the companions with a long gun put away
// on their back, and asks the game's own for everyone else. Found in the code and checked on 180 people, 2026-12-20.
constexpr uint32_t kRules = 0x0AB56E30u, kRuleOnRemove = 0x041095B0u;  // the rules object; the part's "taken away" function
volatile LONG g_keep[8];  // entity ids (0: free). The game asks from its worker threads
uint32_t (*g_neededOrig)(uint64_t);
uint32_t neededOurs(uint64_t e) {
    LONG id = *reinterpret_cast<const volatile LONG*>(e + 0x9C);
    if (id) for (auto& k : g_keep) if (k == id) return 3;
    return g_neededOrig(e);
}
void keepHook(uint64_t now) {  // looked at every 2 s: the table could be made anew
    static uint64_t next = 0;
    static int said = 0;  // 1: ours is in, 2: something unexpected there
    if (now < next || said == 2) return;
    next = now + 2000;
    if (!siteOnce(g_s[10], kNeeded) || !siteOnce(g_s[11], kNeededBody)) return;
    __try {
        uint64_t base = uint64_t(vhsGameBase());
        uint64_t rules = rd<uint64_t>(base + kRules);
        if (!rules || !readable(rules + 0x40, 8)) return;
        uint64_t sets = rd<uint64_t>(rules + 0x40);
        if (!sets || !readable(sets + 2 * 72 + 0x10, 8)) return;
        uint64_t part = rd<uint64_t>(sets + 2 * 72 + 0x10);
        if (!part || !readable(part + 0x4B * 0x150, 0x150)) return;
        part += 0x4B * 0x150;
        uint64_t* ask = reinterpret_cast<uint64_t*>(part + 0x50);
        if (*ask == reinterpret_cast<uint64_t>(&neededOurs)) return;
        if (*ask != base + kNeeded.rva || rd<uint64_t>(part + 0x40) != base + kRuleOnRemove) {
            said = 2;
            logLine("ViceNet: gun on the back: the game's table isn't as expected, so it may still vanish");
            return;
        }
        g_neededOrig = reinterpret_cast<uint32_t (*)(uint64_t)>(base + kNeeded.rva);
        *const_cast<volatile uint64_t*>(ask) = reinterpret_cast<uint64_t>(&neededOurs);  // one aligned write
        logLine(said ? "ViceNet: gun on the back: kept there again (new table)" : "ViceNet: gun on the back: kept there from now on");
        said = 1;
    } __except (1) { said = 2; logLine("ViceNet: gun on the back: keeping it there failed"); }
}
// their entity id when a long gun is put away on their back, even if its object is gone (0: none)
uint32_t wearerId(const Entity& ped) {
    if (g_off || !siteOnce(g_s[0], kWeapons)) return 0;
    __try {
        uint8_t* base = vhsGameBase();
        uint64_t e = entPtr(ped);
        if (!e) return 0;
        uint32_t id = rd<uint32_t>(e + 0x9C);
        uint64_t w = reinterpret_cast<uint64_t (*)(uint32_t)>(base + kWeapons.rva)(id);
        if (!w || !readable(w, 0x200)) return 0;
        for (int point = 9; point <= 10; ++point) {
            int at = rd<int>(uint64_t(base) + kPoints + point * 4);
            if (at >= 0 && at <= 8 && rd<uint64_t>(w + uint64_t(at) * 40 + 0x90)) return id;
        }
    } __except (1) {}
    return 0;
}

// the long gun on their back: shown, or hidden again (in a vehicle, no longer a companion). 1: there is one there
// only: of several, just this one is shown and the others are hidden (weapon hash, 0: all alike)
uint32_t g_onBack[2];  // ... and the guns that are there, shown or not
// Two places on the back (seen in game 2026-12-20): human_sling_back_right, muzzle down on the right, is the one the
// strap is made for; human_sling_back, muzzle up on the left, takes the second gun, and the two can trade places.
constexpr uint32_t kStrapPlace = 0x6378D9B9u;
uint32_t g_atStrap;    // ... the one of them in the strap's place
bool g_strapFits;      // ... and whether the one shown is there
bool onBack(const Entity& ped, bool show, uint64_t& object, bool act = true, uint32_t only = 0) {
    object = 0; g_acted = false; g_seen = 0; g_onBack[0] = g_onBack[1] = g_atStrap = 0; g_strapFits = false;
    if (g_off || !siteOnce(g_s[0], kWeapons) || !siteOnce(g_s[1], kWeaponOf) || !siteOnce(g_s[2], kSetVisible) ||
        !siteOnce(g_s[3], kSlotShown) || !siteOnce(g_s[4], kPhysics) || !siteOnce(g_s[9], kOwnBody)) return false;
    const bool showAny = show;
    bool there = false;
    __try {
        uint8_t* base = vhsGameBase();
        uint64_t e = entPtr(ped);
        if (!e || !(rd<uint32_t>(e + 0x34) & 1)) return false;  // they're hidden themselves
        uint64_t w = reinterpret_cast<uint64_t (*)(uint32_t)>(base + kWeapons.rva)(rd<uint32_t>(e + 0x9C));
        if (!w || !readable(w, 0x200)) return false;
        for (int point = 9; point <= 10; ++point) {
            int at = rd<int>(uint64_t(base) + kPoints + point * 4);
            if (at < 0 || at > 8) continue;
            uint64_t slot = w + uint64_t(at) * 40 + 0x88, gun = rd<uint64_t>(slot);
            if (!gun || !readable(gun, 0x38)) continue;
            uint32_t id = rd<uint32_t>(gun + 0x18);
            uint64_t o = objectOf(id);
            if (!o) continue;
            uint32_t hash = rd<uint32_t>(gun + 0x28);
            bool atStrap = rd<uint32_t>(slot + 0x10) == kStrapPlace;
            g_onBack[point - 9] = hash;
            if (atStrap) g_atStrap = hash;
            bool theOne = !only || (hash == only && !there);
            show = showAny && theOne;
            if (theOne) { there = true; object = o; g_strapFits = atStrap; if (rd<uint32_t>(o + 0x34) & 1) g_seen = hash; }
            if (bool(rd<uint32_t>(o + 0x34) & 1) == show || !act) continue;
            uint64_t info = reinterpret_cast<uint64_t (*)(uint32_t)>(base + kWeaponOf.rva)(rd<uint32_t>(o + 0x9C));
            if (!info) continue;
            reinterpret_cast<void (*)(uint64_t, uint32_t, uint32_t, uint8_t)>(base + kSetVisible.rva)(o, 4, show ? 1 : 0, 1);
            reinterpret_cast<void (*)(uint32_t, uint64_t, uint64_t, uint32_t)>(base + kSlotShown.rva)(rd<uint32_t>(gun + 0x30), e, info, show ? 0 : 1);
            g_acted = true;
            if (theOne) g_seen = rd<uint32_t>(o + 0x34) & 1 ? hash : 0;
            // The physics side, as the end of the game's WEAPON_SHOWN_UPDATE (RVA 0x19F1D30) does it. That function itself
            // can't be called here: it asks the player-only rule again and hides the gun at once.
            if (show && (rd<uint32_t>(o + 0x34) & 1)) {
                uint8_t other = 0;
                if (reinterpret_cast<uint8_t (*)(uint32_t)>(base + kOwnBody.rva)(rd<uint32_t>(o + 0x9C))) {
                    uint64_t body = rd<uint64_t>(o + 0x38), kind = rd<uint64_t>(o + 0x20);
                    if (body && readable(body, 16) && kind && readable(kind, 16)) other = rd<uint64_t>(body + 8) != rd<uint64_t>(kind + 8);
                }
                reinterpret_cast<void (*)(uint64_t, uint32_t, uint32_t, uint8_t)>(base + kPhysics.rva)(o, 0, 0, other);
            }
        }
    } __except (1) { g_off = true; there = false; logLine("ViceNet: the gun on the back failed: off until the next game start"); }
    return there;
}

// ---- the strap
// Their list of hung-on pieces: up to [+0x170] of them, [+0x174] used, from +0x178, 0x38 bytes each; [+4] 1: a strap,
// [+0x0C] the piece, [+0x1D] 2 shown, 0 not. -1: no strap entry, 0: there but off, 1: on.
int strapState(uint64_t c) {
    uint32_t n = rd<uint32_t>(c + 0x174), cap = rd<uint32_t>(c + 0x170);
    for (uint32_t i = 0; i < n && i < cap && i < 16; ++i) {
        uint64_t e = c + 0x178 + i * 0x38ull;
        if (rd<uint8_t>(e + 4) == 1 && (rd<uint32_t>(e + 8) & 0x1FFFFu) == 0x1FFFFu) return rd<uint8_t>(e + 0x1D) == 2 ? 1 : 0;
    }
    return -1;
}
// as the game does it for Jason and Lucia. true: it is as asked, or was asked for now (changed)
bool setStrap(const Entity& ped, bool on, uint64_t gun, bool& changed) {
    changed = false;
    if (g_strapOff || !siteOnce(g_s[5], kClothes) || !siteOnce(g_s[6], kWhichStrap) || !siteOnce(g_s[7], kSetStrap) ||
        !siteOnce(g_s[8], kBodyStrap)) return false;
    __try {
        uint8_t* base = vhsGameBase();
        uint64_t e = entPtr(ped);
        if (!e) return false;
        uint32_t id = rd<uint32_t>(e + 0x9C);
        uint64_t c = reinterpret_cast<uint64_t (*)(uint32_t)>(base + kClothes.rva)(id);
        if (!c || !readable(c, 0x178 + 16 * 0x38)) return false;
        int st = strapState(c);
        if (on ? st == 1 : st != 1) return true;
        uint32_t piece = 0, kind = 0;
        if (on) {
            reinterpret_cast<bool (*)(uint64_t, uint64_t, uint32_t*, uint32_t*, uint8_t)>(base + kWhichStrap.rva)(e, gun, &piece, &kind, 0);
            if (!piece) return false;
        }
        reinterpret_cast<uint32_t (*)(uint64_t, uint32_t, uint32_t, uint32_t)>(base + kSetStrap.rva)(c, on ? 1 : 0, piece, kind);
        reinterpret_cast<void (*)(uint32_t, uint32_t)>(base + kBodyStrap.rva)(id, on ? 1 : 0);
        changed = true;
        return true;
    } __except (1) { g_strapOff = true; logLine("ViceNet: the gun strap failed: off until the next game start"); }
    return false;
}
struct Person { Entity ped; uint32_t last = 0;  // last: the long gun they had in the hands last (backside.h)
    uint32_t recent[4] = {};  // the long guns they had in the hands, last one first
    uint32_t worn = 0;  // the one last seen on the strap with no long gun in the hands
    uint64_t leftAt = 0;  // since when their gun is only on the left, off the strap
    uint64_t since = 0, at = 0, actAt = 0; int shown = 0; bool on = false; int said = 0; uint64_t backAt = 0; int lost = 0; uint32_t seen = 0; uint32_t back[2] = {}, guns[4] = {}, pick = 0; uint64_t pickAt = 0; uint32_t atStrap = 0, next = 0; uint64_t nextAt = 0; };
Person g_people[8];
// The newest gun ViceNet gave them (or the one they drew last): what the game puts in the strap's place after a load is the oldest.
uint32_t preferred(const Entity& p, const uint32_t (&back)[2]) {
    for (auto& k : g_givenGun) if (k.ped.valid() && k.ped == p && k.hash && (k.hash == back[0] || k.hash == back[1])) return k.hash;
    return 0;
}
// Someone can own two long guns, and the body has a place for each. Only one shows: the one they used last, or the
// only one there is. The other stays theirs, out of sight, also while the first is in their hands.
uint32_t pickGun(Person& s, const uint32_t (&back)[2], uint32_t atStrap, uint64_t now) {
    for (uint32_t h : back) {
        if (!h || h == s.guns[0] || h == s.guns[1] || h == s.guns[2] || h == s.guns[3]) continue;
        for (int i = 3; i > 0; --i) s.guns[i] = s.guns[i - 1];
        s.guns[0] = h;
    }
    if (now < s.pickAt) return s.pick;
    s.pickAt = now + 100;
    uint32_t want = s.last && (s.last == back[0] || s.last == back[1]) ? s.last : preferred(s.ped, back);
    if (!want) want = atStrap ? atStrap : back[0] ? back[0] : back[1];
    if (s.guns[1] && WEAPON::IS_PED_ARMED(s.ped, 4) != FALSE)
        if (uint32_t w = pedWeapon(s.ped)) for (uint32_t h : s.guns) if (h == w) want = w;
    if (want != s.next) { s.next = want; s.nextAt = now; }
    if (want && (!s.pick || now - s.nextAt >= 500)) s.pick = want;  // once it lasts: drawing a gun takes a moment
    return s.pick;
}
// With a long gun in the hands, the one that was on the strap stays there until the new one is put away and
// takes its place. Nothing else comes up on the back meanwhile: not when the strap's own gun is the one drawn, nor another
// gun of theirs that the game moves into the free place. With a pistol the last long gun stays.
// Off the strap (the left place) a gun is on its way to it (backside.h): the one on the strap shows meanwhile, else none, so
// nobody sees it on the wrong side first. Only if it stays there, LEFT_MS later, it shows where it is.
struct Showing { bool show; uint32_t only; };
constexpr uint64_t LEFT_MS = 6000;
Showing whatShows(Person& s, bool foot, bool longInHand, uint32_t hand, uint32_t pick, uint64_t now) {
    if (longInHand || !pick || s.atStrap) s.leftAt = 0;
    else if (!s.leftAt) s.leftAt = now;
    if (!longInHand) {
        if (s.atStrap) return {foot, s.atStrap};
        return {foot && pick && now - s.leftAt >= LEFT_MS, pick};
    }
    if (s.atStrap && s.atStrap == s.worn && s.atStrap != hand) return {foot, s.atStrap};
    return {false, pick};
}
void strapTick(Person& s, bool want, uint64_t gun, uint64_t now) {
    if (want) {
        if (!s.since) s.since = now;
        if (!s.on && now - s.since < 300) return;  // once the gun has settled; off at once
    } else s.since = 0;
    if (want == s.on && now < s.at) return;        // looked at again now and then: new clothes can drop it
    s.at = now + 1000;
    bool changed = false, ok = setStrap(s.ped, want, gun, changed);
    s.on = want;
    if ((changed || !ok) && s.said < 12) {
        ++s.said;
        logLine(!ok ? "ViceNet: gun strap: not possible on this person" : want ? "ViceNet: gun strap: on" : "ViceNet: gun strap: off");
    }
}
void tick() {
    if (getGameVersion() != kVhsBuild) return;
    uint64_t now = nowMs(), gun = 0;
    if (!g_on) {  // the setting is off: whoever still has one shown loses it, and nobody is kept
        for (auto& s : g_people) {
            if (!s.ped.valid()) continue;
            if (ENTITY::DOES_ENTITY_EXIST(s.ped)) { onBack(s.ped, false, gun); strapTick(s, false, 0, now); }
            s = Person{};
        }
        for (int i = 0; i < 8; ++i) if (g_keep[i]) g_keep[i] = 0;
        return;
    }
    keepHook(now);
    uint32_t keep[8] = {};
    int kept = 0;
    for (auto& s : g_people) {  // people who are gone, dead, or no longer companions
        if (!s.ped.valid()) continue;
        if (!ENTITY::DOES_ENTITY_EXIST(s.ped)) { s = Person{}; continue; }
        bool mine = false;
        for (auto& c : g_comp) if (c.ped.valid() && c.ped == s.ped) mine = true;
        if (mine && !PED::IS_PED_DEAD_OR_DYING(s.ped, TRUE)) continue;
        onBack(s.ped, false, gun);
        strapTick(s, false, 0, now);
        s = Person{};
    }
    for (auto& c : g_comp) {
        Entity p = c.ped;
        if (!p.valid() || !ENTITY::DOES_ENTITY_EXIST(p) || PED::IS_PED_DEAD_OR_DYING(p, TRUE)) continue;
        Person* s = nullptr;
        for (auto& x : g_people) if (x.ped.valid() && x.ped == p) s = &x;
        if (!s) for (auto& x : g_people) if (!x.ped.valid()) { s = &x; *s = Person{}; s->ped = p; break; }
        if (!s) continue;
        bool foot = !PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE);
        if (uint32_t id = foot && kept < 8 ? wearerId(p) : 0) keep[kept++] = id;
        uint32_t only = pickGun(*s, s->back, s->atStrap, now);
        uint32_t hand = WEAPON::IS_PED_ARMED(p, 4) != FALSE ? pedWeapon(p) : 0;
        bool longInHand = hand && !handShort(hand);
        Showing w = whatShows(*s, foot, longInHand, hand, only, now);
        bool show = w.show;
        only = w.only;
        bool there = onBack(p, show, gun, only && now >= s->actAt, only);  // the game may hide it again after an event: shown anew
        s->seen = show ? g_seen : 0;
        s->back[0] = g_onBack[0]; s->back[1] = g_onBack[1]; s->atStrap = g_atStrap;
        bool fits = there && g_strapFits;  // no strap across the other shoulder
        if (fits && show && !longInHand) s->worn = only;
        if (g_acted) {
            s->actAt = now + 100;
            if (++s->shown <= 6) logLine(show ? "ViceNet: gun on the back: shown" : "ViceNet: gun on the back: hidden");
            else if (s->shown == 200) logLine("ViceNet: gun on the back: the game keeps changing it (200 times)");
        }
        // Should the game still take the gun off their back though it isn't in their hands, the log says so (see keepHook).
        if (there) { if (!s->backAt) s->backAt = now; }
        else if (s->backAt) {
            if (foot && s->lost < 10 && WEAPON::IS_PED_ARMED(p, 4) == FALSE) {
                ++s->lost;
                char m[160]; scpy(m, "ViceNet: gun on the back: the game took it away after ms ", sizeof m);
                appendU(m, sizeof m, now - s->backAt);
                appendS(m, sizeof m, PED::IS_PED_IN_COMBAT(p, Entity{}) ? ", in a fight" : ", no fight");
                appendS(m, sizeof m, ENTITY::GET_ENTITY_SPEED(p) > 0.3f ? ", moving" : ", standing");
                logLine(m);
            }
            s->backAt = 0;
        }
        strapTick(*s, fits && show, gun, now);
    }
    for (int i = 0; i < 8; ++i) if (g_keep[i] != LONG(keep[i])) g_keep[i] = LONG(keep[i]);
}
// For the snapshot: the long gun people can see on someone's back (weapon hash, 0: none). The game shows one on the
// player only, and this file on the companions, so nobody else is looked at.
uint32_t seenOn(const Entity& p) {
    for (auto& x : g_people) if (x.ped.valid() && x.ped == p) return x.seen;
    return 0;
}
uint32_t seenOnPlayer(const Entity& me) {
    if (getGameVersion() != kVhsBuild) return 0;
    uint64_t o = 0;
    onBack(me, true, o, false);
    return g_seen;
}
}  // namespace backgun
