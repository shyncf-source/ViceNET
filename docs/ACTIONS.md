# ViceNet actions

Generated from the code (`companion/docs_gen_test.go`); every action listed here exists in this version.
Back to the [README](../README.md). Writing your own: [API.md](API.md#actions).

Actions are what NPCs can *do* when they talk. After an NPC's line, the action model (or the line itself, with
embedded actions on) picks at most one action whose eligibility rules pass right now. Every action can be turned
on or off and its YAML edited on the dashboard's **Actions** page (`actions\*.yaml`).

- **Rules**: the eligibility rules (SkyrimNet DSL) checked before the action is offered. `always` = no rule.
- **Experimental**: uses game natives not fully confirmed in GTA VI 1.0.2.1; may do nothing.

## In-person actions

### Business

| Action | What it does | Parameters | Rules | On by default |
|---|---|---|---|---|
| `BizAgreed` | You came to {{ player.name }}'s place on business (see your situation): they just AGREED to what you came for. What you set out for a yes happens (the money changes hands) and you go. *In game:* the yes ending of the visit (money moves as agreed), then they leave. | none | `business_visit_open == true` | yes |
| `BizRefused` | You came to {{ player.name }}'s place on business (see your situation): they just REFUSED, stalled you off or told you where to go. What you set out for a no happens, right now (a crew shaking them down goes for them). *In game:* the no ending of the visit: they attack, or leave angry, as set out. | none | `business_visit_open == true` | yes |

### Combat

| Action | What it does | Parameters | Rules | On by default |
|---|---|---|---|---|
| `Brawl` | Throw hands: a fist fight, no weapons, that stops when one of you is down to half health. Only when it's that kind of moment (an insult, a grudge, a bet). Never with the player if you're their companion. *In game:* both fight bare-handed until one is at half health; the winner is narrated and remembered. | {"target": "who to fight with your fists: a name or description; empty = the player"} | `is_in_vehicle == false; is_in_combat == false; is_police == false` | yes |

### Companion

| Action | What it does | Parameters | Rules | On by default |
|---|---|---|---|---|
| `AttackTarget` | Attack the person the player EXPLICITLY just told you to attack ("shoot him", "get that guy"). Only then: never on your own. In a car you shoot out of it (drive-by). *In game:* on foot: TASK_COMBAT_PED on them; in a car: TASK_DRIVE_BY at them. | {"target": "who the player told you to attack (name or description)"} | `is_follower == true; player_ordered_attack() == true` | yes |
| `BecomeCompanion` | Start hanging out with the player (spending time together, coming along with them): when they ask you to come along, do a job, run errands or have their back. From then on you're in the same boat: you stick together, fight side by side against anyone who comes at either of you, ride along and do what needs doing together, until they dismiss you (or you quit). Say yes readily when they ask, unless it truly goes against who you are or they wronged you: a short ask is enough, they don't have to explain the job first. *In game:* the companion script (Settings: bodyguard - your relationship group, fights to the end - or plain follow): follows, rides along. | none | `is_bodyguard == false; is_police == false; with_player_or_asked == true` | yes |
| `ComeAlong` | You were waiting for the player: they called you or came back, so you follow them again. *In game:* removes ViceNet_WaitPackage: follows the player again. | none | `is_waiting == true` | yes |
| `FollowInCar` | You're with the player and they asked you to follow them in YOUR car: get in your car and drive after them, whether they drive or walk (you pull up near them when they're on foot). A fight comes first. *In game:* gets in their own car (spawned nearby if it isn't), escorts the player's car or drives to where the player is on foot; combat AI takes over in a fight. | none | `is_follower == true; is_in_combat == false` | yes |
| `FollowOnFoot` | You're with the player and they want you on foot with them: they said to get out of the car ("get out", "hop out", "we're here", "let's walk", "park it, come on") or asked you to follow on foot. Get out of the car you're in (yours or theirs) and walk with them. Pick this whenever they tell you to get out of the car. *In game:* ends any ride / following in their car, gets out of the vehicle, back to following the player on foot. | none | `is_follower == true` | yes |
| `FollowPlayer` | Start following the player around (you go with them). *In game:* the companion script (Settings: bodyguard or plain follow): follows, gets in the player's car with them; as a bodyguard also has their back in a fight. | none | `is_follower == false; is_police == false; asked_along == true` | yes |
| `FollowPlayerInCar` (experimental) | Get in a car (yours, or one nearby) and follow {{ player.name }}'s car. *In game:* TASK_ENTER_VEHICLE, then TASK_VEHICLE_ESCORT behind the player's car. | none | `player_in_vehicle() == true; is_in_combat == false; with_player_or_asked == true` | yes |
| `GetInPlayerVehicle` (experimental) | Get into the player's vehicle. *In game:* TASK_ENTER_VEHICLE into the player's car. | none | `player_in_vehicle() == true; is_in_vehicle == false` | yes |
| `GiveRide` | Give the player a ride in your car: you get in the driver's seat (your own car), wait for them to get in, then drive where they want (a place they named, or what they mark on the map). *In game:* own car, waits at the wheel (hurries them every 10 s), drives to the destination or the map waypoint. | {"destination": "optional: a place name; leave empty and they'll mark it on the map"} | `is_in_combat == false` | yes |
| `SetFormation` | The player told the group how to walk with them ("line up behind me", "spread out", "single file", "stay close", "surround me"). Everyone following them changes formation. *In game:* every companion follows in that formation. | {"formation": "loose \| line (abreast) \| column (single file behind) \| wedge (a V behind) \| circle (around)", "spacing": "optional: metres apart (1-6)"} | `is_follower == true` | yes |
| `SetHome` | The player tells you this place, where they're standing, is your new home ("this is your place now", "you live here now", "stay here, this is home"). Only when they say so. *In game:* your home address becomes where the player is (your old one is kept, so it can be set back). | {"what": "optional: what the place is, in the player's words (\"my condo\", \"the safehouse\")"} | `is_follower == true` | yes |
| `SetWork` | The player tells you this place, where they're standing, is where you work now ("you work here now", "this is your new job", "you'll be running this place"). Only when they say so. *In game:* your workplace becomes where the player is: your work hours are spent there (the old one is kept, so it can be set back). | {"what": "optional: what the place is, in the player's words (\"the club\", \"my shop\")"} | `is_follower == true` | yes |
| `StandDown` | The player told you (and the others) to calm down, relax, stand down, stop fighting ("relax guys, we're good now"): you stop fighting and follow them again. Only when they said so. *In game:* drops the fight: no reacting to threats or joining fights for 20 s, then follows the player again (every companion within 60 m). | none | `is_follower == true; player_said_calm_down() == true` | yes |
| `StopFollowing` | Stop hanging out with the player and go back to your own life. Also when the player lets you go in any words: "you can go home", "head out", "you're free to go", "I don't need you anymore", "that's all for today", "catch you later" (not "let's go home", which is going together). *In game:* removes the follow / bodyguard packages: leaves the group, gets their old group back, wanders off. | none | `is_follower == true` | yes |
| `WaitHere` | You're following the player (or guarding them) and they asked you to wait: stay right here until they come back or call you. *In game:* applies ViceNet_WaitPackage: stops following and stays put (still with the player). | none | `is_follower == true; is_waiting == false` | yes |
| `WaitInCar` | You're with the player and they asked you to wait in the car: get back into the last car you were in and wait there until they come back or call you (ComeAlong). *In game:* gets into the last vehicle they were in (their own at the wheel, the player's as a passenger) and waits there, out of the follow loop. | none | `is_follower == true; is_waiting == false; is_in_combat == false` | yes |

### Crime

| Action | What it does | Parameters | Rules | On by default |
|---|---|---|---|---|
| `ForcedToFollow` | The player is holding you at gunpoint and makes you come with them: you follow them, scared and unwilling (no fighting for them, no friendship). Only when you're actually being forced. *In game:* the plain follower package (as before 2.0.16): follows the player without joining their side; ends with StopFollowing (let go). | none | `is_follower == false; is_police == false; player_is_armed == true` | yes |
| `HijackCarForPlayer` (experimental) | Take a car for the player when they ask: run over to it, pull out whoever's driving (if anyone) and bring it to them. Pick the car from 'Cars around'. Not sure which one they mean? Leave car empty: you'll ask them which. *In game:* TASK_ENTER_VEHICLE with jacking on that car; then drives it over to the player and stops. | {"car": "the car's ID from 'Cars around' (C1, C2...) that the player means: the one they're looking at, or the one they describe (colour, model, where). Empty when you can't tell which one they mean"} | `is_in_vehicle == false; is_in_combat == false; car_within_60m == true` | yes |
| `HijackNearestCar` (experimental) | Carjack: run to the nearest car someone is driving, pull them out and take it. *In game:* TASK_ENTER_VEHICLE with jacking on the closest occupied vehicle within 30 m. | none | `is_in_vehicle == false; driven_car_nearby == true` | yes |

### Emotes

| Action | What it does | Parameters | Rules | On by default |
|---|---|---|---|---|
| `PerformActivity` | Actually do a physical activity or gesture on the spot (drink what you're holding, put on sunscreen, take a selfie, smoke, stretch, dance...). The game's matching animation plays. Use it whenever you say or decide you're doing something like that. *In game:* the best matching game animation (group and name) plays on you. | {"activity": "what you do with your body right now, in plain words: drink from your cup, apply sunscreen, take a selfie, smoke, stretch, check your phone, dance, cross your arms, wave someone over", "seconds": "optional: how long (5-60)"} | `is_in_vehicle == false; is_in_combat == false` | yes |

### Fear & fight

| Action | What it does | Parameters | Rules | On by default |
|---|---|---|---|---|
| `AimAt` | Pull your gun and point it at someone, without firing: to threaten them, or to defend yourself or someone else from them. Only if you have a gun. Nobody opens fire just because of it. *In game:* draws their gun and holds the aim on that person (the game's aim task), no shots; ends after the time. | {"target": "who you point your gun at: a name or description, or the player", "seconds": "how long you hold it, 5-60 (optional)"} | `is_in_vehicle == false; has_gun == true` | yes |
| `AttackPerson` | Attack another person nearby. *In game:* TASK_COMBAT_PED on them. | {"target": "name or description of who"} | `nearby_npc_count > 0; is_follower == false` | yes |
| `AttackPlayer` | Start a fight with the player. Only if truly provoked. *In game:* TASK_COMBAT_PED on the player. | none | `is_follower == false; can_attack_player == true` | yes |
| `CalmDown` | Stop fighting (or fleeing, or cowering) and calm down, because you were talked down, convinced it's not worth it, or the threat is gone. Use it when {{ player.name }} de-escalates and you believe them. *In game:* clears the fight, ignores the fighting around them for 15 s, faces the player. | none | `is_in_combat == true \| is_fleeing == true \| is_knocked_down == true` | yes |
| `Cower` | Cower in fear where you are. *In game:* cowers 10 s. | none | `is_in_vehicle == false` | yes |
| `DropYourGun` | Drop the gun in your hands: you're surrendering, backing down, or were told to put it down at gunpoint. *In game:* drops the held gun on the ground. | none | `is_armed == true` | yes |
| `FightAlongsidePlayer` | Fight on the player's side against whoever they're fighting (or a named enemy). Not again while you're already fighting at their side. *In game:* TASK_COMBAT_PED on the target, else on the player's enemies around. | {"target": "who to fight (optional)"} | `player_in_combat() == true \| player_is_shooting() == true \| player_is_aiming() == true \| nearby_npc_count > 0; is_hostile_to_player == false; is_in_vehicle == false; is_follower == false` | yes |
| `FireWarningShots` | Fire a few warning shots into the air to scare someone off or break something up (only with a gun in your hands). *In game:* shoots into the air above them for ~2 s. | none | `is_armed == true` | yes |
| `Flee` | Run away from the player in fear. *In game:* flees the player. | none | `is_bodyguard == false` | yes |
| `HandsUp` | Put your hands up and surrender (e.g. at gunpoint, or a cop arresting you). *In game:* hands up 10 s. | none | `is_in_vehicle == false` | yes |

### Gestures

| Action | What it does | Parameters | Rules | On by default |
|---|---|---|---|---|
| `HoldHands` | Take the player's hand and walk hand in hand with them, or let go again. When they ask for it or reach for your hand and you want to, or on your own when you two are close enough for that. *In game:* the game's own hand holding, until a fight, a car or one of you lets go. | {"hold": "yes to take the player's hand, no to let go of it"} | `is_follower == true; is_in_vehicle == false; player_in_vehicle == false; is_in_combat == false` | yes |
| `PairedAnimWithPerson` | Do a two-person animation with someone else nearby (not the player), for example the person you're talking with: a hug, a handshake, a high five, a kiss, handing something over, a slap or a headbutt (only the ones this game has). *In game:* both play the paired animation, lined up face to face. | {"anim": "which one (the list in the description)", "target": "who, someone right next to you (not the player)"} | `is_in_vehicle == false; is_in_combat == false` | yes |
| `PairedAnimWithPlayer` | Do a two-person animation with the player, face to face: a hug, a handshake, a high five, a kiss, handing something over, a slap or a headbutt (only the ones this game has). You step up to them and you both do it. *In game:* both play the paired animation, lined up face to face. | {"anim": "which one (the list in the description)"} | `is_in_vehicle == false; player_in_vehicle == false; is_in_combat == false; is_customer == false; customer_at_counter == false` | yes |

### Items & money

| Action | What it does | Parameters | Rules | On by default |
|---|---|---|---|---|
| `AcceptBuck` | Accept money the player sends you on BuckMe when they offer it. *In game:* ledger + your carried cash (SET_PED_MONEY); the amount leaves the player's bank, then their wallet (build 1.0.2.1). | {"amount": "dollars"} | `always` | yes |
| `AcceptItemFromPlayer` | Take something the player is handing you ("here, take my sunglasses", "take my gun"). Only when they actually offer it in words: never when they refuse, and never take it yourself. *In game:* ViceNet inventory: moves it from the player to you (a gun leaves the player's inventory for real and goes into yours: you can draw and use it once the game confirms it). | {"item": "what the player hands you"} | `always` | yes |
| `BuckPlayer` | Send the player money on BuckMe (the phone payment app), only what you have on you: if you can't afford the whole amount, nothing is sent. *In game:* ledger + your carried cash; the player's wallet isn't changed. | {"amount": "dollars"} | `always` | yes |
| `GiveItemToPerson` | Hand one of your things to someone else nearby. *In game:* ViceNet inventory. | {"item": "one of your items", "target": "who"} | `get_inventory is_not_empty; nearby_npc_count > 0` | yes |
| `GiveItemToPlayer` | Hand the player one of the things you're carrying. *In game:* ViceNet inventory: moves the item to the player. | {"item": "one of your items"} | `get_inventory is_not_empty \| mission_handover == true` | yes |
| `ShowWeapon` | Pull out your gun and show it for a few seconds, then put it away (showing off, a warning, proving you're carrying). Only if you really have one on you. *In game:* draws their best gun for about 8 s, then holsters it. | none | `is_in_vehicle == false; is_in_combat == false` | yes |
| `TakeOffAccessory` (experimental) | Take off your hat, cap, helmet or glasses. *In game:* the piece comes off with the game's outfit tasks (a prop it doesn't list is knocked off: KNOCK_OFF_PED_PROP). | {"item": "e.g. sunglasses, cap"} | `is_in_vehicle == false` | yes |

### Movement

| Action | What it does | Parameters | Rules | On by default |
|---|---|---|---|---|
| `ApproachPlayer` (experimental) | Walk over to the player (run only when it's urgent). *In game:* TASK_GO_TO_ENTITY at walking pace, or running. | {"pace": "walk (default) or run (only when it's urgent: danger, anger, excitement)", "purpose": "optional: what you're going over to say or ask (then you say it when you get there)", "initiateConversation": "optional: true (default when there's a purpose) or false (just moving closer)", "urgency": "optional: normal or urgent"} | `is_in_vehicle == false; distance_to_player > 3` | yes |
| `DriveToLocation` (experimental) | Drive yourself to a place, in the car you're in or your own car (it's brought to the road next to you). NOT when you're riding in the player's car: then the player drives (use ChangeDestination to put it on their GPS). *In game:* their own car (spawned) or the one they're in, then drives. | {"place": "a place name: a business, landmark, street or district"} | `is_in_combat == false; in_player_vehicle == false` | yes |
| `DriveUsThere` (experimental) | You're riding in the player's car: take the wheel and drive the two of you there (when it makes sense: they asked you to, they're hurt or drunk, you know the way). *In game:* once the car has stopped: you and the player swap seats (SET_PED_INTO_VEHICLE), then you drive there. | {"place": "a place name: a business, landmark, street or district"} | `in_player_vehicle == true; player_in_vehicle == true; is_in_combat == false` | yes |
| `FindSeat` (experimental) | Look for the nearest chair, bench or stool around (up to 30 m) and go sit on it. *In game:* TASK_USE_NEAREST_SCENARIO_TO_COORD (30 m). | none | `is_in_vehicle == false; is_in_combat == false` | yes |
| `GetInCar` | Get into a car as a passenger (or tell someone with you to): one of the cars listed under 'Cars around'. *In game:* TASK_ENTER_VEHICLE into a free passenger seat. | {"car": "the ID from 'Cars around' (C1, C2...)", "who": "me, or the name of who gets in"} | `is_in_vehicle == false; is_in_combat == false; car_nearby == true` | yes |
| `GoOver` | Walk or run over to someone or something around you (up to 200 m away): someone hurt or lying on the ground, someone you want a closer look at, a car, a thing. Use it whenever you say you're going over to someone or something ("that girl is hurt, I'm going to check on her"). When you get there you'll know it, and you can say something if you want. *In game:* walks or runs to the person (following them if they move) or the spot; there, it's a memory and a chance to speak. A companion stays there until the player gets into a car or is 200 m away, then follows again. | {"target": "who or what: an ID from 'People around' (P1, P2...), 'Things you can do here' (L1...) or 'Cars around' (C1...), or a name / short description (\"the hurt girl\", \"the cop\")", "pace": "walk, or run when it's urgent (someone hurt, danger, excitement)", "why": "a few words: what you're going over for (check on her, help, take a look)"} | `is_in_vehicle == false; is_in_combat == false` | yes |
| `GoSeePerson` (experimental) | Go over to someone nearby to talk to them (you walk; you drive if you're in a car and it's far). *In game:* the visit sequence: drive or walk up, call out, then talk. | {"name": "who to go and see: a person near the player, by name"} | `is_in_combat == false; in_player_vehicle == false` | yes |
| `GoToLocation` (experimental) | Go to a place (when you decide or agree to go somewhere): you walk there, or get your own car if it's far. *In game:* walks; over 250 m their own car is spawned next to them and they drive. | {"place": "a place name: a business, landmark, street or district"} | `is_in_vehicle == false; is_in_combat == false` | yes |
| `GoToNearestCar` (experimental) | Walk to the nearest empty car that ISN'T yours and get in the driver's seat (taking it). For your own car use UseOwnCar. *In game:* TASK_ENTER_VEHICLE on the closest empty vehicle within 40 m. | {"pace": "walk or run"} | `is_in_vehicle == false; is_in_combat == false; empty_car_nearby == true` | yes |
| `LeaveInOwnCar` | Leave for a place in your own car: you walk to your car (brought to the road next to you), get in at the wheel and drive off there. For when you decide or agree to go somewhere, e.g. people here talking about heading out somewhere together. Anyone named in 'with' rides along. *In game:* their own car (model, colour, plate) on the nearest road; they get in and drive to the place, park and walk in; the people named get in as passengers and walk in with them. | {"place": "where you're going: a business, landmark, street or district", "with": "optional: who here goes with you (names, comma-separated); they ride in your car"} | `is_in_vehicle == false; is_in_combat == false; is_follower == false; is_bodyguard == false` | yes |
| `LeaveVehicle` | Get out of the car (or any vehicle) you're in. If you're driving, you stop first. *In game:* leaves the vehicle. | none | `is_in_vehicle == true` | yes |
| `LocalInteraction` | Do something around you for real: what someone near you is doing (smoke, lean on the wall, sit at the bar, get on the phone, dance), sit down, walk to a shop and buy something. Use it whenever you say you'll do one of those. If you're with the player and it will take a while, give endTime AND tell them out loud how long you'll be: you leave them meanwhile and catch up after (or text them where to meet). *In game:* the game's scenario at that spot, or walking there (a buy goes into your inventory). | {"id": "the ID from 'Things you can do here' (L1, L2...)", "what": "what you do or buy there (optional), e.g. an apple, a coffee", "endTime": "optional, for a follower: how long it'll take, e.g. '20 minutes', 'an hour', '9 PM' (game time); say it out loud so the player knows"} | `is_in_vehicle == false; is_in_combat == false` | yes |
| `SitDown` (experimental) | Sit down on a chair, bench or stool nearby (or take a seat when invited to). *In game:* TASK_USE_NEAREST_SCENARIO_TO_COORD (8 m). | none | `is_in_vehicle == false; is_using_scenario == false; is_in_combat == false` | yes |
| `StandUp` | Get up from where you're sitting, or stop what you're doing, and turn to face who you're talking to (only when you want to give them your attention: otherwise you talk from where you are, as you are). *In game:* clears what they're doing and turns them to the person. | none | `is_in_vehicle == false; is_follower == false` | yes |
| `StopEmote` | Stop what you're doing (sitting, dancing, smoking...). *In game:* clears the scenario. | none | `is_using_scenario == true` | yes |
| `SwitchSeat` | Move to another passenger seat in the car you're in (front, back), e.g. to make room or sit next to someone. *In game:* SET_PED_INTO_VEHICLE into a free passenger seat of the same car. | {"seat": "optional: 0 front passenger, 1 and 2 the back seats; empty = the next free passenger seat"} | `is_in_vehicle == true` | yes |
| `TakeDriverSeat` | Slide over into the driver's seat of the car you're in (when nobody is driving), to take the wheel. *In game:* TASK_SHUFFLE_TO_NEXT_VEHICLE_SEAT from the front passenger seat, else SET_PED_INTO_VEHICLE seat -1. | none | `is_in_vehicle == true` | yes |
| `UseOwnCar` | Go to your own car (it's parked nearby) and get in at the wheel, so you can drive (with the player riding along, when they asked to take your car). *In game:* your own car (model, colour, plate) is brought to the nearest road; you walk over and get in. If it can't be, you say why. | none | `is_in_vehicle == false; is_in_combat == false` | yes |
| `Wait` | Stop and stand still for a moment (e.g. when asked to wait). *In game:* stands still 15 s. | none | `is_in_vehicle == false` | yes |
| `WalkAway` | End the conversation and walk away. *In game:* wanders off. | none | `is_in_vehicle == false; is_follower == false` | yes |

### Police

| Action | What it does | Parameters | Rules | On by default |
|---|---|---|---|---|
| `CallPolice` (experimental) | As a civilian: call the cops on the player. Only for real crimes. *In game:* VI_RAISE_PLAYER_WANTED_LEVEL to 1. | none | `is_police == false; is_follower == false; get_wanted_level() == 0` | yes |
| `ClearWantedLevel` | As a cop: let the player go and call off the chase, because they talked you out of it, bribed you or convinced you it was a misunderstanding. *In game:* CLEAR_PLAYER_WANTED_LEVEL. | none | `is_police == true; get_wanted_level() > 0` | yes |
| `RaiseWantedLevel` | As a cop: the player is irritating you, resisting, lying or committed a crime: call it in and make them wanted (or more wanted). *In game:* VI_RAISE_PLAYER_WANTED_LEVEL. | {"stars": "1-5 (optional)"} | `is_police == true; is_follower == false` | yes |

### Quests

| Action | What it does | Parameters | Rules | On by default |
|---|---|---|---|---|
| `AcceptAssistanceQuest` | {{ player.name }} just said YES to the help you asked him for in person: it's on. *In game:* the job you asked for starts. | none | `assistance_ask_open == true` | yes |
| `DeclineAssistanceQuest` | {{ player.name }} just said NO to the help you asked him for in person. *In game:* your ask is dropped. | none | `assistance_ask_open == true` | yes |
| `RequestAssistance` | You ask {{ player.name }} for help with something of yours, face to face (a problem, a favor, a job you can't do alone). Only when it fits what you're talking about and who you are to him; the details of what you need follow in your next line. *In game:* a job of yours is written up and you ask him for it; it waits on his answer. | none | `can_ask_player_for_help == true` | yes |

### Rides

| Action | What it does | Parameters | Rules | On by default |
|---|---|---|---|---|
| `ChangeDestination` | Put a place on the player's map/GPS as their waypoint (riding with them, or with them on foot) ("put it in the GPS", "put the destination in", "where is it?", "give me directions", or they agreed to take you there). They keep driving; you just set where to. *In game:* the player's map waypoint is set to that place. | {"place": "where to go instead: a business, landmark, street or district"} | `in_player_vehicle == true \| is_follower == true \| distance_to_player < 12; is_in_combat == false` | yes |
| `SetRideDestination` | You're driving and the player is your passenger: set (or change) where you're driving the two of you, and go there. *In game:* your ride's destination is set and you drive there (TASK_VEHICLE_DRIVE_TO_COORD). | {"place": "where you're driving: a business, landmark, street or district (what the passenger asked for, or where you're headed)"} | `is_in_vehicle == true; in_player_vehicle == true; player_in_vehicle() == true` | yes |
| `StepOutOfCar` | Get out of the car and stand next to it (fed up with waiting, need air, a smoke, a call), while staying with whoever you're with: you don't leave, you just wait outside and get back in when they're ready to go. *In game:* applies ViceNet_StepOutPackage: leaves the car and waits beside it; still with the player (gets back in when the player drives off, gets out, or asks). | {"minutes": "how long you'll stand outside at most (1-10, default 5)"} | `in_player_vehicle == true; player_in_vehicle == true; is_in_combat == false` | yes |

### Social

| Action | What it does | Parameters | Rules | On by default |
|---|---|---|---|---|
| `BringFriend` | Bring a friend over (asked to introduce someone, bring someone along, or you want company). It can be someone the player has NEVER met: any friend of yours (a girlfriend, a cousin, a coworker...) - give them a name and say what kind of friend, and they really come; or someone you both already know, by name. If they're around here you go get them and come back together; otherwise you call them and they come over. They stay with you and follow you around; if you're the player's companion, they join the player too. Don't just say someone's coming: use this. *In game:* a friend there: you walk over, tell them, and bring them back (they join the conversation); someone you know elsewhere: they come; else a friend of the kind asked for walks in from out of sight. | {"name": "who you call: someone you already know (one of your contacts or friends, by name) - they come over; or the name you give a new friend (e.g. \"Jen\"): if you say a name for them in your line, put that same first name here - they'll be called that", "who": "for a new friend, what kind, from the conversation: e.g. 'one of my girlfriends', 'an older guy I know', 'my gym buddy'; empty = a friend like you"} | `is_in_vehicle == false \| is_follower == true; is_in_combat == false; is_police == false` | yes |
| `ChangeOutfit` | Change into a whole different outfit: when asked to wear something ("wear a raid outfit", "something sexy", "formal and black"), or on your own when the moment calls for it (going out, the beach, a disguise). Name the pieces that make the look: they're found in the game's clothes and put on, and your current outfit comes off. *In game:* the game's own clothes: each piece you name is found in its catalogue for a man or a woman and put on with its outfit tasks; the same person, no one new is spawned. | {"outfit": "the look in plain words, as asked (a raid outfit, something sexy, formal and black, beach clothes, what a nurse wears)", "pieces": "YOU decide the pieces that make that look on your body, comma-separated, each with its colour: e.g. black tactical vest, black cargo pants, black combat boots, black balaclava, gloves", "who": "self (default), the player, or a person nearby by name"} | `is_in_combat == false` | yes |
| `ChangeOutfitItem` | Change part of an outfit: take something off and/or put something else on (a piece of the same kind is swapped). Use it when you're asked to, and on your own when what you (or they) have on doesn't suit where you are or what you're doing: say so in your line. *In game:* the game's own clothes: those pieces come off and the closest pieces in its catalogue go on. | {"wear": "the piece(s) to put on, described: black dress, heels (comma-separated; empty for none)", "off": "what to take off first: top, outerwear, bottom, shoes, hat, glasses, the outfit, or a piece's name (empty for none)", "who": "self (default), the player, or a person nearby by name"} | `is_in_combat == false` | yes |
| `CopyOutfit` | Copy someone's outfit: put on everything they're wearing (a piece made for the other sex becomes the closest one that fits), and take off what doesn't match. Asked to ("dress like her", "copy my outfit"), or on your own. *In game:* their pieces become the same as that person's. | {"from": "whose outfit to copy: a name, or the player", "who": "self (default), the player, or a person nearby by name"} | `is_in_combat == false` | yes |
| `GiveContactToPlayer` | Give {{ player.name }} your phone number: they asked for it and you're willing, you offered and they said yes, or you two are making plans to meet up. Someone you already know and get on with gives it when asked; a stranger who just walked up might not. If you say yes out loud, pick this action too (saying the number isn't enough). *In game:* you become a persistent character (ViceNet ID, name, look, bio) in this save chain. | none | `has_contact == false; is_in_combat == false; is_hostile_to_player == false \| player_asked_number() == true; number_talk_ok == true` | yes |
| `GiveNickname` | Give a friend (or {{ player.name }}) a nickname, for a reason (something they did, how they look or talk, a joke between you). Only with people you know and like, and only once in a while. *In game:* you call them that from now on; both of you remember why. | {"who": "the player, or the name of the friend you nickname", "nickname": "the nickname", "reason": "why: what they did or what about them it comes from"} | `is_in_combat == false` | yes |
| `GiveRideToPerson` | Drive someone else (not the player) somewhere in your car: you wait at the wheel until they're in, then drive there. *In game:* own car, the passenger gets in, drives to the destination. | {"passenger": "name or description of who you drive", "destination": "where to: a place name"} | `is_in_combat == false; others_nearby == true` | yes |
| `MeetPlayer` | Agree to meet the player somewhere later: you go there and wait; they get a map waypoint. *In game:* a meeting (Phone & Texts page): walks or drives there, waits; the player's map waypoint is set. | {"place": "a place name: a business, landmark, street or district"} | `is_police == false; is_follower == false` | yes |
| `PlanMeetup` | Agree with the person you're talking to (not the player) to meet somewhere at a later time. Only when you both actually agreed on it. *In game:* an NPC-to-NPC plan: if the player is near the place around that time, both are there together. | {"with": "the name of the person you're talking to (or someone else you both know) you'll meet", "place": "where: a business, landmark, street or district", "time": "when, later: \"tonight at 9\", \"in two hours\", \"tomorrow at noon\""} | `is_police == false; is_follower == false` | yes |
| `PutOwnClothesBack` | Put your own clothes back on (what you had on before), or someone else's. *In game:* their original pieces go back on. | {"who": "self (default), the player, or a person nearby by name"} | `is_in_combat == false` | yes |
| `RemoveOutfit` | Take ALL clothing off: every piece, underwear included (yourself, or someone else). Only when asked to or when it really fits the moment. *In game:* every piece of clothing comes off (the game's outfit tasks); hair, skin and tattoos stay. | {"who": "self (default), the player, or a person nearby by name"} | `is_in_combat == false` | yes |
| `ShareNumber` | Give {{ player.name }} SOMEONE ELSE's phone number (a friend's, someone you know), when they ask for it and you'd share it. Say the number out loud too. *In game:* that person is saved to the player's phone. | {"whose": "whose number to give the player: someone you have the number of (by name)"} | `knows_numbers == true; is_in_combat == false; is_hostile_to_player == false; asked_for_number == true` | yes |
| `TakeOffClothes` | Take off a piece of clothing, a group of them, or everything (yourself, or someone else's). *In game:* those pieces come off (the game's outfit tasks). | {"what": "top, bottom, shoes, hat, glasses, jewelry, underwear, the outfit (all but underwear), everything, or a piece's name", "who": "self (default), the player, or a person nearby by name"} | `is_in_combat == false` | yes |
| `WearClothes` | Put on a piece of clothing (or several) on yourself, or dress someone else in it. A piece of the same kind comes off (a new shirt replaces the shirt). When asked, or on your own when what you have on doesn't suit where you are or what you're doing. *In game:* the game's own clothes: the closest piece in its catalogue, put on with its outfit tasks. | {"what": "the piece(s) to put on, described plainly: a red bandana, black heels, a white tank top (several comma-separated). For a whole look use ChangeOutfit", "who": "self (default), the player, or a person nearby by name"} | `is_in_combat == false` | yes |

### Work

| Action | What it does | Parameters | Rules | On by default |
|---|---|---|---|---|
| `CollectEarnings` | As the manager of one of the player's places: the player asks you for the takings ("what've we made?", "hand over the money"). A form opens for them to take it. *In game:* the player gets the form to collect what you're keeping from the place; it goes into their bank. | none | `is_employee == true` | yes |
| `CustomerDone` | You're a customer: you got what you came for (or they won't help you), so you go now. *In game:* you leave. | {"got_it": "yes or no"} | `is_customer == true` | yes |
| `FireNPC` | The player fires you ("you're fired", "you don't work for me anymore", "clear out your stuff"): a form opens for them to confirm. *In game:* the player gets the firing form. | none | `is_employee == true` | yes |
| `FixRoleOutfit` | The player tells you to put your role's outfit back on ("fix your uniform", "get back in your work clothes"). *In game:* you change back into your role's outfit. | none | `is_employee == true; is_in_vehicle == false; role_has_outfit == true` | yes |
| `GiveRaise` | The player gives you a raise (or changes your pay): "I'm bumping you to 300 a day". *In game:* the player gets the raise form, with the new pay they said filled in. | {"pay": "optional: the new daily pay the player said, in dollars"} | `is_employee == true` | yes |
| `HireNPC` | The player offers you a job ("come work for me", "I've got a job for you", "I need you on my crew at the club"). Use it right away, on the line where you answer the offer, EVEN IF you still have questions (pay, hours, what the work is): ask them in your line and choose this anyway. It opens a form for the player to fill in the role, pay, hours and where you work; nothing is settled until they accept it. *In game:* the player gets the hiring form, filled in with you (and anything they already said). | {"role": "optional: the job the player offered", "pay": "optional: dollars a day the player said", "description": "optional: what the job is"} | `is_employee == false; is_in_combat == false` | yes |
| `ServeCustomer` | At work: you give the customer in front of you what they asked for (the sale, the service). Once it's done, they go. *In game:* the customer gets it and leaves. | {"what": "what you give them or do for them"} | `customer_at_counter == true` | yes |
| `SetRoleOutfit` | The player tells you the outfit you're wearing is the uniform for your role ("make this the outfit for everyone on the door"). *In game:* your outfit becomes your role's: the others in your role put it on (a piece for the other sex becomes the closest one that fits). | none | `is_employee == true; is_in_vehicle == false` | yes |
| `TrainEmployee` | The player puts you through training to get better at your job ("I'm sending you to get trained", "let's level you up"). *In game:* the player gets the training form ($500 times your level; you make more after). | none | `is_employee == true` | yes |
| `TurnAwayCustomer` | At work: you won't (or can't) give the customer in front of you what they want. They go. *In game:* the customer leaves without it. | {"why": "why not"} | `customer_at_counter == true` | yes |
| `UpdateNPCRole` | The player changes your job: a new role, hours, workplace or duties ("I'm moving you to security", "you'll work nights now"). *In game:* the player gets the form to change your job. | none | `is_employee == true` | yes |

## Phone actions

What a contact can do in a text reply (one per reply). Group-only ones work in group chats only.

| Action | What it does | Parameters | Where |
|---|---|---|---|
| `BuckPlayer` | Send the player money on BuckMe (only if you really would, and only what you have: if you can't afford the whole amount, nothing is sent). | {"amount": "dollars, a whole number"} | texts and group chats |
| `CancelMeeting` | Call off a meeting you agreed to. | none | texts and group chats |
| `GiveDirections` | The player asked you the way somewhere, or to put it on their GPS: tell them, and the place goes on their map. Only a real place (from the list of real places, or one the game knows). | {"place": "the place they asked the way to: a business, landmark, street or district"} | texts and group chats |
| `GroupMeet` | Set up the group's meet-up for everyone who's in: ONLY once it's settled in the chat who is coming (each of them said yes), when, and where. One call for the whole group, not one each. | {"members": ["the ViceNet IDs (vn-...) of everyone in this group who said they're coming, you included"], "time": "when: \"now\" or a game time like \"9 PM\", \"Saturday at 9 PM\", \"in an hour\"", "where": "\"player\" to come to where the player is, or a place: a business, landmark, street or district", "bring": "optional: someone YOU (the one setting this up) bring along: a person the player knows, by name (not one of their companions, and not someone busy with something), or someone new as asked (e.g. \"one of my girlfriends\", \"an older guy I know\"); they come along and stay with you (they follow you, not the player)"} | group chats only |
| `MeetPlayer` | Agree (or offer) to meet the player somewhere. You will actually go there. | {"place": "where to meet: a business, landmark, street or district, or \"here\" for where the player is now", "time": "when: \"now\", or a later game time like \"9 PM\", \"Saturday at 9 PM\", \"in 2 hours\", \"tomorrow at noon\""} | texts and group chats |
| `PickUpPlayer` | Come pick the player up in your car (a ride): you drive to them, wait at the wheel until they get in, then drive them where they want. | {"destination": "optional: where to take them (a place name); empty = they'll mark it on the map", "time": "when: \"now\", or a later game time, a day works too (\"Saturday at 9\")", "bring": "optional: someone you bring along: a person the player knows, by name (not one of their companions, and not someone busy with something), or someone new as asked (e.g. \"one of my girlfriends\", \"an older guy I know\"); they ride in the back and stay with you (they follow you, not the player)"} | texts and group chats |
| `ShareLocation` | The player asked where you are or to send them your location ("send me your location", "drop me a pin", "where you at?"): send it. It shows on their map with directions to you, following you if you move. | none | texts and group chats |
| `VisitPlayer` | Come over to where the player is (now, or at the time you agree on: you'll only come then; you text when you're close and call out when you see them). | {"time": "when: \"now\", or a later game time like \"9 PM\", \"Saturday morning\", \"in an hour\", \"tomorrow morning\"", "bring": "optional: someone you bring along: a person the player knows, by name (not one of their companions, and not someone busy with something), or someone new as asked (e.g. \"one of my girlfriends\", \"an older guy I know\"); they come along and stay with you (they follow you, not the player)", "by": "optional: \"car\" to drive over, park nearby and walk up; \"foot\" to walk; empty = whatever fits", "intent": "optional: \"hostile\" only if you're coming over to hurt them (you hate them, a debt, a beef)"} | texts and group chats |

## Plugin actions (all experimental)

Only offered while their plugin is on (Plugin Hub). Their rules are checked in code.

### Drunkness

| Action | What it does | Parameters | When |
|---|---|---|---|
| `IncreaseDrunkness` | You actually drank alcohol just now (a beer, a shot, a cocktail, a swig from a bottle): you get drunker. | {"amount": "optional: how much (a beer or a glass of wine 8-12, a shot or a strong cocktail 15-20, chugging/several 25-40)"} | has said a line |
| `DecreaseDrunkness` | You sobered up a bit: water, food, coffee, fresh air, throwing up, or a good while without drinking. | {"amount": "optional: how much (water or food 8-15, coffee or fresh air 10, throwing up 20-30)"} | has said a line and is not sober |
| `ClearDrunkness` | You're completely sober again (slept it off, a real shock, hours later). | none | has said a line and is not sober |
| `SetDrunkness` | Set how drunk you are, when it's clearly not what it is now (you came here already wasted, you've been drinking all night). | {"level": "0 sober, 20 tipsy, 45 drunk, 70 very drunk, 90+ wasted"} | has said a line |

### Vice Hearts

| Action | What it does | Parameters | When |
|---|---|---|---|
| `AgreeToHookUp` | Agree to (or suggest) a casual, no-strings thing with the player: lovers, not a couple. | none | you're into the player |
| `AgreeToDate` | Say yes when the player asks you out / to be exclusive (or when you two decide to go steady). | none | single or casual with the player |
| `AskPlayerOut` | Ask the player to go steady with you (they answer Yes or No). | none | you've been seeing them or you really like them |
| `AcceptProposal` | Say yes when the player proposes marriage. | none | dating the player |
| `ProposeToPlayer` | Propose marriage to the player (they answer). | none | dating a while and happy |
| `Marry` | Get married to the player, here and now (you've been engaged at least a game day and you both want it). | none | engaged a game day or more |
| `BreakUp` | End it with the player (dating or casual). | none | dating or hooking up with the player |
| `CallOffEngagement` | Call off your engagement to the player. | none | engaged to the player |
| `Divorce` | Divorce the player. | none | married to the player |
| `OpenRelationship` | Agree to (or ask for) an open relationship: you can both see other people. | none | in an exclusive relationship with the player |
| `CloseRelationship` | Make it exclusive again: no more seeing other people. | none | in an open relationship with the player |
| `ConfessAffair` | Confess that you've been seeing someone behind your partner's back. | {"partner": "who you're confessing to (the player, or a name)"} | you're having a secret affair |
| `ExposeAffair` | Tell the player (or someone) that their partner is cheating, if you know it. | {"cheater": "who is cheating"} | you know about someone's affair |
| `ForgiveAffair` | Forgive your partner (the player) for cheating, and stay together. | none | you found out the player cheated on you |

### Intel

| Action | What it does | Parameters | When |
|---|---|---|---|
| `FetchPerson` | Go and get someone who is around and bring them back to the player (when asked to fetch someone). | {"target": "name or description of who to bring"} | on foot, someone else is around |
| `DeliverMessage` | Walk over to someone who is around and pass on a message (from the player or your own). | {"target": "who", "message": "what to tell them"} | on foot, someone else is around |
| `EndVisit` | You came to see them on your own for a short visit and you're here now: use it when you're heading off (what you came for is said, or they tell you to go, or you've had enough). Say a quick goodbye with it. | none | here on a short visit you made on your own |
| `CancelErrand` | Drop the errand you're on (fetching, delivering, going to meet). | none | on an errand |

### Sever

| Action | What it does | Parameters | When |
|---|---|---|---|
| `LendMoneyToPlayer` | Lend the player money; they owe it back. Only if you trust them and can afford it. | {"amount": "dollars", "why": "what it's for"} | debts on |
| `PutOnTab` | Let the player owe you for something instead of paying now. | {"amount": "dollars", "for": "what"} | debts on |
| `DemandPayment` | Tell the player it's time to pay what they owe you, with a deadline. | {"deadline_min": "real minutes the player gets to pay (empty = the plugin's default)"} | the player owes you |
| `Extort` | Shake the player down: they pay you or there'll be trouble. Only if you're the type and have the upper hand. | {"amount": "dollars"} | debts on, not police |
| `ForgiveDebt` | Let the player off (some of) what they owe you. | {"amount": "dollars to let go (empty = all of it)"} | the player owes you |
| `BorrowFromPlayer` | Take money the player just sent you as a loan you'll pay back (not a gift). | {"amount": "dollars"} | the player has sent you money on BuckMe |
| `RepayPlayer` | Pay back (some of) what you owe the player. | {"amount": "dollars"} | you owe the player |
| `StartBrawl` | Start a fist fight (no weapons). Only when it's that kind of moment: an insult, a bet, a grudge. | {"target": "who to fight; empty = the player"} | fists on, on foot |
| `SetCombatStyle` | Change how you fight from now on: aggressive (never back down), cautious (get out when it goes bad) or normal. | {"style": "aggressive \| cautious \| normal"} | fists on |
| `Rest` | Take a breather: sit down somewhere nearby when you're worn out. | none | fatigue on, on foot, tired |

### Crime Syndicate (VIper mod)

| Action | What it does | Parameters | When |
|---|---|---|---|
| `SyndicateCallBackup` | Call in backup from the boss's syndicate (up to 3 armed soldiers come and follow the boss). Use when the boss asks you to get the crew / backup / the boys, or trouble's coming. | none | you're in the player's crime syndicate, or with the player (2.1.58) |
| `SyndicateSendBackupHome` | Send the syndicate's backup soldiers home (all of them at once; the mod can't send just one). Use when the boss tells the crew to go home, stand down or that they're done. | none | you're in the player's crime syndicate, or with the player (2.1.58) |
| `SyndicateSendMeHome` | As one of the boss's backup soldiers with them: go home yourself (only you), when the boss tells YOU to go home or that they don't need you any more. | none | you're one of the syndicate's backup soldiers with the player (2.1.59) |
| `JoinSyndicate` | Join the player's crime syndicate as a soldier: only when they ask you to join their crew (or you ask them) and you say yes. | none | the player runs a crime syndicate, you're close and not a cop |

