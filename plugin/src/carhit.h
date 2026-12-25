// What the player's car hit. HAS_ENTITY_COLLIDED_WITH_ANYTHING is true for a curb or a bump in the road
// too, and a passenger was told "your car just hit something" for it. Asked every frame (a
// contact lasts a frame or two), sent with the snapshot for 3 s:
//   p  a person: IS_ENTITY_TOUCHING_ENTITY for each one close by. Three at once at 80 km/h: all three seen
//   v  a vehicle, o  an object with its model: _GET_ENTITY_COLLIDING_ENTITY. One contact only, not always the one that
//      matters (someone's cigarette, for the man who was run over), so it isn't asked about people
//   f  something fixed without an entity: a wall, a barrier
// The road and curbs have no entity and the contact comes from below: left out.
// Read from this build of the game (0x2085090): _GET_ENTITY_COLLIDING_ENTITY writes 16 bytes, then 8. Any other build: off.
namespace carhit {
constexpr uint64_t N_TOUCHING = 0xB3C37BDC65DCFB59ull;   // IS_ENTITY_TOUCHING_ENTITY (entity, entity) -> bool
constexpr uint64_t N_COLLIDING = 0xB3F771DE11164B26ull;  // _GET_ENTITY_COLLIDING_ENTITY (entity, out entity, out model) -> bool
constexpr uint64_t N_FORCE = 0x9DDC7D7B92A7E980ull;      // _GET_COLLISION_INTENSITY (entity) -> float
constexpr uint64_t N_NORMAL = 0xC4BEC4FE44FB40C6ull;     // GET_COLLISION_NORMAL_OF_LAST_HIT_FOR_ENTITY (entity) -> vector
constexpr uint32_t kBuild = 1794606036u;                 // kVhsBuild
constexpr uint64_t kSameMs = 1000, kSendMs = 3000;       // touches closer together than this are one hit (someone under the car)

struct Hit {
    int64_t n = 0;       // its number: always going up, also over a restart (0: free)
    char kind = 0;
    Entity who;
    uint64_t mk = 0, first = 0, last = 0;
    float speed = 0, force = 0;
    int hp = 0;          // a person's health as it began
    bool dead = false, hurt = false;
};
struct Seen { Entity ped; int hp = 0; };
Seen g_seen[MAXPEDS];  // everyone's health at the last snapshot: the blow can land in the same frame as the touch
Hit g_hits[16];
int64_t g_n = 0;
Entity g_car;
float g_speed = 0;
uint64_t g_at = 0;

bool on() {
    return getGameVersion() == kBuild && nativeOk(N_TOUCHING) && nativeOk(N_COLLIDING) && nativeOk(N_FORCE) && nativeOk(N_NORMAL) && nativeOk(N_COLLIDED);
}

// fromBelow: the contact is with the ground (or the game has no direction for it yet).
bool fromBelow(const Vector3& n, bool entity) {
    float z = n.z < 0 ? -n.z : n.z;
    if (n.x * n.x + n.y * n.y + n.z * n.z < 0.25f) return true;
    return z > (entity ? 0.9f : 0.7f);  // a fence going over: 0.71
}

// bumped: a car touches something else than the road.
bool bumped(const Entity& car) {
    if (!vh::invoke<bool>(N_COLLIDED, car)) return false;
    return !on() || !fromBelow(vh::invoke<Vector3>(N_NORMAL, car), false);
}

Hit& note(char kind, const Entity& who, uint64_t mk, float speed, uint64_t now) {
    Hit* slot = &g_hits[0];
    for (auto& h : g_hits) {
        if (h.n && h.kind == kind && h.who == who && h.mk == mk && now - h.last <= kSameMs) { h.last = now; return h; }
        if (h.last < slot->last) slot = &h;
    }
    *slot = Hit{};
    g_n = int64_t(now) > g_n ? int64_t(now) : g_n + 1;
    slot->n = g_n; slot->kind = kind; slot->who = who; slot->mk = mk; slot->first = slot->last = now; slot->speed = speed;
    return *slot;
}

int healthBefore(int i, const Entity& p) {
    int hp = ENTITY::GET_ENTITY_HEALTH(p);
    return g_seen[i].ped == p && g_seen[i].hp > hp ? g_seen[i].hp : hp;
}

void tick() {
    if (!on()) return;
    Entity me = PLAYER::PLAYER_PED_ID();
    if (!me.valid() || !PED::IS_PED_IN_ANY_VEHICLE(me, FALSE, FALSE, FALSE)) { g_car = Entity{}; return; }
    Entity car = PED::GET_VEHICLE_PED_IS_USING(me, FALSE);
    if (!car.valid()) { g_car = Entity{}; return; }
    uint64_t now = nowMs();
    float speed = ENTITY::GET_ENTITY_SPEED(car), before = (car == g_car && now - g_at < 200 && g_speed > speed) ? g_speed : speed;
    g_car = car; g_speed = speed; g_at = now;
    // someone hit a moment ago: did it hurt them?
    for (auto& h : g_hits)
        if (h.n && h.kind == 'p' && !h.dead && !h.hurt && now - h.last <= kSameMs && ENTITY::DOES_ENTITY_EXIST(h.who))
            h.hurt = ENTITY::GET_ENTITY_HEALTH(h.who) < h.hp || PED::IS_PED_RAGDOLL(h.who);
    if (!vh::invoke<bool>(N_COLLIDED, car)) return;
    Vector3 c = ENTITY::GET_ENTITY_COORDS(car, FALSE);
    for (int i = 0; i < g_pedCount; ++i) {
        const Entity& p = g_peds[i];
        if (!p.valid() || !ENTITY::DOES_ENTITY_EXIST(p) || dist3(ENTITY::GET_ENTITY_COORDS(p, FALSE), c) > 10.f) continue;
        if (PED::IS_PED_IN_ANY_VEHICLE(p, FALSE, FALSE, FALSE) || !vh::invoke<bool>(N_TOUCHING, car, p)) continue;
        int64_t n0 = g_n;
        Hit& h = note('p', p, 0, before, now);
        if (g_n != n0) { h.hp = healthBefore(i, p); h.dead = h.hp <= 0 || (PED::IS_PED_DEAD_OR_DYING(p, TRUE) && ENTITY::GET_ENTITY_HEALTH(p) >= h.hp); }
    }
    alignas(16) Entity ent;
    alignas(16) uint64_t mk[2] = {};
    bool named = vh::invoke<bool>(N_COLLIDING, car, reinterpret_cast<Any>(&ent), reinterpret_cast<Any>(mk));
    if (named && (ent == car || mk[0] == modelKey(car))) return;  // a part of its own
    if (fromBelow(vh::invoke<Vector3>(N_NORMAL, car), named)) return;
    bool there = named && ent.valid() && ENTITY::DOES_ENTITY_EXIST(ent);
    if (there && ENTITY::IS_ENTITY_A_PED(ent)) return;  // asked above
    float force = vh::invoke<float>(N_FORCE, car);
    // an object by its model alone: a fence is many pieces, each an entity
    Hit& h = !named ? note('f', Entity{}, 0, before, now)
             : there && ENTITY::IS_ENTITY_A_VEHICLE(ent) ? note('v', ent, mk[0], before, now) : note('o', Entity{}, mk[0], before, now);
    if (force > h.force) h.force = force;
    if (before > h.speed) h.speed = before;
}

// write: into the snapshot's "player". The list is there (empty too) whenever this works, so ViceNet.exe knows it can go by it.
void write(Out& o) {
    if (!on()) return;
    uint64_t now = nowMs();
    o.key("chits"); o.ch('[');
    for (auto& h : g_hits) {
        if (!h.n || now - h.last > kSendMs) continue;
        if (o.n && o.buf[o.n - 1] != '[') o.ch(',');
        o.ch('{');
        o.ki("n", h.n);
        char k[2] = {h.kind, 0};
        o.key("k"); o.str(k);
        if (h.who.valid()) { o.key("id"); o.id(h.who); }
        if (h.mk) { o.key("mk"); o.ch('"'); o.hex(h.mk, 16); o.ch('"'); }
        o.kf("sp", h.speed); o.kf("f", h.force);
        if (h.hurt) o.kb("hurt", true);
        if (h.dead) o.kb("dead", true);
        o.ch('}');
    }
    o.ch(']');
}
}  // namespace carhit
