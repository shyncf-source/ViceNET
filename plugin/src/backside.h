// The long gun a companion had in the hands last goes in the strap's place on their back, however
// many they own; before they drew any, the newest one they were given. Seen in the game: a gun put away goes to the strap's
// place (9) when that is free, else to the other one (10: left side, muzzle up, no strap). So the
// gun in the strap's place leaves their inventory just before the other is put away, and comes back with its parts right after.
// When the game put it away by itself, it is taken out and put away once more, in a calm moment.
// Given away or dropped, the one before it takes its turn. A gun can be theirs and on neither place, also with both of them free
// (seen after two were taken back): it gets one only when it is drawn and put away.
bool handShort(uint32_t h);  // handover.h
namespace backside {
constexpr uint64_t SETTLED_MS = 1500, SOON_MS = 500, STEP_MS = 2500, GIVE_MS = 6000;
constexpr int OTHERS = 3;
enum { FREE = 0, CLEARING, DRAWING, PUTTING, GIVING, GIVEN };
struct Swap {
    Entity p; uint32_t gun = 0;                 // the one for the strap's place
    uint32_t other[OTHERS] = {}; gunparts::List parts[OTHERS]; int n = 0;
    int phase = FREE, given = 0, asks = 0; uint64_t at = 0;
    bool inHand = false;                        // it is in their hands already, and about to be put away
    bool meDrawn = false;                       // the player had a gun out when this began
} g_swaps[8];
struct Wrong { Entity p; uint32_t gun = 0; uint64_t since = 0; int tries = 0; } g_wrong[8];

Swap* swapOf(const Entity& p) { for (auto& w : g_swaps) if (w.phase && w.p == p) return &w; return nullptr; }
Swap* freeSwap() { for (auto& w : g_swaps) if (!w.phase) return &w; return nullptr; }
bool ready() {
    return getGameVersion() == kVhsBuild && backgun::g_on && !gunparts::g_off && !backgun::g_off && nativeOk(N_SET_CUR_WEAPON) &&
           nativeOk(N_REMOVE_WEAPON_GUID) && nativeOk(N_SHORT_GUN);
}
// meDrawn: also while the player has a gun out. Only when nothing has to leave their inventory for it
bool calm(const Entity& p, bool meDrawn = false) {
    if ((g_meDrawn && !meDrawn) || g_hand.phase || g_bag.active || gunparts::g_take.phase || pairing(p)) return false;
    return !PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) && !PED::IS_PED_IN_COMBAT(p, Entity{});
}
bool busyWithGuns(const Entity& p) {
    for (auto& j : g_putAway) if (j.at && j.ped == p) return true;
    for (auto& j : g_giveJobs) if (j.active && j.p == p) return true;
    for (auto& j : gunparts::g_jobs) if (j.active && j.p == p) return true;
    return false;
}
backgun::Person* person(const Entity& p) {
    for (auto& s : backgun::g_people) if (s.ped.valid() && s.ped == p) return &s;
    return nullptr;
}
bool ownsLong(const Entity& p, uint32_t h) { return h && isGun(h) && !handShort(h) && handOwns(p, h); }
bool knownGun(uint32_t h) { for (uint32_t g : kGameGuns) if (g == h) return true; return false; }
uint32_t newestGiven(const backgun::Person& s) {  // the newest gun they were given, if long and still theirs; no knives
    for (auto& k : g_givenGun) if (k.ped.valid() && k.ped == s.ped)
        if (uint32_t w = k.hash) if ((w == s.back[0] || w == s.back[1] || knownGun(w)) && ownsLong(s.ped, w)) return w;
    return 0;
}
// the gun that should be in the strap's place and isn't (0: all is well)
uint32_t wrong(const backgun::Person& s) {
    uint32_t want = s.last ? s.last : newestGiven(s);
    if (!want && (!s.back[0] || !s.back[1])) want = s.back[0] ? s.back[0] : s.back[1];
    if (!want && !s.back[0] && !s.back[1]) for (uint32_t g : s.guns) if (ownsLong(s.ped, g)) { want = g; break; }  // seen there before
    return want && want != s.atStrap ? want : 0;
}
// their gun in the strap's place, out of their inventory; its parts are kept. false: it stays
bool clearPlace(Swap& w, uint32_t h) {
    if (w.n >= OTHERS || !isGun(h) || h == w.gun) return false;
    for (int i = 0; i < w.n; ++i) if (w.other[i] == h) return false;
    gunparts::Guid id = gunparts::gunId(w.p, h);
    gunparts::List l{};
    if (!id.ok() || !gunparts::readList(w.p, h, l, id)) return false;
    w.other[w.n] = h; w.parts[w.n] = l; ++w.n;
    gunparts::removeGun(w.p, id);
    return true;
}
void go(Swap& w, int phase, uint64_t now) { w.phase = phase; w.at = now; }
bool start(const Entity& p, uint32_t gun, uint32_t atStrap, bool inHand, uint64_t now) {
    Swap* w = freeSwap();
    if (!w) return false;
    *w = Swap{}; w->p = p; w->gun = gun; w->inHand = inHand; w->meDrawn = g_meDrawn;
    if (atStrap && !clearPlace(*w, atStrap)) { *w = Swap{}; return false; }
    go(*w, CLEARING, now);
    return true;
}
// ViceNet is about to have them put away the gun in their hands. true: not yet, the strap's place is being cleared for it
bool holdHolster(const Entity& p, uint64_t now) {
    if (Swap* w = swapOf(p)) return w->phase == CLEARING && w->inHand;
    backgun::Person* s = ready() && calm(p) ? person(p) : nullptr;
    uint32_t gun = s ? handGun(p) : 0;
    if (!gun || handShort(gun) || !s->atStrap || s->atStrap == gun) return false;
    for (auto& j : gunparts::g_jobs) if (j.active && j.p == p) return false;  // parts still on their way: afterwards then
    return start(p, gun, s->atStrap, true, now);
}
void lookAtHands(backgun::Person& s) {  // which long gun they had in the hands last, of those they still have
    if (swapOf(s.ped)) return;
    uint32_t h = WEAPON::IS_PED_ARMED(s.ped, 4) ? handGun(s.ped) : 0;
    if (h && !handShort(h)) {
        if (h != s.recent[0]) {
            int i = 1;
            while (i < 3 && s.recent[i] != h) ++i;
            for (; i > 0; --i) s.recent[i] = s.recent[i - 1];
            s.recent[0] = h;
        }
        s.last = h;
        return;
    }
    s.last = 0;
    for (uint32_t r : s.recent) if (ownsLong(s.ped, r)) { s.last = r; break; }  // the others were given away, dropped
}
void begin(int i, uint64_t now) {
    auto& s = backgun::g_people[i];
    auto& q = g_wrong[i];
    if (!s.ped.valid() || !ENTITY::DOES_ENTITY_EXIST(s.ped)) { q = Wrong{}; return; }
    lookAtHands(s);
    uint32_t h = wrong(s);
    if (!h) { if (q.p == s.ped) q = Wrong{}; return; }
    if (!(q.p == s.ped) || q.gun != h) { q = Wrong{}; q.p = s.ped; q.gun = h; }
    if (WEAPON::IS_PED_ARMED(s.ped, 4) || !calm(s.ped, !s.atStrap) || busyWithGuns(s.ped) || swapOf(s.ped)) { q.since = 0; return; }
    if (q.tries >= 2) return;  // the game won't have it: left as it is
    if (!q.since) { q.since = now; return; }
    if (now - q.since < (s.atStrap ? SETTLED_MS : SOON_MS)) return;  // an empty strap: soon, nothing shows on the back until then
    q.since = 0; ++q.tries;
    start(s.ped, h, s.atStrap, false, now);
}
void step(Swap& w, uint64_t now) {
    if (!ENTITY::DOES_ENTITY_EXIST(w.p) || PED::IS_PED_DEAD_OR_DYING(w.p, TRUE)) { w = Swap{}; return; }  // back again, they get all their guns
    if (w.phase < GIVING && !calm(w.p, w.meDrawn && !w.n)) go(w, GIVING, now);  // no time for this now: they get theirs back at once
    backgun::Person* s = person(w.p);
    uint32_t at = s ? s->atStrap : 0;
    switch (w.phase) {
    case CLEARING:
        if (w.n && handOwns(w.p, w.other[w.n - 1])) { if (now - w.at > STEP_MS) { --w.n; go(w, GIVING, now); } return; }  // it never left them
        if (now - w.at < 400) return;  // a third long gun, which had no place, may take it now
        if (at == w.gun) { go(w, GIVING, now); return; }
        if (at) { go(w, clearPlace(w, at) ? CLEARING : GIVING, now); return; }
        if (w.inHand) { go(w, PUTTING, now); return; }  // putAwayTick has them put it away
        vh::invoke<void>(N_SET_CUR_WEAPON, w.p, w.gun, TRUE, 0, FALSE, FALSE, 4);
        go(w, DRAWING, now);
        return;
    case DRAWING:
        if (handGun(w.p) != w.gun) { if (now - w.at > STEP_MS) go(w, GIVING, now); return; }
        if (now - w.at < 300) return;
        vh::invoke<void>(N_SET_CUR_WEAPON, w.p, uint32_t(W_UNARMED), TRUE, 0, FALSE, FALSE, 4);
        go(w, PUTTING, now);
        return;
    case PUTTING:
        if (at == w.gun || now - w.at > (w.inHand ? 2 * STEP_MS : STEP_MS)) go(w, GIVING, now);
        return;
    case GIVING:  // the others again, one after another
        if (w.given >= w.n) {
            rememberGun(w.p, w.gun);  // the one they draw when the game names none
            logLine(at == w.gun ? "ViceNet: gun on the back: the last one drawn is in the strap's place"
                                : "ViceNet: gun on the back: the last one drawn didn't get to the strap's place");
            w = Swap{};
            return;
        }
        if (g_hand.phase || gunparts::g_take.phase) return;
        for (auto& j : g_giveJobs) if (!j.active) { giveWeaponCmd(w.p, w.other[w.given]); ++w.asks; go(w, GIVEN, now); return; }
        return;
    case GIVEN:
        if (handOwns(w.p, w.other[w.given])) {
            gunparts::queueList(w.p, w.other[w.given], w.parts[w.given]);
            ++w.given; w.asks = 0; go(w, GIVING, now);
        } else if (now - w.at > GIVE_MS) {
            if (w.asks >= 3) {
                logLine("ViceNet: gun on the back: another gun of theirs couldn't be given again; they get it when they come back");
                ++w.given; w.asks = 0;
            }
            go(w, GIVING, now);
        }
        return;
    }
}
void tick(uint64_t now) {
    for (auto& w : g_swaps) if (w.phase) step(w, now);
    static uint64_t next = 0;
    if (now < next || !ready()) return;
    next = now + 100;
    for (int i = 0; i < 8; ++i) begin(i, now);
}
}  // namespace backside
bool backHoldHolster(const Entity& p, uint64_t now) { return backside::holdHolster(p, now); }
