// A long gun is put away with a gesture. ViceNet's order takes it out of the hands at once; the game's own animated order
// makes companions use the pistol's gesture for a long gun (three orders tried in the game). So the clip the game plays on
// the player for it is played on them, and the gun goes to the back part of the way through; then the gesture is let go, or they look
// stuck in it. Times and masks were picked by eye on a companion: walking, only the right arm, so the body keeps the step.
// Included inside vicenet.cpp after backside.h.
#define STOW_DICT "gameplay@inventory@gen@weapons@equip@normal@stand@neutral@2h_trso_stck_up@rh"
#define STOW_CLIP "to_backupper_r_holster"
constexpr uint64_t STOW_GUN_MS = 1100, STOW_MS = 1200;  // the gun leaves the hands; the gesture is let go
struct Stow { Entity p; uint64_t end = 0; } g_stow[8];
bool stowOk() {
    return getGameVersion() == kVhsBuild && nativeOk(N_SCRIPTED_ANIM) && nativeOk(N_STOP_ANIM) && nativeOk(N_REQ_DICT) && nativeOk(N_DICT_LOADED) && nativeOk(N_SHORT_GUN);
}
void stowLoad() { if (stowOk()) vh::invoke<void>(N_REQ_DICT, joaat(STOW_DICT)); }
void stowEnd(Stow& s) {
    if (s.end && ENTITY::DOES_ENTITY_EXIST(s.p)) vh::invoke<void>(N_STOP_ANIM, s.p, joaat(STOW_DICT), joaat(STOW_CLIP), 0.25f);
    s = Stow{};
}
void stowEnd(const Entity& p) { for (auto& s : g_stow) if (s.end && s.p == p) stowEnd(s); }
bool changingHands(const Entity& p) {  // in a hand-over, a thing's or the bag's
    return (g_hand.phase && (p == g_hand.giver || p == g_hand.recv)) || (g_bag.active && (p == g_bag.giver || p == g_bag.recv));
}
bool stowFree(const Entity& p) {  // on their feet, with nothing else going on
    return ENTITY::DOES_ENTITY_EXIST(p) && !PED::IS_PED_DEAD_OR_DYING(p, TRUE) && !PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) &&
           !PED::IS_PED_IN_COMBAT(p, Entity{}) && !PED::IS_PED_RAGDOLL(p) && !pairing(p) && !changingHands(p);
}
// they are about to put the gun in their hands away: how long the gun waits for the gesture that has begun (0: none, at once as before)
uint64_t stowBegin(const Entity& p, uint64_t now) {
    uint32_t gun = stowOk() && stowFree(p) && !givenHeld(p) && WEAPON::IS_PED_ARMED(p, 4) ? handGun(p) : 0;
    if (!gun || handShort(gun) || PED::IS_PED_SWIMMING(p) || PED::IS_PED_CLIMBING(p) || (nativeOk(N_DUCKING) && vh::invoke<bool>(N_DUCKING, p))) return 0;
    if (!vh::invoke<bool>(N_DICT_LOADED, joaat(STOW_DICT))) { stowLoad(); return 0; }
    Stow* s = nullptr;
    for (auto& x : g_stow) if (!x.end) { s = &x; break; }
    if (!s) return 0;
    static AnimBlock blk[8];
    AnimBlock& k = blk[s - g_stow];
    animBlock(k, joaat(STOW_DICT), joaat(STOW_CLIP), false, Vector3{}, 0.f, 0.f);
    uint32_t mask = joaat(ENTITY::GET_ENTITY_SPEED(p) > 0.5f ? "bonemask_armonly_r" : "bonemask_upperonly");
    uint64_t task = 2, slot = 1;  // hold the last frame; the second slot, so the legs go on
    float none = 0.f;
    memcpy(k.b + 0x1C, &mask, 4); memcpy(k.b + 0x38, &task, 8); memcpy(k.b + 0x40, &slot, 8); memcpy(k.b + 0x50, &none, 4);
    vh::invoke<void>(N_SCRIPTED_ANIM, p, reinterpret_cast<Any>(&k));
    s->p = p; s->end = now + STOW_MS;
    return STOW_GUN_MS;
}
void stowTick(uint64_t now) { for (auto& s : g_stow) if (s.end && (now >= s.end || !stowFree(s.p))) stowEnd(s); }
// Putting away, for whoever was told to: the strap's place is cleared first (backside.h), then the gesture, then the gun goes.
void putAway(const Entity& p) {
    PutAway* slot = nullptr;
    for (auto& x : g_putAway) if (x.at && x.ped == p) return;
    for (auto& x : g_putAway) if (!x.at) { slot = &x; break; }
    if (!slot) { vh::invoke<void>(N_SET_CUR_WEAPON, p, W_UNARMED, TRUE, 0, FALSE, FALSE, 4); return; }
    *slot = PutAway{p, nowMs(), false};
}
void putAwayStop(const Entity& p) {  // the gun is wanted in the hands
    for (auto& x : g_putAway) if (x.at && x.ped == p) x = PutAway{};
    stowEnd(p); stowLoad();  // and the clip is there when it goes away again
}
void putAwayTick(uint64_t now) {
    for (auto& x : g_putAway) {
        if (!x.at || now < x.at) continue;
        if (!x.ped.valid() || !ENTITY::DOES_ENTITY_EXIST(x.ped) || PED::IS_PED_DEAD_OR_DYING(x.ped, TRUE) || PED::IS_PED_IN_COMBAT(x.ped, Entity{})) { stowEnd(x.ped); x = PutAway{}; continue; }
        if (backHoldHolster(x.ped, now)) { x.at = now + 100; continue; }
        if (!x.asked) { x.asked = true; if (uint64_t ms = stowBegin(x.ped, now)) { x.at = now + ms; continue; } }
        vh::invoke<void>(N_SET_CUR_WEAPON, x.ped, W_UNARMED, TRUE, 0, FALSE, FALSE, 4);
        x = PutAway{};
    }
}
