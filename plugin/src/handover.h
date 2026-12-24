// The game's own hand-over between two people (its Partner Menu's), for a gun or the thing in the hand: the game moves
// both, and the very thing changes hands. The receiver needs the mode buddy_enable_hand_over_prompt, then the game itself
// says whether it can be done. way: 1 the thing in the hand, 2 the gun in the hand.
// Included inside vicenet.cpp, after the paired animations.
constexpr uint64_t N_ATT_RHAND = 0x562E4C2A72A20A2Full, N_ATT_LHAND = 0xECDA45FE2912BC38ull;  // ENTITY::_GET_ENTITY_ATTACHED_TO_PED_RIGHT_HAND / _LEFT_HAND
constexpr uint64_t N_II_ACTION = 0x3CC4FD795B03AF0Aull;  // which hand the current item interaction uses (2: the left)
void appendHex(char* d, size_t cap, uint32_t v) { char t[9]; for (int i = 0; i < 8; ++i) t[i] = "0123456789abcdef"[(v >> ((7 - i) * 4)) & 15]; t[8] = 0; appendS(d, cap, t); }
constexpr uint32_t HAND_MODE = 0xF1343D89u;
constexpr uint64_t HAND_ASK_MS = 1000, HAND_WAIT_MS = 3500, HAND_MAX_MS = 6000, HAND_AFTER_MS = 1500, HAND_DRAW_MS = 3000;
constexpr float HAND_NEAR_M = 3.f;
constexpr uint32_t JOINT_ITEM = 0xA1DE5A95u;
void smokeIndoors(uint64_t until);  // handeditems.h
void eatNote(const Entity& p, const Entity& thing);
uint64_t g_nMoodOn, g_nMoodOff, g_nHandCan, g_nHandHas, g_nHandDo, g_nItemOf;
struct HandJob { Entity npc, giver, recv, thing; int way, phase; uint64_t at; uint32_t gun, item; char req[24]; bool drew; int tries; char list[100]; uint32_t no[6]; int noN; uint64_t emptyAt; } g_hand;  // phase: 0 none, 1 asked, 2 under way, 3 over, 4 the gun is being drawn
bool handReady() {
    static bool looked = false;
    if (!looked) {
        looked = true;
        g_nMoodOn = resolveName("PED::_PUSH_TEMPORARY_MOOD_ON_PED"); g_nMoodOff = resolveName("PED::_REMOVE_TEMPORARY_MOOD_FROM_PED");
        g_nHandCan = resolveName("TASK::_IS_HANDOVER_POSSIBLE"); g_nHandHas = resolveName("TASK::_HAS_SOCIAL_INTERACTION_OPTION");
        g_nHandDo = resolveName("TASK::_HANDOVER_ITEM_TO_PED"); g_nItemOf = resolveName("ENTITY::_GET_OBJECT_ITEM_HASH");
    }
    return g_nMoodOn && g_nMoodOff && g_nHandCan && g_nHandHas && g_nHandDo && g_nItemOf && nativeOk(N_ATT_RHAND) && nativeOk(N_ATT_LHAND) && nativeOk(N_CUR_WEAPON);
}
// What the game would hand over: the thing of its current item interaction, in whichever hand that is (its own scripts ask
// the same way); with none running, the right hand's, then the left's.
void givenNote(const Entity& p, uint32_t item);  // handeditems.h
Entity handThing(const Entity& p) {
    int v = nativeOk(N_II_ACTION) ? vh::invoke<int>(N_II_ACTION, p) : 0;
    Entity r = vh::invoke<Entity>(N_ATT_RHAND, p), l = vh::invoke<Entity>(N_ATT_LHAND, p);
    if (v == 2 && l.valid()) return l;
    return r.valid() ? r : l;
}
bool handHas(const Entity& p, const Entity& thing) {
    return thing.valid() && (vh::invoke<Entity>(N_ATT_RHAND, p) == thing || vh::invoke<Entity>(N_ATT_LHAND, p) == thing);
}
uint32_t handGun(const Entity& p) {
    alignas(16) uint64_t hb[2] = {0, 0};
    vh::invoke<bool>(N_CUR_WEAPON, p, reinterpret_cast<Any>(hb), 0, FALSE);
    uint32_t h = uint32_t(hb[0]);
    return isGun(h) ? h : 0;
}
bool bagMoving();  // baghandover.h
bool handingOver() { return g_hand.phase != 0 || bagMoving(); }
// The game wants the receiver's hands free. Companions draw when the player does, so the one a gun is drawn FOR has theirs
// out too: it goes away first. Not in a fight.
void handFree(uint64_t now) {
    HandJob& j = g_hand;
    if (!handGun(j.recv) || now < j.emptyAt || !nativeOk(N_SET_CUR_WEAPON) || reallyFights(j.recv)) return;
    j.emptyAt = now + 1200;
    vh::invoke<void>(N_SET_CUR_WEAPON, j.recv, W_UNARMED, TRUE, 0, FALSE, FALSE, 4);
    logLine("ViceNet: hand-over: the receiver's own gun is put away first");
}
void handReply(bool ok, const char* why) {
    HandJob& j = g_hand;
    Out& o = g_out; o.reset();
    o.raw("{\"t\":\"paired\",\"req\":"); o.str(j.req); o.kb("ok", ok); o.key("why"); o.str(why); o.ki("hash", int64_t(j.gun)); o.ki("item", int64_t(j.item));
    if (ok && j.gun && (g_handed.kit.hash)) gunPartsKey(o);
    o.ch('}');
    sendLine();
    char m[200]; scpy(m, "ViceNet: hand-over: ", sizeof m); appendS(m, sizeof m, ok ? "done, after " : "not done, "); 
    if (ok) { appendU(m, sizeof m, nowMs() - j.at); appendS(m, sizeof m, " ms"); } else appendS(m, sizeof m, why);
    logLine(m);
}
void handModeOff() { if (g_hand.recv.valid() && ENTITY::DOES_ENTITY_EXIST(g_hand.recv)) vh::invoke<void>(g_nMoodOff, g_hand.recv, HAND_MODE); }
void handFail(const char* why) {  // a gun drawn only for this goes away again
    HandJob& j = g_hand;
    handReply(false, why);
    handModeOff();
    if (j.drew && ENTITY::DOES_ENTITY_EXIST(j.giver) && !PED::IS_PED_DEAD_OR_DYING(j.giver, TRUE) && !reallyFights(j.giver) && nativeOk(N_SET_CUR_WEAPON))
        vh::invoke<void>(N_SET_CUR_WEAPON, j.giver, uint32_t(W_UNARMED), TRUE, 0, FALSE, FALSE, 4);
    j = HandJob{};
}
// PHAND <req> <npc> <give|take> look: which gun and which thing the giver has in the hand; nothing moves
void handLook(const char* req, const Entity& npc, bool give) {
    Entity p = give ? PLAYER::PLAYER_PED_ID() : npc;
    bool ok = handReady() && p.valid() && ENTITY::DOES_ENTITY_EXIST(p);
    Entity t = ok ? handThing(p) : Entity{};
    Out& o = g_out; o.reset();
    o.raw("{\"t\":\"paired\",\"req\":"); o.str(req); o.kb("ok", ok); o.key("why"); o.str(""); o.ki("hash", ok ? int64_t(handGun(p)) : 0);
    o.ki("item", t.valid() ? int64_t(vh::invoke<uint32_t>(g_nItemOf, t)) : 0); o.ch('}');
    sendLine();
}
bool handOwns(const Entity& p, uint32_t h) { return isGun(h) && nativeOk(N_HAS_WEAPON) && vh::invoke<bool>(N_HAS_WEAPON, p, h, 0, FALSE); }
// The game never hands over a short gun that is the only one its owner has: everyone keeps their last pistol.
constexpr uint64_t N_SHORT_GUN = 0x0F57373710CB6546ull;
bool handShort(uint32_t h) { return isGun(h) && nativeOk(N_SHORT_GUN) && vh::invoke<bool>(N_SHORT_GUN, h); }
bool handOnlyPistol(const Entity& p, uint32_t h) {
    if (!handShort(h)) return false;
    int n = 0;
    for (uint32_t g : kGameGuns) if (handOwns(p, g) && handShort(g)) ++n;
    return n == 1;
}
// PGUNS <req> <npc|player>: the guns they have, "hash:1" for one the game won't hand over (their only pistol)
void handGunList(const char* req, const Entity& p) {
    char l[400]; l[0] = 0;
    int n = 0;
    if (p.valid() && ENTITY::DOES_ENTITY_EXIST(p))
        for (uint32_t g : kGameGuns) if (n < 12 && handOwns(p, g)) {
            if (n++) appendS(l, sizeof l, ",");
            appendU(l, sizeof l, g); appendS(l, sizeof l, handOnlyPistol(p, g) ? ":1" : ":0");
        }
    Out& o = g_out; o.reset();
    o.raw("{\"t\":\"paired\",\"req\":"); o.str(req); o.kb("ok", true); o.key("guns"); o.str(l); o.ch('}');
    sendLine();
}
bool handRefused(uint32_t h) { for (int i = 0; i < g_hand.noN; ++i) if (g_hand.no[i] == h) return true; return false; }
// The game never hands over a gun of a kind the other one already carries: those come last. The
// gun to hand over, when it isn't in the hand: the first of the list they have
// ("hash,hash") that the receiver has not; then one the receiver has too; an NPC: else any gun of theirs. Never one refused just now.
uint32_t handGunOf(const Entity& p, const char* list) {
    uint32_t twin = 0;
    for (const char* q = list; q && *q;) {
        uint32_t h = uint32_t(parseI(q));
        if (handOwns(p, h) && !handRefused(h)) {
            if (!handOwns(g_hand.recv, h) && !handOnlyPistol(p, h)) return h;
            if (!twin) twin = h;
        }
        while (*q && *q != ',') ++q;
        if (*q == ',') ++q;
    }
    if (twin || p == PLAYER::PLAYER_PED_ID()) return twin;
    uint32_t any = gunOf(p);
    return handRefused(any) ? 0 : any;
}
bool handInList(uint32_t h, const char* list) {
    if (!list || !*list) return h != 0;
    for (const char* q = list; *q;) {
        if (h && uint32_t(parseI(q)) == h) return true;
        while (*q && *q != ',') ++q;
        if (*q == ',') ++q;
    }
    return false;
}
// one of ViceNet's other gun hand-overs (said in talk, Give All Gun, dropped at the feet) still at work on this person: never two at once
bool gunMoving(const Entity& p) {
    if (gunparts::g_take.phase && (gunparts::g_take.p == p || gunparts::g_take.me == p)) return true;
    if (g_pendRm.at && g_pendRm.ped == p) return true;
    if (g_pendDrop.at && g_pendDrop.ped == p) return true;
    for (auto& g : g_giveJobs) if (g.active && g.p == p) return true;
    return false;
}
// ---- a gun he gave them that comes back to him through his car's trunk: they lost it that moment. Then they get
// their own copy at once; the companion program puts its parts on, from its record. Only when it left them outside any hand-over and
// he had one more of it within LENT_MS. A gun given back, dropped or lost otherwise stays gone.
// (That the trunk moves the very gun is what was seen from outside, not read in the game's code.)
// His inventory counts what lies in the trunk too, so taking it out changes nothing in that number. What changes is whether
// he has it on him; so that is added to the count.
constexpr uint64_t LENT_MS = 3000;
struct LentGun { Entity p; uint32_t gun; int his; uint64_t next, goneAt, moreAt; } g_lent[16];  // his: how many he had while they had theirs
int hisGuns(uint32_t h) {  // how many his inventory counts, one more with it on him; -1: can't tell
    gunparts::Guns g{};
    __try {
        uint64_t inv = gunparts::g_off ? 0 : gunparts::inventoryOf(PLAYER::PLAYER_PED_ID());
        if (!inv) return -1;
        gunparts::allGuns(inv, h, g);
    } __except (1) { gunparts::g_off = true; return -1; }
    return g.n + (handOwns(PLAYER::PLAYER_PED_ID(), h) ? 1 : 0);
}
void lentNote(const Entity& p, uint32_t gun, bool given) {  // they were given it / it left them by a hand-over
    LentGun* s = nullptr;
    for (auto& l : g_lent) if (l.p.valid() && l.p == p && l.gun == gun) s = &l;
    if (!given) { if (s) *s = LentGun{}; return; }
    for (auto& l : g_lent) if (!s && !l.p.valid()) s = &l;
    if (!s) { s = &g_lent[0]; for (auto& l : g_lent) if (l.next < s->next) s = &l; }
    *s = LentGun{}; s->p = p; s->gun = gun; s->his = -1; s->next = nowMs() + 3000;
}
void lentTick(uint64_t now) {
    if (g_hand.phase || gunparts::g_take.phase) return;
    for (auto& l : g_lent) {
        if (!l.p.valid() || now < l.next) continue;
        l.next = now + 400;
        if (!ENTITY::DOES_ENTITY_EXIST(l.p) || PED::IS_PED_DEAD_OR_DYING(l.p, TRUE)) { l = LentGun{}; continue; }
        int his = hisGuns(l.gun);
        if (his < 0) continue;
        if (handOwns(l.p, l.gun)) {
            l.goneAt = 0;
            if (l.his < 0 || his <= l.his) { l.his = his; l.moreAt = 0; }
            else if (!l.moreAt) l.moreAt = now;                               // his shows up a moment before theirs goes
            else if (now - l.moreAt > LENT_MS) { l.his = his; l.moreAt = 0; }  // he simply got another one
            continue;
        }
        if (l.his >= 0 && his > l.his) {
            char m[160]; scpy(m, "ViceNet: a gun he had given them went back to him outside a hand-over: they get their own, ", sizeof m); appendHex(m, sizeof m, l.gun); logLine(m);
            Entity p = l.p; uint32_t gun = l.gun;
            l = LentGun{};
            giveWeaponCmd(p, gun);  // noted again once they have it
            continue;
        }
        if (!l.goneAt) l.goneAt = now;
        else if (now - l.goneAt > (l.his < 0 ? 20000 : LENT_MS)) l = LentGun{};  // his < 0: they haven't got it yet
    }
}
// PHAND <req> <npc> <give|take> <gun|item> [<gun>,<gun>]: a gun that is put away is drawn first
void handStart(const char* req, const Entity& npc, bool give, bool gun, const char* list) {
    if (g_hand.phase) {  // one at a time: the running one keeps its own answer
        HandJob was = g_hand; g_hand = HandJob{}; scpy(g_hand.req, req, sizeof g_hand.req);
        handReply(false, "another hand-over is under way"); g_hand = was; return;
    }
    HandJob& j = g_hand; j = HandJob{};
    scpy(j.req, req, sizeof j.req);
    Entity me = PLAYER::PLAYER_PED_ID();
    j.npc = npc; j.giver = give ? me : npc; j.recv = give ? npc : me; j.way = gun ? 2 : 1;
    if (!handReady()) { handReply(false, "this game build has no hand-over command"); return; }
    if (!npc.valid() || npc == me || !ENTITY::DOES_ENTITY_EXIST(npc) || pedProtected(npc) || PED::IS_PED_DEAD_OR_DYING(npc, TRUE) || PED::IS_PED_DEAD_OR_DYING(me, TRUE)) { handReply(false, "they can't"); return; }
    if (PED::GET_VEHICLE_PED_IS_USING(me, FALSE).valid() || PED::GET_VEHICLE_PED_IS_USING(npc, FALSE).valid()) { handReply(false, "not in a vehicle"); return; }
    // in a fight too: the game itself says whether it can be done
    if (pairing(npc) || gunMoving(npc) || gunMoving(me) || bagMoving()) { handReply(false, "they are busy"); return; }
    if (dist3(ENTITY::GET_ENTITY_COORDS(me, FALSE), ENTITY::GET_ENTITY_COORDS(npc, FALSE)) > HAND_NEAR_M) { handReply(false, "too far apart"); return; }
    if (gun) scpy(j.list, list ? list : "", sizeof j.list);
    for (auto& g : g_pendHolster) if (g.at && g.ped == npc) g.at = 0;  // ShowWeapon's putting away would undo it
    putAwayStop(npc);
    uint32_t held = gun ? j.gun = handGun(j.giver) : 0;
    if (gun && (!handInList(held, list) || handOwns(j.recv, held))) {
        j.gun = handGunOf(j.giver, list);
        if (!j.gun && handInList(held, list)) j.gun = held;  // nothing else: let the game say it
        if (!j.gun || !nativeOk(N_SET_CUR_WEAPON)) { handReply(false, give ? "no gun in the hand" : "they have no gun"); return; }
    }
    if (gun && j.gun != held) {
        vh::invoke<void>(g_nMoodOn, j.recv, HAND_MODE);
        vh::invoke<void>(N_SET_CUR_WEAPON, j.giver, j.gun, FALSE, 0, FALSE, FALSE, 4);  // the normal, animated draw
        j.drew = true; j.phase = 4; j.at = nowMs();
        return;
    }
    if (!gun) { j.thing = handThing(j.giver); if (!j.thing.valid()) { handReply(false, "nothing in the hand"); return; } }
    if (!gun && vh::invoke<uint32_t>(g_nItemOf, j.thing) == JOINT_ITEM) smokeIndoors(nowMs() + HAND_MAX_MS * 2);
    vh::invoke<void>(g_nMoodOn, j.recv, HAND_MODE);
    j.phase = 1; j.at = nowMs();
}
void handTick(uint64_t now) {
    HandJob& j = g_hand;
    if (!j.phase) return;
    bool gone = !ENTITY::DOES_ENTITY_EXIST(j.npc) || PED::IS_PED_DEAD_OR_DYING(j.npc, TRUE);
    if (j.phase == 3) { if (gone || now - j.at > HAND_AFTER_MS) { handModeOff(); j = HandJob{}; } return; }
    if (gone) { handFail("someone left"); return; }
    if (j.gun && (j.phase == 4 || j.phase == 1)) handFree(now);
    if (j.phase == 4) {
        if (handGun(j.giver) == j.gun) { j.phase = 1; j.at = now - HAND_ASK_MS / 2; }  // out: a moment for the draw to end
        else if (now - j.at > HAND_DRAW_MS) handFail("the gun didn't come out");
        else if (!j.tries && now - j.at > HAND_DRAW_MS / 2) { j.tries = 1; vh::invoke<void>(N_SET_CUR_WEAPON, j.giver, j.gun, TRUE, 0, FALSE, FALSE, 4); }
        return;
    }
    if (j.phase == 1) {
        if (now - j.at < HAND_ASK_MS) return;
        bool can = vh::invoke<bool>(g_nHandCan, j.giver, j.recv), has = can && vh::invoke<bool>(g_nHandHas, j.giver, j.recv, j.way);
        if (!has) {
            // right after a draw the game may say no at first: it is asked for a while
            bool only = j.gun && handOnlyPistol(j.giver, j.gun);
            if (!only && now - j.at < HAND_ASK_MS + HAND_WAIT_MS) return;
            char m[160]; scpy(m, "ViceNet: hand-over: the game keeps saying no: ", sizeof m); appendS(m, sizeof m, can ? "possible, but not this thing" : "not possible between these two");
            appendS(m, sizeof m, ", gun in the hand "); appendHex(m, sizeof m, handGun(j.giver)); logLine(m);
            if (j.gun && j.noN < 3) {  // another of the guns meant may do
                uint32_t was = j.gun; j.no[j.noN++] = was;
                uint32_t next = j.list[0] ? handGunOf(j.giver, j.list) : 0;
                if (next && handInList(next, j.list) && !handOwns(j.recv, next) && nativeOk(N_SET_CUR_WEAPON)) {
                    logLine("ViceNet: hand-over: the game refuses this gun: the next one");
                    vh::invoke<void>(N_SET_CUR_WEAPON, j.giver, next, FALSE, 0, FALSE, FALSE, 4);
                    j.gun = next; j.drew = true; j.tries = 0; j.phase = 4; j.at = now;
                    return;
                }
            }
            handFail(j.gun && handOwns(j.recv, j.gun) ? "the same gun is carried already" : only ? "it is the only pistol" : "the game says it can't be done now"); return;
        }
        if (now - j.at > HAND_ASK_MS + 200) { char m[96]; scpy(m, "ViceNet: hand-over: the game said yes after ms ", sizeof m); appendU(m, sizeof m, now - j.at); logLine(m); }
        if (!j.gun) {  // the hands may have changed in that second
            j.thing = handThing(j.giver);
            if (!j.thing.valid()) { handFail("nothing in the hand"); return; }
            j.item = vh::invoke<uint32_t>(g_nItemOf, j.thing);
        }
        if (j.gun) (void)gunPartsRead(j.giver, j.gun);  // what's fitted on it, before it leaves
        vh::invoke<void>(g_nHandDo, j.giver, j.recv, j.way);
        j.phase = 2; j.at = now;
        return;
    }
    bool there = j.gun ? handGun(j.recv) == j.gun && handGun(j.giver) != j.gun
                       : handHas(j.recv, j.thing);
    if (there) {
        if (!j.gun && j.recv == j.npc) { eatNote(j.npc, j.thing); givenNote(j.npc, j.item); }
        if (!j.gun && j.recv == j.npc && j.item == JOINT_ITEM) smokeIndoors(now + 180000);  // they go on smoking it
        if (j.gun) lentNote(j.npc, j.gun, j.recv == j.npc);
        if (j.gun && j.recv == j.npc) rememberGun(j.npc, j.gun);  // the one they draw when the game names none
        handReply(true, ""); j.phase = 3; j.at = now;
    }
    else if (now - j.at > HAND_MAX_MS) handFail("it didn't change hands");
}
