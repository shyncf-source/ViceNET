# ViceNet changelog

## 2.2.40

**Replies to you were held up for minutes (a 2.2.39 regression).** The "ask you for help in person" check added in 2.2.39 rebuilt the whole contact list from a copy of every person in your save, once per contact, for every rule of every action, for each person you spoke to. With a big save one reply took minutes: in the 2.2.39 log, "hey" to Enrique waited from 08:07:54 to 08:10:04, and "hello" to Rafael was never answered. It now checks only the person in front of you, and the person store is read in place. The same check on a test save of 1,500 people went from about 13 seconds to under 0.1 seconds.

**Memories only for things that matter.** Before anything goes to the memory model, every event now gets an importance from 0 to 10 for each person who was there. No AI call is used to decide.
- **0, ignored:** greetings, thanks, goodbyes, acknowledgements, standing near someone, schedules and arrivals, weather, traffic, movement and packages.
- **1-2, short-term only:** ordinary talk and minor requests stay in the conversation history, which is used for what's said next.
- **3-4, diary notes:** used when they next write a diary entry, with no memory call. A diary is still written only when something meaningful happened.
- **5 and up, a memory:** names given, promises, money and gifts, personal facts, jobs, favours, threats, romance, fights, quest steps and outcomes, deaths. "Remember this" is always kept.
- Overheard talk counts three lower than for the people in it. Witnessed violence counts in full.
- Someone who only saw or heard something significant gets the plain record of it, from the 2.2.39 attribution, as their memory, without a memory call. Only the people it happened to get a written memory. The same event never makes two memories for one person.
- Stretches already queued are checked again before their call, so the old backlog isn't processed.
- The memory writer is told not to guess at anyone's intentions or invent things that weren't said or done.
- Settings → Memory: the importance needed for a memory (default 5) and for a diary note (default 3).

**The player first.** Memory, diary and bio calls for people nobody's talking to wait while a reply to you is being made (bounded, at most 20-30 s). Your reply never waits for them.

**Every line you say to someone is tracked.** It stays open until they answer, until it's legitimately over (they're gone, too far, in a fight), or until you say something newer. If an answer didn't come for a reason that passes (an AI error, the game not answering for a moment, the line replaced, an empty reply), it's tried once more by itself. The reason is kept for every one that never came.

**Lines not said aren't recorded as said.** "Much the same as was just said" is now checked before the line goes into the conversation history. Before, the line was recorded and then dropped.

**Name checks for memories are quiet and cheaper.** The "doesn't know X" name check ran for everyone near every schedule or arrival event and wrote hundreds of log lines a second. It no longer runs for events that make no memory, writes nothing to the log on the memory side, and no longer copies every person in the save for each line.

**Arrival for people walking somewhere** (everyone but companions, whose movement is unchanged):
- Each walk has an arrival radius by what it's for: 1.8 m (6 ft) to a person, 1.5 m (5 ft) to a spot.
- A walk to a person is aimed at a free standing spot beside them, never the spot they stand on. It's the game's safe spot for a person (GET_SAFE_COORD_FOR_PED), on their floor and 1 to 3 m (3 to 10 ft) from them. Each person walking to the same one gets a different side.
- Arrival is checked before any stall or recovery. Close enough and stopped counts as arrived (a car, a table or a crowd in between): 3.2 m (10 ft) from a person, with a clear line to them; 2 m (7 ft) from a spot.
- Never on another floor (more than 1.6 m / 5 ft of height apart), and never without a clear line to the person beyond 1.2 m (4 ft).
- Someone who walked right into the person is stopped and takes one step back to a free spot.
- Once someone has arrived, the same order again is ignored while they're still close: 3 m (10 ft), or 5 m (16 ft) in the first 3 seconds. A small step by you doesn't start them walking again.
- The person moving on more than 3 m (10 ft) gets a new standing spot, at most every 2.5 s.
- An unreachable destination fails after 20 s with no progress ("unreachable"). There are no teleports, and collision is never turned off.
- Arriving stops only their walk, never a fight or a fear reaction.
- ViceNet.exe ignores stale reports from an older walk, and counts an arrival reported twice once.
- Someone who came to say something and has been standing with you (4 m, 13 ft) for a while says it, even if the part that brought them never asked for the line. A visit's own arrival line is unchanged.

**Dashboard.**
- Debug → Context & tokens:
  - Memory eligibility: counters, the latest decisions (event, importance, decision, why, witnesses, memory call or not, memories made), and an opt-in cleanup of old memories that only record a greeting. The cleanup shows a dry run first; memories it sets aside are kept on file and can be restored.
  - "Your lines and their answers".
- Locomotion: every walk's request, owner, state, distance to the target and to the standing spot, arrival radius, speed, re-aims, arrival, the line still to be said, and why they haven't stopped.

**What wasn't changed, and native findings.**
- Companion movement isn't changed: formation, breadcrumbs, route recovery, doorways, driving and following.
- The native map in build 1.0.2.1 names the two route natives ViceNet uses (0x42DF04CF8F2D2B40, 0xE2890029CD45BC3A) differently from VIper's table. VIper's table has them as nav-to tasks; the map's guessed names call them shark-circle tasks. Their last argument isn't documented, so no stopping range is set through them. Arrival is ViceNet's own check, as above.
- TASK_GO_TO_ENTITY has a documented stopping distance and is still the fallback.

## 2.2.39

**Fixed from 2.2.38:** "Asked for help in person" could never trigger. The rule behind RequestAssistance read a value that was never set, so the action was never offered. It's set now.

**Action retrieval: every weight is a setting.** Settings → Framework → Action retrieval:
- The weight of each signal: what was just said, the open request, the conversation, places and people just named, what's on their mind, and what they're doing.
- How many recent lines count as the conversation.
- How clear an ask must be for the action to be required on the list.
- The lowest score that gets in, and the share of the best match an action must reach.
- The most actions for each kind of line (greetings, NPC to NPC, normal, tasks, groups).
- A lean per action, for example `ChangeDestination:+2, BringFriend:-3`.
- "Back to the defaults" puts them all back. Each line's scores show in Debug → Context & tokens → "actions why".

**Companion casual quests** (Settings → Quests, on by default):
- Your companion can ask you in person for something small to do together today: no long trip, 1 to 3 steps, half a game day.
- Companions can also be part of other jobs.
- They're never on the receiving end: no step hands them a thing, money or a car, and none takes them away from you (escorted, dropped off, recruited). A job that breaks this is rejected and IntelEngine writes another.
- Off: companions are never part of a job, as before.

**The game's own clothing slots**
- When Hot-CofVIe is installed and has written its catalogue, ViceNet reads each item's slots from it. The catalogue is read from the game's item database: on your PC, 4,859 items with shirt 025DD593, legs 7B3AF719, feet 85FC2386, head A037E99F, helmet 54C8D2BE and so on. The slot names come from Hot-CofVIe's categories.ini.
- Two items replace each other only when they share a slot. A dress (shirt and legs slots) replaces the shirt and pants but keeps the jacket.
- Without Hot-CofVIe, slots come from categories, as in 2.2.38. Nothing of Hot-CofVIe's is shipped and it isn't required.
- IS_META_PED_USING_COMPONENT (0xB9548C32BD16DC09, in build 1.0.2.1's native table) is now called. What its hash argument means isn't documented, so ViceNet works it out on real people: it asks with slots and with item ids, and keeps whichever matches what they're known to wear, twice in a row.
  - Once worked out, it's a second check after each outfit change.
  - If it faults or never matches, it's turned off.
  - Its state shows on the Outfit tab.

**Who a line is said to (dialogue recipients)**
- Lines are routed by actor, never by name. Not knowing someone's name, no introduction or no persistent record never decides who can be spoken to. Names stay masked in the prompt.
- Every line gets compact references to the people around, with what's theirs: "[A2] unknown woman: with Jason (his companion); rifle on her back". The rifle is hers, not Jason's.
- **Unsolicited lines** (reactions to what someone did) go to whoever the line is about, then the conversation partner, then who's close. The player gets no automatic priority.
  - The model can correct this in the same reply with a first line "TO: A2". It's resolved before the line is played; no extra call.
  - The speaker turns to the new listener, never out of a seat, a lean or furniture.
- **Someone gone before the line:** another fitting person only, otherwise the line is dropped. It never goes to the player instead.
  - The Game Master's event reactions went to the player whenever the one they were about wasn't there. They no longer do.
  - The crash reactions of a driver you weren't riding with went to you. Now they go to their passengers, or they say it to themselves.
- **The recipient answers.** Dana → your companion: your companion answers Dana, and Jason isn't pulled in.
- **API:** /api/v1/dialogue/respond and /api/v1/dialogue take any of a person's IDs (ped id, ViceNet ID, key, UUID).
  - `"target":"auto"` lets the recipient be chosen.
  - A target that isn't around is now an error (404), never the player.
- **Debug → Locomotion & talk → Dialogue routing:** who was asked for, the candidates, who it went to, why, whether their name is known, any fallback and why, and who answers.

**Combat, fear and friendly contacts**
Traced causes and fixes, all checked against build 1.0.2.1's native table:
- **Hostiles who walked up and waited:** after the attack order, their arrival line put the conversation package and a "face" turn on them. That replaced the game's combat task, so they stood there until you drew.
  - Someone ViceNet set on a fight now keeps it: no talk package, turn or walk replaces it.
  - An attacker with a gun in their inventory draws their best one at once (GET_BEST_PED_WEAPON, SET_CURRENT_PED_WEAPON); with none, fists.
- **Fear reactions lost after dealing with ViceNet:**
  - An attack, a fist fight or a talk-down blocked the game's ambient reactions (SET_BLOCKING_OF_NON_TEMPORARY_EVENTS) and never gave them back. Each block now has an owner and a lifetime and is given back: 10 s after the fight ends (at most 5 minutes), or 1 minute after a talk-down.
  - The calm near an unarmed player is dropped the moment there's danger nearby: shots fired, an explosion or a fight within 50 m (IS_PED_SHOOTING, IS_EXPLOSION_IN_SPHERE, IS_PED_IN_COMBAT). It stays dropped for 15 s.
  - Someone fleeing or cowering from a real threat keeps the game's fear task: no conversation package, turn, walk or spot activity replaces it. Companions are left to their own script, unchanged.
- **Friendly contact protection:** someone in your contacts AND Friend or closer never attacks you. It's checked in one place (canActorAttackTarget):
  - The AI isn't offered AttackPlayer for them.
  - Every attack, fist fight, drive-by or aim at you that any part of ViceNet (visits, quests, business visits, API mods) tries to send for them is refused before it's sent.
  - A hostile visit is never started for them; IntelEngine is told and picks someone else.
  - In the game, ViceNet.asi refuses the order too. If one of them is found in the game's own combat with you (a bump, gunfire, a group fight), that fight is taken off them: they back away, or cower if you have a gun out.
  - They still fight real enemies, defend themselves and flee. Falling below Friend through what you really did ends the protection; a mood never does.
- **Debug → Locomotion & talk → Combat, fear and friendly protection:** each person's fight and fear state, target, weapon, level, contact, protection and owner, plus the refused and interrupted attacks. Only changes are recorded.

**Who did what (memory attribution)**
- Each person's memory is now written from the event's roles, from where they stood. "[you overheard] Jason said to an unfamiliar man: 'Back up.' (asked or told; whether it was done isn't known from this)" — never "he told him".
- A written memory that swaps who said it, or turns something overheard into "told me", isn't kept. The plain record of the lines is kept instead; no extra AI call.
- Memories keep the IDs of the events they came from. A memory that contradicts its events is never recalled or copied into a diary.
- The memory and dialogue prompts say a request isn't proof it was done, and that a look or reaction nobody saw is an impression, not a fact.
- Shouts and muttering overheard are remembered with the speaker's name only if it's known.
- **Debug → Context & tokens → Who did what:** look someone up to see their memories with the events behind them (initiator, recipient, subject, executor, what was said, how it was given to them), plus the replaced summaries.

## 2.2.38

**Actions follow what was asked, not who's standing there.** In your last session, BringFriend was offered on 83 of 173 lines, every line got exactly 3 actions, and Wanda never got ChangeDestination when you asked her for the GPS.
- Actions are now retrieved from the conversation. The strongest signal is the line itself; then an open request still being followed up ("did you set it?", "do it now", "HELLO?"); then the last few lines and the places and people just named; then the situation (it no longer decides on its own).
- An action asked for explicitly is required on the list, with its parameters. ComeAlong, CalmDown and Surrender aren't forced onto every line any more.
- Retrieval uses all of an action's metadata, including mod actions' aliases, intents and examples. The number varies: up to 3 for a greeting, 6 normally, 10–12 for a task.
- An open request is tracked per person (requested, agreed, attempted, done, failed). If they say it's done when no action ran, the next line says so plainly, so they can't just claim it again. If one of the request's actions fits the reply, it's picked once.
- ChangeDestination works on foot too (a follower or someone within 12 m), not only riding with you. Its description says it marks the place on your map/GPS. When it fails, the failure is reported back to them.
- Debug → Context & tokens → "actions why" shows, per line, the concepts found, the open request, the names referenced, and each action's score with why it was required, picked or left out.

**Bios and diaries**
- Dynamic bios are retired. A bio is written once (or when you ask), and becoming persistent keeps an existing bio. How someone changes over time goes into their diary. The per-person switch on the dashboard is replaced by a note.
- Diaries are written only after something meaningful: new memories of theirs since their last entry that were important (or about a death, a fight, a job, money, a gift, a date, a promise...). A death, a fight or being hurt makes them eligible sooner. No new event means no entry and no AI call.
- Each entry is sent only what's new (never the same memories twice), their previous entry, the relevant part of who they are, and a one-line where/when. The full persona, world report and history are no longer sent.
- The second AI call after every entry (which rewrote the public profile) is gone. In the same reply the entry can return MOOD / OPINION / GOAL lines when those really changed. The mood goes on their face; opinions and goals are kept as memories.
- A recent diary entry comes into a conversation when the line is about how they've been or feel, or about what the entry is about.
- Debug → Context & tokens → "Cost by job": calls, tokens and cost per AI role.

**IntelEngine**
- New AI role "IntelEngine (quests & business)". Defaults: OpenRouter openai/gpt-oss-120b, temperature 0.3, reasoning low, 4096 tokens, 60 s, JSON output, 1 retry.
- Jobs, business visits, business-event outcomes and staff money events use it. If its provider has no key, the dialogue model is used, as before.
- Each role now has reasoning effort, JSON output and retries settings (LLM Roles page).
- A reply that should be JSON but isn't is asked for once more. Each failure is kept with the provider and model and shown in Debug → Context & tokens. A provider that rejects the JSON-output parameter is asked without it afterwards.

**Business**
- **Casualties on a visit:** when one of the visitors goes down, the rest and your staff remember it, and their lines know it. If the leader goes down, the next one standing speaks for them. If half or more are down and nobody's fighting, the visit ends with the rest leaving.
- **About the Place:** what you wrote about a place is found by where the place is, not only its exact name (a renamed workplace keeps it).
- **Visit types fit the place:** customer complaints only where customers come, private-event bookings only at venues, no deliveries to a home. This applies to the stock visits used when the AI fails, too.
- **Employees, several at once (Employees page):** tick them, then fire, put the uniform back on, or let them wear their own clothes.
- **Workplace spots:** remove, archive (never used or re-learned) or restore each spot (Debug → Staff & cars).
- **Uniforms:**
  - A role has a men's and a women's uniform, each set from someone of that sex wearing it. With only one set, the other sex gets the closest matching pieces, as before.
  - An employee counts as in uniform only once it's really on. Before, a refused uniform still counted as worn, and was never tried again on that body.
  - The uniform's state per employee (applying, applied, failed, incompatible) shows on the Employees page. A failed one is tried again after 2 minutes, up to 3 times.

**Asked for help in person**
- Someone you know (a contact, not a stranger, an enemy or a companion), talking with you, can ask you for help (RequestAssistance). IntelEngine writes the job the same way as a texted one, and they say it to your face. You answer in conversation (AcceptAssistanceQuest / DeclineAssistanceQuest), and the answer only stands when your own line says yes or no. There's no text, and one notice.
- Finishing a job someone gave you moves how they see you once per job, in the relationship ledger (less each time for the same kind of thing that day).
- Settings: Quests → "Asked for help in person", and the minutes before the same person asks again (45 by default).
- Companions still never give jobs. The spec's "companion casual quests" weren't added, because they conflict with that rule.

**Outfits**
- **Clothing slots:** a new piece replaces what's in its slot (a hoodie replaces a sweatshirt, a helmet replaces a cap), and a full-body piece replaces what it covers. A jacket still goes over a shirt.
  - The slots follow the game's layers. The slot hashes published by other tools weren't used: they couldn't be checked against this build.
- **A replacement that didn't go on:** what it was replacing is put back on, so nobody is left without a shirt because the new one was refused.
- **Dashboard "change":** now one transaction (old piece off, new one on, verified). Before, the old piece came off first, on its own.
- **Face check under a hat:** a hat only excuses one or two missing hair pieces. A cap that took the face with it is now caught and rolled back.
- **Outfit tab changes:**
  - Permanent by default: kept on them and put back after a respawn or a restart, companion or not.
  - Temporary: only for now.
  - Uniform: becomes their role's uniform.
  - Each person keeps their last 10 outfit changes and their last outfit verified with their face whole. The full verified result (applied, refused, put back) comes back to the dashboard.

**Independent NPC navigation (companion movement unchanged)**
- People ViceNet sends somewhere on foot who aren't your companions are supervised:
  - A failed walk is asked for again after 10 s.
  - A second failure on a far trip sends them by their own car; on a near one, to a reachable spot nearer the goal.
  - A third failure leaves them where they are (never a teleport).
- In ViceNet.asi, only for non-companions: a long walk that's still moving no longer times out at 90 s, and the route is asked for again at most every 8 s.
- Companions' follow, formations, tracking, obstacle avoidance, catch-up, cars, overflow cars, stealth and escort are unchanged. New regression tests check that a companion is never sent off or picked up by it.
- Debug → Locomotion & talk → "Independent trips".

## 2.2.37

**Dialogue prompts: about 78% smaller, same facts.** Your last session's dialogue calls had a median of 13,000 input tokens. The actions list alone was 18,600 characters: every eligible action with its full description, then all their names again.

Each dialogue line's prompt is now compiled for what it needs. In the integration test the compiled median is 2,096 estimated tokens against 9,604 for the old layout (78% less). Not measured in game yet.

- **Profiles** (decided without an extra AI call): simple (greetings, short replies), ambient (NPC to NPC, muttering), standard, task (a quest, business, staff, clothes, money, a visit's reason), complex (a group, the past). Each has a token budget, set in Settings → Framework.
- **Within the budget, what's cut first:** knowledge, then things and spots around, then cars, then other people's details, then low-ranked actions, then duplicate events, then low-ranked memories.
- **Never cut:** who's talking to whom, the line itself, what they came to say, the quest step, money direction and agreements, posture and activity, the fight, who they know by name, and the actions the situation needs.
- **Actions:** eligibility rules first (unchanged), then ranked by what's being said and done. A normal line gets 3 to 8, a task up to 12, and none are forced in. Each is a one-line compact form (Name(params): what it does), and the "use ACTION only when an action is really needed" instruction is said once (the repeated list of names is gone).
- **An action they commit to that wasn't on the shortlist** is still found after the line: its name in the reply, or one small selection call over the closest few eligible ones (only in that case). The whole registry is never sent.
- **What else is sent, and when:**
  - One compact world line (time, place, indoors/outdoors, weather, temperature). The weather is detailed only when it's raining or being talked about.
  - Cars around only when they're in a car or it's about cars.
  - Things and interaction spots only when the line is about them or it's a task.
  - Phone numbers only when numbers or calls come up.
  - Knowledge items only the ones the line is about (the knowledge base itself is untouched).
  - Memories: 1 for a greeting, 2 for ambient talk, 4 normally, 6 or more for a question about the past.
  - The "never forget" memories about who they're talking to and what's said come first.
- **One events list** instead of three overlapping ones, with duplicates removed and technical entries ("got package ViceNet_…") dropped. The history keeps the last 8 exchanges, as an append-only block so prompt caching keeps working.
- **The rules are said once,** in a compact system part. It is stable for everyone first, then who this person is: cached per character.
- **If you've edited the old dialogue prompts,** lines keep using the old layout with your edits. Yours aren't edited, so the compact layout will apply.
- **Turning it off:** Settings → Framework → "Dialogue context optimization" off sends the old prompts, unchanged.

**External mods and API actions**
- Ranking runs over the whole action registry: built-in, file, API and plugin actions, ranked the same way, with no whitelist.
- A mod action's retrieval metadata is derived from everything it was registered with: name, description, parameters and their descriptions, category, tags, and what its eligibility rules look at. It's cached, and updated the moment the action is registered, changed or deleted. Deleted actions never reach a line.
- New optional metadata on POST /api/v1/actions: compactDescription, intentTags, contextTags, categoryTags, priority, examples, requiredContext, alwaysInclude. alwaysInclude is still subject to eligibility, the action cap, the budget and requiredContext.
- Parameter enumerations are only sent for shortlisted actions. The original schema still validates every call.
- Eligibility rules and the execution contract are unchanged. Existing mods work without modification.
- New optional metadata on POST /api/v1/decorators: includeInDialogue, topics, npcStates, priority, tokenBudget, essential, actions.
  - A decorator asking to be in dialogue (or tied to a shortlisted action, or matching the topic) is called with the speaker and added within the budget.
  - Essential ones are never cut; others are trimmed at a sentence boundary, never mid-way.

**Dashboard**
- Debug → Context & tokens shows each line's profile, estimated against budget, the tokens the provider reported (and cached), the actions selected out of those eligible, the biggest parts and what was cut.
- With "Context debug logging" on, it also shows the compiled prompt next to the old layout. The AI call log carries the same breakdown.

## 2.2.36

Includes PR #109 (companions' long guns: the trunk fix, the strap and the gesture), merged in with no changes.

**People who come over to talk say what they came for**
- Why someone came over (a visit, a business visit, a job's contact calling out, ApproachPlayer, GoOver to say something) is now a conversation intent, kept against the person's record (a respawn or relink doesn't lose it).
- It counts as said only when a line carrying the reason was actually played to you. "Hey, how are you?" no longer clears it. A line that was cut off, expired in the queue, dropped as out of range or stopped by a guardrail leaves it owed.
- If you speak first, their answer is told to acknowledge what you said and bring up the reason in the same line. They introduce themselves only if they've never met you.
- An opening that never came across is tried again when it fits: within 8 m, you not talking, 12 s apart, at most 3 tries, never over you. If you're away it's deferred.
- Visits: the arrival line and its delivery are tracked separately. A visitor's other lines are held only until the reason is really said, not merely asked for.
- Lines prepared ahead belong to the encounter they were made for. One from an earlier visit is never said in a new one.
- ApproachPlayer takes a purpose (said on arrival, owed until said). Without one it's still just a silent approach.
- GoOver to the player now follows you as you move (it used to walk to where you stood). Going over to say something no longer allows the quiet option. Going over to look at something can still stay silent.
- A walk-over that failed is no longer treated as being there. A line meant face to face isn't said from more than 12 m away.

**Outfits: verified, one change at a time**
- Every change (WearClothes, ChangeOutfit, ChangeOutfitItem, taking things off, dressing for a place, kept-outfit restores, role outfits) now runs as one operation per person, start to finish:
  - read, apply, wait for the game, read again;
  - check their own face, hair, skin and hands right after, at about 3 s and, if anything was unstable, at about 5 s;
  - put their body back if needed. If a body part still won't stay, the clothing just put on comes off again, is remembered as clashing with their face, and is never put on them again;
  - check which requested pieces are really on, then save.
- Only pieces that really went on are reported, published or remembered. A skirt the game refused is never "worn". Partial results say so ("put on the blouse; couldn't put on the skirt").
- If what they agreed to put on didn't go on, they say so in one line. A change that works needs no extra AI call.
- An outfit that wasn't stable is never saved as a companion's kept outfit. An automatic restore never runs over a change in progress.
- A skirt or dress request never gets pants, jeans or shorts. A kind of garment with no category of its own picks nothing rather than something random.
- A piece known as clothing only from someone else's reading is never taken off a person whose own body was never read (it could be their hair).
- The old respawn-based changeOutfit is confirmed unreachable (a test guards it).

**Quests: talking about the right thing, and money changing hands once**
- SpeakToNPC can have a topic. A job step whose own words name a subject ("Confront Ray about the money he owes") gets it automatically.
- Such a step is done only when the topic was really brought up (by you, if required) and they answered to it. Greeting Ray no longer completes "confront Ray".
- Each line is judged only when it could matter (one short question, as PersuadeNPC already did). A judgement that comes back after the step moved on is thrown away.
- Nothing changes hands on a greeting any more:
  - CollectMoney needs the money talked about and the payer agreeing. A refusal or "give me more time" is shown and nothing is paid.
  - TransferMoney needs you to offer the money in a line to them.
  - Item hand-overs need the item mentioned.
- Every payment and hand-over is a record on the quest (who to whom, amount or item, reason, status), saved with it, and made at most once per step across reloads, restarts and retries.
- One left half-done when the game closed is marked uncertain, never retried on its own, and can be settled on the Quests page.
- Memories come from that record with names ("Ray paid Jason $500 (Ray's debt)"), never an ambiguous "you". A payment this game build can't really make is recorded as a ledger entry, not as a real one.
- Quests can branch: `onSuccess`, `onFailure`, `onDecision` (an option leads to its own steps), `endsQuest`. Without them, steps run in order as before.
- New step VisitPlayer: someone comes to you (or to a place of yours) and tells you why, through the existing visit system.
  - Done on arrival, or once the reason was really said (and you answered, if required).
  - The visitor never becomes your companion from it.
  - After a reload the visit is brought back without repeating an opening already said, and an opening that was cut off is said again.
- The debt_collector template now finds them, has it out about the debt, collects once they agree, then reports back.
- New templates: Protection visit (business_protection_visit) and A favour in person (personal_assistance_visit). In both the giver comes to you; there's no text offer.

**Business visits run as quests**
- A business visit at your place now also gets a quiet quest, started at once with no phone offer:
  - they arrive and their opening (the actual demand) is really said;
  - you talk it over;
  - you decide;
  - the yes or no ending happens;
  - they leave.
- The decision is judged from your words. BizAgreed and BizRefused still exist, but they only stand when you really said yes or no (or stalled 3 minutes for a no). A visitor can't declare that you agreed.
- The money is recorded once, with names.
- The visit's own notice stays the one notice. These encounters don't count toward your active-jobs limit.
- The world side (spawning, the drive, walking up, a fight with your staff, the fight if they turn on you, leaving) still runs in the business-visit code. An ending happens in one place only, whichever side gets there first.

**Dashboard**
- Debug → Locomotion & talk shows why people came over (state, tries, what happened) and the recent outfit changes.
- Quests show each mission's money and item records, with buttons to settle an uncertain one.

## 2.2.35

**Companions dying at a rooftop bar.** The log showed what happened: companions who got stuck or left behind on the roof were teleported ("brought onto your path", "put beside you" after the lift, "2 m behind you") to spots with no floor under them, beyond the railing or on crumbs laid in the lift shaft, and they fell. Now:
- every companion teleport (catch-up, the 20 s stuck fallback, after the lift, the ladder step-off, Teleport All) first checks the spot with the game's safe-ground native: ground within 2.5 m that's on your level, or nobody is moved (they stay where they are, and it's logged);
- crumbs laid while you ride a lift are never used as landing spots, and "your path behind you" only uses crumbs on your own level;
- a companion's death now logs whether ViceNet moved them in the 8 s before, whether there was a fight, and how far above or below you they were.

**Locomotion phase 3 (ViceNet.asi)**
- Close range is no longer "with you": a companion 2 m away on the other side of a wall, a car or a door (another interior, no line of sight, another level) isn't left standing; after 2 s separated they take your path, through the same doorway.
- Stuck and progress are judged by the distance to their formation spot, not to you, so recovery works at 1-3 m too (it needed 4-6 m before).
- The formation is a preference: a companion whose formation spot isn't standable ground (inside a parked car, a wall, a counter, a doorframe) or who is separated from you goes single file behind you, and back to their spot once it has been good ground for 4 s.
- Recovery is staged and never alternates between the same two spots: climb, a side step only onto checked ground (one side, the other, further; a failed side isn't tried again for 20 s), the route planner, then your path. A catch-up teleport only after all of that, and only onto safe ground.
- Debug → Locomotion & talk shows each companion's nav mode, distance to you and to their spot, whether something is between you, and the recovery step.
- Not used: shape tests, NAVMESH path requests, TASK_FOLLOW_NAV_MESH_TO_COORD, door-state natives. None are verified for this build, so nothing relies on them.

**Interaction-based staff sandboxing**
- An employee's work activity now starts from a place, not an animation: a spot at the workplace where that kind of work was seen done (counter, bar, shelf, wall), free and unreserved, is reserved, walked to, and the game's own scenario point there plays the animation.
- A scenario that needs furniture (counter, bar, shelf, wall, lean, table, desk, seat, workbench, car lift, window, shopkeeper) is never played where they stand. With no learned spot, the game's nearest point by their work spot is used; if there's none within 6 m, nothing plays and they just stand.
- Only free-standing scenarios (arms crossed, inspecting, sweeping, clipboard) play in place. The phone activity uses the standing phone scenario, not "counter texting".

**Conversations keep what people are doing**
- A line no longer turns anyone out of a seat, a lean or a work scenario, companions included (the face command turned companions and anyone who had stood up once before). Only StandUp gets them up.

**Dialogue routing**
- A line said to you is yours to answer. Companions and the speaker's company no longer chime in at random. Only someone the line names may react, and then as a remark of their own, told not to answer for you.
- A queued continuation is dropped if you spoke since, or if the speaker is gone or dead.
- Questions: only a real question triggers an automatic answer ("right?", "you know?", "who knows?", "why not?" don't count), and the same question to the same person is answered once (90 s).

**Talking to someone whose name they don't know**
- No more "Hey, that woman, …": if the unknown person is the one they're talking to, a name used to address them is dropped ("Hey Tiana, want a drink?" → "Hey, want a drink?") and otherwise becomes "you" / "your". "That guy" / "that woman" is only used when they talk about someone else. This also applies in GameMaster scenes.
- The prompt no longer hands them the name of someone they don't know (TargetNameKnown); they're told to talk to them as "you", never by a label or their job.
- Introductions: after 3-5 lines between two NPCs who don't know each other's names, one may introduce themselves (a suggestion, not forced). When they do, the listener learns the name, it is kept, and `npc_introduced_self` is emitted. Deferred after two misses, dropped after four.
- Overhearing: a first name that two people around share no longer teaches the listener both names; only the full name counts then.

**Activity sessions**
- An interrupted activity resumes to its previous status instead of being announced as newly recognised again (the same "out for food" over and over). Dead people, and people gone for more than a minute, are dropped from its participants.

## 2.2.34

- Nobody becomes your companion unasked. BecomeCompanion, FollowPlayer and FollowPlayerInCar are only offered to (and only carried out for) someone you, or one of your companions, asked to come along in the last 2 minutes ("come with me", "you coming?", "get in", "follow me", "I need you to have my back"...). Marquise, yelling at you from his car in a traffic jam, had picked BecomeCompanion and joined you.
- A visitor only joins you on arriving when you asked them over (you texted them to come, a plan or meeting you made, the dashboard, back from an errand you sent them on). Someone who came on their own, or because another person sent them, arrives and talks, and you can ask them along.
- Decorators `asked_along` and `with_player_or_asked` for action rules.

## 2.2.33

- The ViceNet app on the game phone's own display is back. Opening it froze the phone screen script (VISE: "Luau execution budget exceeded" in vicenet_phone_screen.luau) and ViceNet fell back to its panel over the phone: a preview with an accented letter ("Loja of Conveniência") was cut longer than asked, so the loop that shortens a chat's name and preview to fit never ended. The cut now never runs past its length, and both loops shorten by one letter every round.

## 2.2.32

- Merged PR #103 (companion menu Give... / Take..., the bag on the player's back) with 2.2.31. The one clash: a companion let go while riding in your car still keeps their seat (2.2.28), and the bag they carry for you is now kept for them in either case.

## 2.2.31

- Merged PR #102 (companion menu: hand-overs in talk, held items, guns named) with 2.2.26-2.2.30; ViceNet's new walking code also keeps what's in a companion's hand.
- Jobs: IntelEngine no longer rolls dice on top of its 40-minute gap (a 1-in-3 roll per try stretched it to hours), and the log now says why a job is held back (a fight, wanted, too many waiting or running, the plugin off).
- Invitations: an accepted one is no longer dropped because the person was missing from one game update (they must be gone 90 s); a reply that turns it down ("I'm good") doesn't count as asking; someone who agreed to come along rides with you instead of taking their own car.
- Companions sneak with you: crouching no longer means standing still. They follow you crouched while you move (where the game keeps a ped's crouch while walking: tried once per session and logged; otherwise they walk and crouch when you stop), stop and crouch when you stop, and stand when you do. "Keep quiet" / "sneak with me" works without crouching; "you can talk normally" ends it.
- Stealth and caution (crouched, told to keep quiet, warned off by the game, gang ground): companions whisper with their mood kept (an annoyed whisper), checked again before the voice is made; only people within 4 m hear the words; background scenes, reactions and chains wait; they don't announce it. Fights come first.
- Follow in car: a driving supervisor in ViceNet.asi (every 200 ms): one driving task kept instead of a new one every 6 s, speed set from the gap and closing speed with early braking, slow approach and stop at a stopped car or the road near you on foot, convoy gaps per companion, driver seat checked, not put back in a car while hurt, fighting, told to get out or with someone else at the wheel, sessions with ids so an old one can't undo a new one. Companions' car speed is a ceiling (55 by default for new setups). The game's own follow / escort tasks can be picked in Settings (untested in this build).
- Your crew never fights itself (2.2.29) and the AI-off message (2.2.29) and thoughts removal (2.2.30) are carried over.
- Debug → Stealth & driving.

## 2.2.30

- Inner thoughts removed altogether: replies no longer include a THOUGHT line, so the spoken line comes sooner, and no separate AI call is made for thought triggers. Nothing about thoughts is kept, shown or put back into prompts; the setting is gone from the dashboard and the in-game settings page.
- Live Feed: every line that came from an AI call shows the kind of call right after the time (MEMORY, GAMEMASTER, META, DIALOGUE, ACTION, CHARACTER BIO...), the same way on every line; provider, model, time and cost follow the line. Lines that used to show no tag (quick bios, Game Master lines) are now matched to their call.

## 2.2.29

- Story missions with the AI off: no message about it in the game any more (not the switch's own notice, not "AI is switched off" from each line, push-to-talk or scene). It's only written to the log.
- Your crew is never hostile to itself: an employee fighting another employee or one of your companions is taken out of the fight and the hit is undone; the AI can't pick an attack, aim, brawl or warning shots against your crew.
- Parked ViceNet cars go beside the road, never in a lane: one placement service (offset off the road node and checked against the lanes again, not on another car or another ViceNet spot, checked again right before the car is made, nothing placed if nowhere is safe) for business visitors, customers, job vehicles and NPCs' own cars.
- Situational awareness: what's going on is recognised from the game (time together, dining, drinks, shopping, a ride, a fight, a suspected robbery, running your business), with confidence, evidence and everyone's part; it survives a short stop; people's lines and GameMaster scenes get it as each person knows it. New player events: movement, going inside or out, drawing or putting away a weapon.
- Relationships in numbers: trust, respect, loyalty, romantic interest next to affinity and familiarity; one reward ledger (never twice for the same thing, less for the same thing again in a day, configurable table); it's in their prompt and shapes what they ask.
- Companions get hungry, bored, stressed, want company, and suggest going somewhere real near you. Asking someone "do you need anything?", "hungry?", "need a ride?" may get a request or a plain no. You answer in conversation: sure / no / maybe later. Accepted: GPS to the place, they come along, it completes when you're there together for a while (a ride, when you drop them off). Casual requests pay nothing.
- Staff at work: activities that fit their role (counter, cleaning the bar, under a car, by the door), spots they've seen used there (reserved, never two on one), coworkers, and the phone only now and then. Staff standing in the road at work are walked back.
- Debug: Situations, Staff & cars pages. Native coverage document.

## 2.2.28

- Outfits: a fresh copy made to give someone their face or hair back now keeps exactly the look the game made. It used to put the outfit back on 2-3 s later, and that took their hair or face off again. Someone this happens to isn't dressed automatically any more (role outfit, kept outfit). Dressing that one person from their own menu or the Staff page, or "Keep this outfit", still tries; if it breaks them again, the repair catches it.
- Companions quitting: StopFollowing picked by the AI is refused unless their line or your last words to them are about leaving.
- Cars: a companion who quits while riding with you stays in their seat until you get out, or the car has been stopped for 20 s.
- Social knowledge: one resolver for who knows whom (name or look, relation, role, source), names learned are kept with their source (social.json), visit crews know each other, and customers and staff know each other's role. The npc_name_learned event. Prompts use the job they have now.
- Dialogue timing per line (Debug → Dialogue timing, /api/v1/dialogue/traces).
- Working memory (15 min of what each person saw or did), where their things came from, and a causal-context section in their prompt (Settings → Framework).
- GameMaster: scenes start from recent developments both people saw and haven't discussed; what only one saw is marked.
- Inspector: Debug → Who knows what, /api/v1/social/*, /api/v1/memory/working.

## 2.2.27

**Hair and face: kept**
- **Outfit changes keep everything of their body.** Some of a person's own items, like Kendra's hair, can't be put into an outfit one item at a time: the game refuses them. Every change used to rebuild the whole outfit item by item, so those were dropped. A fresh copy came out with her hair and lost it 2-3 s later when her clothes went back on.
  - Now the new pieces go in first, then the game copies everything the person has on into the same outfit. A piece already replaced by a new one stays out.
  - This is used only when the result checks out: every new piece in, every piece of their body in, and nothing that was meant to come off.
  - When it doesn't check out, the old way runs with a guard: if a piece of their body would be lost, the change isn't made at all. They keep what they have on, hair and all, and the log says why.
- **The record of what they had is kept.** 2.2.26 dropped items the game refused from the record. That's undone: the record keeps them, and when they're missing, a fresh copy from their first look puts them back.

**Locomotion controller, phase 2 (ViceNet.asi)**
- **One walk per person.** Walking someone somewhere for ViceNet goes through one controller: to a person ("approach"), to a spot ("goto"), and the talk package's follow. Each person has one walk at a time, with an owner and a priority, so a lower-priority walk doesn't take over a more important one. The same walk asked for again leaves their route alone.
- **Spots are checked first.** A spot they're sent to is moved to the game's own safe spot for a person within 4 m (GET_SAFE_COORD_FOR_PED), so nobody is sent into a table, a wall or a car.
- **Progress means actually moving.** It's measured by how far they've really moved, not how much closer they got in a straight line. A route round a building first goes away from the goal.
- **Staged recovery, never a teleport:**
  - after 3 s without progress, it waits (the game may still be planning)
  - after 6 s, the route is asked for again
  - after 12 s, a spot beside the goal is tried
  - after 20 s, the walk is given up and reported
- **Arriving.** They stop 1.6-2.6 m short of a person and turn to them. At a spot, the game's own stop.
- **Companions on a controller walk.** Their following waits until the walk is over.
- **Events and the API:**
  - Every walk's start, arrival, failure, recovery and takeover reaches ViceNet.exe. They become events (`locomotion_started`, `locomotion_completed`, `locomotion_failed`, `locomotion_suspended`, `locomotion_recovery_started`, `locomotion_target_unreachable`) for triggers and plugins. They're never put in NPC memory or in what NPCs are told.
  - `GET /api/v1/locomotion` lists the latest state of each walk.
  - Walking over to talk ends when the controller says the walk is over.
- **Not in this phase:** the navmesh path-query natives (NAVMESH_REQUEST_PATH and the rest) and TASK_FOLLOW_NAV_MESH_TO_COORD. None of them is checked against this game build yet. The route planner calls used here are ones ViceNet already runs in the game.

## 2.2.26

**Getting around (ViceNet.asi)**
- **The route planner all the way.** Someone ViceNet sends to a person ("approach": visitors, customers, employees, people walking over to talk, missions) now uses the game's route planner the whole way, round furniture, cars and walls and through doors. Before, within 6 m they switched to the plain go-to, which steers straight at the person and walked them into whatever was in between. They stop 1.6-2.6 m short (further when they're running).
- **One order, kept.** The same "walk to this person" order sent again while they're already on their way is no longer given to the game. Some walks repeated it every 2 s, and each new order made the game throw away the route and plan it again.
- **Walking over to talk** goes to the person themselves, on the route planner, instead of to a spot 2 m short of them sent again every 2 s. That spot could be inside a table or a car.
- **Talk package "follow"** uses the route planner at any distance, given again at most every 4.5 s while they're moving.
- **The 2.2.21 obstacle probes are removed.** They swapped the follow task for the route planner or a vault whenever a ray ahead hit something, even while the game was already steering round it. They also read the game's heading as degrees when it's radians, so they mostly looked the wrong way.
- **Companions talking to someone stay there.** When a companion walks over to someone or talks with them, their following waits. There's no walking back, and no "stuck for 20 s" move onto your path off screen. Every line they say to that person renews it for 45 s. Someone talking to a companion holds them the same way. It ends when you're 50 m from where you stood when it began, when you get in a car, when a fight starts, or when the companion talks to you.
- **The talk package lasts 40 s after each line** (it was 10 s), renewed by every line, so people stay with who they're talking to instead of walking off the moment a line ends. This changes only if you had the old default of 10 s; a value you set yourself stays.
- **Lifts.** While you ride a lift, companions within 4 m of you stand still and can't be hurt, until 4 s after it stops. Anyone left more than 3 m above or below you then is put beside you. Companions who got in with you sometimes fell and died on the way.
- **Companions left far behind are brought to you again.** This happens past the catch-up distance (75 m by default), measured across, not counting height. It used to work only if your own path had a spot 14-45 m behind you. After a car ride, a taxi or turning back there was none, so nobody was brought. Now there's a fallback: the game's own safe spot for a person, 8 m behind you on your level.
- **Out of the car, off the road.** A companion getting out of your car walks to their spot beside you even if you're standing right there. Rosario got out and stood in the middle of the road.

**Companion menu events and triggers**
- **New events:**
  - `hand_hold` and `hand_hold_end` (holding hands)
  - `item_handed` (the menu's hand-over)
  - `gun_given` and `gun_received`
  - `paired_anim` (every two-person animation, with the animation's name)
- **New triggers, all on:** the person reacts out loud when you take their hand, hand them something, hand them a gun or get one from them, or do a menu animation with them. These triggers fire only for what you start from the menu, because something chosen in a line already has its line. Holding hands itself is unchanged.

**Two-person animations**
- **PairedAnimWithPlayer** is now only for someone with you: a companion, or someone talking with you right now. A customer talking with your employee did one with you instead of with the employee. **PairedAnimWithPerson** (with someone else) is there for everyone else.

**Customers**
- **The place's name is only a front.** When a place has "About this place", customers are told that its name is just the sign: nobody comes for what it suggests. A customer at "Wholesale Furniture Outlet" (described as a place for sex work) still asked for a sofa. Up to 600 characters of the description are used (it was 400).

**Outfits**
- **"Make outfit the role's" no longer dresses you.** An employee who wasn't in the game had no ped id, and an empty id meant you. Only "player" means you now.
- **New clothes go on:**
  - The person's body goes into the new outfit first, then the new pieces, then the clothes they had on.
  - A new piece now replaces the old one in its slot. It used to lose to it ("the game's outfit wouldn't take 7 items").
  - A new piece that won't sit with their hair is the one left out, not the hair.
- **Face and hair:**
  - Some of a person's own items can't be put on by the game at all: refused even when they go in first, before any clothing, and missing from a fresh copy too. These are now taken off the record of their body. Before, the repair retried them every 10 s forever ("a fresh copy was made less than 3 minutes ago").
  - A fresh copy's own face and hair, as the game makes them, become what's kept.

**Missions**
- **Who a step can send you to.** Nobody down, unconscious or dead right now, no gang member, and nobody holding a grudge against you. Fight steps are the exception. In quest_000033 the step sent you to Randy Allen, a Polilla Negra guard you'd knocked out at the gang's safehouse.
- **Gang ground is off limits** for jobs:
  - places named as gang spots (casa segura, safehouse, stash or trap house, drug spot or lab, hideout)
  - places gang members ViceNet keeps were first met at
  - anywhere within 60 m of where a gang guard was last seen

**Map**
- **Workplace blips stay the same blip**, so a GPS route to one isn't dropped. Each blip's colour came from the place's position in a list that reshuffled, and its label carried the number working there. Any change removed the blip and made a new one. Now the colour comes from the place's name, the label is just the name, and the spot is kept unless it moves 30 m.

## 2.2.25

- **Includes the companion menu from PR #100** (merged into main today). It adds hand-overs, holding hands, animations beside Greet and Taunt, 40 more gun names, and food and drink names. ViceNet 2.2.11 to 2.2.24 sit on top of it. Two spots overlapped and both changes were kept: the hand-over actions (a mission's hand-over and the menu's hand-over check), and the companion declarations in ViceNet.asi.
- **Companions holding your hand** are left out of the 2.2.21 obstacle check, so walking round or vaulting never lets go of the hand.
- **The old copy is really removed when a look is fixed.** When "Fix face" swaps someone for a fresh copy and the game's deferred delete doesn't remove the old one, ViceNet sends a second, harder removal. That removal never ran: the first delete had marked the old ped as gone, so the command naming it was dropped. The log still said "removed the hard way", but the old copy stayed standing next to the new one. Now the hard removal runs whenever the game still lists that ped near you. It deletes the ped, or if the game keeps it, hides it for good (invisible, no collision, underground).

## 2.2.24

- **The person you protect is on your side.** During "Protect …" steps, that person becomes a companion for the length of the step. It starts once you're within 25 m of them, or as soon as the people coming for them show up. Your companions no longer take them for part of the fight, they don't fight back or swing at you, and they stay with you instead of wandering off. In quest_000030, Esther was shot at by your companions, fought them, and then went at you.
- **Someone you bring along comes with you.** "Bring Esther to Sterling at Rico's" (introducing two people somewhere else) keeps the person you're bringing with you as a companion, on foot or in your car. Before, they set off on their own. It only applies when they're already with you (right after protecting them, or within 15 m) and the meeting is somewhere else.
- **They go back to their own life afterwards.** Once the mission doesn't need them with you any more, they stop following. If they were already your companion before the mission, they stay.
- **Mission people aren't pulled off to work.** Someone a mission had placed somewhere was turned round toward their job every few seconds ("due at work: heads to Rico's instead"). That's why Esther walked away as you arrived, and walked back and forth during the step.

## 2.2.23

- **In-person notes on the phone.** A contact's thread used to fill up with notes like "Ran into each other in person, Country: United States, state of Leonida; Area: …" and a summary for every meeting. Now you only see the newest one, short: "Ran into each other · The Shore Club · Mon 08:29", or the first sentence of the summary. This applies to the in-game phone, the dashboard and the contact list. Nothing changes for the NPC: their texts, memories and prompts still have every note in full.
- **Mission maker** (Quests > Mission maker). Pick who it comes from and put 2 or 3 parts in order, for example "Get something from someone → Hand something over → Collect money". IntelEngine writes the mission around exactly those steps: why they need it, who's involved, the real places, and their text to you.
  - You can add your own idea for what it's about.
  - Parts that need another part first ("Hand something over" needs "Get something from someone", the car parts need "Get a car") are checked before it's sent.
  - All the usual IntelEngine checks still apply.
- **30 mission templates.** For example "Debt collector", "Car return", "Matchmaker", "Hot package", "Rent day" and "Peace offering". Each one is a set of steps and what the job is about.
  - "IntelEngine: a job from the person above" now uses a random template by default, never one of the last 8 used. You can also pick one, or choose "No template" for the old behaviour.
  - The mission maker can start from any template.

## 2.2.22

- **Personal space.** Someone ViceNet sent walking over to you is stopped and turned to face you once they're within 1.8 m and still heading into you, however close they started. This covers a visitor, someone walking over to talk, and someone with a talk package on. It's checked every 0.4 s. Companions keep their own spot beside you.
- **Only people who saw it say they saw someone go down.** When a companion goes down, ViceNet now notes who was within 25 m at that moment. Anyone who wasn't there "finds them hurt" instead. Yanelis, called over later, said she saw Julie go down hard. Madison, who also came later, was worried that Julie "just went down".
- **Companions don't claim what they can't do.** When a companion wants something there's no action for (taking a hurt friend to a clinic, a stop, an errand), they don't say they're doing it now. They put it straight after what you're doing ("We hit the lab, then she's going to a clinic") and keep to it. They bring it back up once the job's done, even if you brushed it off.

## 2.2.21

- **Who you're talking to.** When you haven't picked someone with F or the text bar and your line doesn't name anyone else, the last 3 people you talked with who are still within earshot come first:
  - The one who just asked you a question answers.
  - If none did, the one you're facing answers.
  - If you're facing none of them, the choice is made between those 3 only, never a stranger who happens to be in front of you.
  - A greeting to a new face right in front of you ("hey", "what's your name?", within 4 m) still goes to them.
  - "You both" now counts as a line to more than one person.
- **People hear the whole conversation they're standing in.** Someone next to you hears what you say to the person beside them, even after saying a line of their own in between. Amanda said "You ain't told me what the job is yet" after you'd told Julie, right next to her.
- **More realistic gossip.**
  - People still in a conversation with you (one of the last 3 you talked with, still in earshot) aren't pulled into side conversations with other people around. They wait for you. One of your companions can still join in with them, and your companions still chat with each other.
  - While you can hear them, side conversations aren't made from what you just said. A topic about it is dropped, and so are lines retelling it.
  - After you've walked off, your lines are marked as yours, so whoever brings it up gets who said what right (not "Julie's robbery proposal").
  - Agency conversations follow the same rules.
- **Visitors walk straight over.** A visitor who calls out on the way isn't stopped and turned to you by their own line. Stopping to talk no longer counts as being stuck. A sidestep comes after 12 s, not 8 s, and keeps to the same side (the side was random each time).
- **Companions deal with what's in front of them.** While following, they check 1.6 m ahead at knee and chest height. Low things (a bench, a low wall, a railing): if that's what stops them, they vault it, otherwise they walk round it. Walls, cars and posts: they walk round on the game's route planner for 3 s, then follow again.

## 2.2.20

- **"About this place" now overrides what a place looks like.** What you write for a workplace is treated as what the place really is, over its name, its sign or what kind of business the game says it is. This applies to:
  - **Walk-in customers:** they come for what you wrote, ask for it from their first line, and keep it in mind the whole talk.
  - **Your staff serving them:** they get the same.
  - **Everyone within 80 m:** they're told it's what the place really is.
  - **IntelEngine business events:** who turns up, why, and what's at stake follow from it.
  - **Jobs your employees give you:** they come from it.
  - **Your staff's texts about visits:** they use it.
  - **Visits you miss:** the outcome is written with it.
- Customers at a place you've described as sex work or the like are mostly men.

## 2.2.19

- **People know their own name again.** The last check on every line hid names the speaker doesn't know. It matched by name, and so it also hid:
  - Their own name, whenever anyone else ViceNet knows has the same name ("Josette doesn't know Josette": "that woman", when you asked her name).
  - Your name, when there's a person called Jason in the game.
  - Words from place names ("Rico" from Rico's).
- **The check now leaves alone:**
  - Every part of the speaker's own name and nickname.
  - Your name.
  - Any name belonging to someone the speaker does know.
  - Words that are part of a place's name.
- **One-word names are hidden only for someone actually around** (within 60 m, or seen in the last 10 minutes), not anyone seen in the last 2 hours.
- **How each person's name knowledge works (unchanged, now applied correctly).** Everyone has their own. They know a name from:
  - family, partners and roommates
  - being your companions together
  - working at the same place
  - being friends or closer
  - a job that links them (giver and the people in it)
  - hearing it said near them, or being told it ("I'm Lily")

  A name heard is kept across sessions.

## 2.2.18

- **A text from your place about every visit.** When a visit at one of your places is announced, the manager there (or, with no manager, someone working there) texts you about it in their own words: who turned up and what they want. The notice on the left goes away; the text stays in your messages with its time. It comes in quietly, since the announcement already showed (one notice per event). If you're not there when the visit ends (you never came, or you left before it was over), the same person texts again with how it ended and what it cost.
- **Hostile crews arrive together.**
  - A nemesis or other hostile visitor's crew is now sent off while the leader is still 220 m out, instead of when the leader reaches you.
  - The leader holds back, about 30 m off and saying nothing, until the whole crew is within 35 m of whoever they came for (up to a minute). Then they all move together.
  - Before, one man showed up and said his line, and the rest arrived 1-2 minutes later.

## 2.2.17

- **Lines are spoken the moment they're written.**
  - Replies are streamed from the model, and the line goes to the voice as soon as it's complete. The thought, emote, action and vibe after it are read when the rest arrives and applied while the line plays.
  - If the provider doesn't stream, the whole reply is used as before. The guardrails that sometimes ask for a line again still run first.
- **The line comes first in the reply.** Every reply now reads TONE (one word, for the voice), then the line, then THOUGHT, EMOTE, ACTION and VIBE. The thought used to come first, so the voice waited for it. Your dialogue prompts update by themselves unless you've edited them; an edited prompt in the old order still works (it's just not sped up).
- **Your reply skips the wait.** Your line already went ahead of every queued line, but the person answering could still wait up to 1.5 s for whatever they were doing and up to 2.5 s for a first bio. Now they answer at once, with at most 0.9 s for a bio.

## 2.2.16

- **Companions are never in a job.**
  - IntelEngine isn't shown your companions as people it can use.
  - A job naming one anywhere (a step's person, a car's owner, a home or work, a participant) is sent back. (Kavya, at your side, was "the one with the money bag at the Marbelle".)
- **Jobs use places all over, not the same few.**
  - Each job now gets its own list of 30 real places: every kind, 0.3-4 km from where the giver is based, in random order, with the distance shown.
  - The last 8 jobs' places are left out. (It was the 16 places nearest you, so jobs around Rockridge kept going to Garage Janjak's.)
- **Fewer wasted IntelEngine tries.** Someone who lives where they work (Brandi) had every job refused as "near home and near work". That rule now only applies when home and work are really apart.
- **You have what you were given.**
  - "A Cartier watch in a hotel envelope" (what the clerk handed over) and "the Cartier watch" (what the next step asks for) are now the same thing.
  - A completed step that got something also counts if ViceNet restarted in between, since what you carry was only kept in memory.
- **Intros are always said.**
  - The line a job's person (or a business visitor's leader) greets you with is made ahead while you're still walking up (from 50 m), so it's ready when you're close. It took 22 s and your "hey" came first.
  - If you speak first, their answer starts with the intro.
  - A line made ahead is never said twice.
- **The F (TALK) prompt is back on people doing an animation.** TALK didn't show on anyone in an animation, and 2.2.15 gave a job's waiting people one (a smoke, their phone). It now shows on ViceNet's own people and anyone ViceNet put in an animation. A stale "in a fight" flag from the game, with nobody to fight, doesn't hide it either.
- **Checking names in lines is lighter.** It now only looks at people whose first name is actually in the line.

## 2.2.15

- **The people a job sends you to know their part.** Someone you're bringing something to, collecting from, picking something up from or paying now knows it all: who sent you, what you're bringing or collecting, where, and what it's about. They know the giver's name and the giver knows theirs. (The man the envelope was for said "the guy for what? You got the wrong number.")
- **They speak first.** When you walk up to the person in the step you're on (within 14 m, on foot or slow), they call out once: who they are, that they're expecting you, what it's about. That includes the giver when the step is coming back to them (Rosario). Not while they're scared, fighting, or with you.
- **New people made for a job keep who they are.** They now get a full name ("Marlon Duval", not "Marlon"). Their profile is written around the job they were made for and never replaces it. (The debt collector came out a rideshare driver who'd never heard of the envelope.)
- **People waiting at a job's place wait somewhere different each time.** Each job picks its own spot 3-15 m around the place. While they wait they do something (a smoke, their phone, leaning, a coffee), picked fresh every minute or so, instead of standing still on the same spot.
- **Business visitors don't get stuck by their car.** A stray hit as they arrived left the game flagging the plainclothes detectives as "in a fight" with nobody. They waited by their car, 118 m off, and never came over. Now, unless they really are fighting or something real threatens them, the flag is cleared and they carry on to why they came.
- **Walk-in customers:** customers always walk up, never run. The employee walks over to meet them. The talk keeps going until it's settled: if it goes quiet for 12 s, the customer picks it back up. They give up after five tries or 4 minutes.

## 2.2.14

- **Names of strangers stay unknown, everywhere.**
  - A death your companions see is written in each companion's own words: a name only if they knew it, otherwise "a woman you didn't know". This covers their memory, their list of deaths they've seen, and the line they react with. (Kavya screamed "Juana!" for a stranger you'd just run over.)
  - The last check on every line now also catches one-word names ("Juana", not only "Juana Diaz") of anyone seen in the last 2 hours whose name the speaker doesn't know.
  - Thoughts get the same check as spoken lines.
- **A companion's earlier errand is called off.** If someone was sent to their own car (for a trip or a visit) and then became your companion, they now drop it the moment they join you. Kavya kept walking back to "her car" for minutes, climbing onto its roof, while the companion follow (the "Companions who fall behind are brought to you beyond (m)" setting) put her back by you each time. People walking to a car now go to a spot beside it, not onto it.
- **IntelEngine jobs:**
  - **Start and end at least 500 m apart.** Where a job starts and where it ends must be at least 500 m apart (Tasha, who the last job ended with, was right by where it started). You can change it on the dashboard (Quests > Settings > "Start and end at least (m) apart"); 0 turns it off.
  - **A step can leave its place out.** It may also use a short name ("Rico's" for "Loja of Conveniência Rico's"). It's only refused when it names a different place. ("Collect the $500 Derek owes." was refused for not repeating "Cassava Cuban Cuisine".)
  - **Your employees' workplace counts as their work.** Vy's "work" (Gas Station Xero) was rejected because her daily schedule had no workplace in it. Employees now use the workplace you gave them.
  - **Answers wrapped in a ```json block are read.** Before, they failed with "not valid JSON".
  - **Talking about money isn't handing it over.** "Convince him to drop the $2k" is fine. Only paying, handing over, envelopes, packages and tuition need a money or item step.

## 2.2.13

- **Being at a place counts within 200 m.** Steps that mean being somewhere (go there, deliver or protect the car, bring someone, attend, stay in an area) now count once you're within 200 m. A step can ask for more, never less. You can change the distance on the dashboard (Quests > Settings > "At the place within (m)").
- **"Get the car" steps (quest_000022):**
  - **The owner's own car counts wherever you find it.** If you're at the wheel of the owner's car, the step is done, even when the mission's own copy was never made. This used to be checked only after that copy existed, and it never got made at Esther's place.
  - **No second copy.** If the owner's car is already at the place (brought with them), that is the car.
  - **The car gets made.** When the game gives no road spot out of your sight (Esther's place), the car is put on open ground near the place, still out of your sight. A failure to place it is written to the log.
  - **It looks like theirs.** A mission car that is someone's own car now gets their colour and parts. ("Esther's dark red Intruder" came out another colour.)
- **Things in the car come with the car.** A job's "grab the bag out of the trunk" steps straight after "take the car" are now part of that step. The job reads "Take Esther's Intruder (the laundry bag from the trunk is in it)", then "drive it to the Loja". There's no get in, get out, grab it, get back in. Jobs already running (quest_000022) work the same way: those steps finish the moment you're in the car.
- **Nobody is walked over for a thing that's in the car.** Esther was sent home for "the laundry bag in the trunk". Steps for items in the car are now skipped when bringing people, and the person for the step after is brought instead.

## 2.2.12

- **Scared people act scared.** Someone running for their life, cowering, or frightened by the game (shots, a gun on them) stays that way until they calm down. That includes the 3 minutes after they stop running.
  - They don't react to anything but the danger.
  - They don't join chats, mutter to themselves or greet you like staff.
  - Every line they say puts the fear first. (Leslie stopped running, asked "you ain't the one shootin', right?", and then joked about a girl's bikini.)
- **No more talk about things that aren't there.** The picture-based description of the surroundings is now only used near where it was taken. Employees at Rico's in Rockridge talked about "the pump" because the last picture was of the gas station in La Perle.
- **No made-up news in texts.** A text about something that happened has to come from a real event or memory. A text that names one of your companions (who's been with you the whole time) is thrown out and asked for again. (Brandi texted she'd "just had to bail Kavya out" at Rico's while Kavya had been with you for days.)
- **Employees in uniform aren't "dressed revealingly".** This now holds off the clock too, as long as they're still in the uniform ViceNet put on them. (Dulce, in her role's bikini, was news to everyone around.)
- **Walk-in customers:**
  - **They reach the counter.** They now use the game's route planner to walk to the employee themselves, instead of a spot next to them (people got stuck on objects and gave up). Anyone stuck on the way for about 18 s is moved next to the employee, but only when both spots are out of your sight.
  - **The per-place limit holds.** Six customers came at once because the limit only counted customers who had already appeared. It now counts ones still on the way.
- **Business visitors know whose side everyone is on.**
  - They're told by name that your companions and staff are your people, not theirs. (Natasha, there to inspect the tanks, took your companion as her backup.)
  - They're told they're not your friends.
  - Once the visit is settled, they leave. For 2 minutes, anyone still hanging around is sent back to their car.
  - Staff greetings no longer pick up visitors or customers as if they worked there.
- **Missions:**
  - **Getting in the car counts.** ViceNet.asi never sent the car you're in, so a "get the car" step could never finish. It does now. As a fallback, the same model where the car was parked counts too, and so does the owner's own car.
  - **Things in the car.** "Get the wallet out of the trunk" now completes the moment you're in that car. The person you take it to is brought ahead of time.
  - **The words match the places, start to finish.** Every step has to name its real place, or call it the person's place or work. A business named anywhere in a job must be one of its real places. ("The lot behind the Rico's" was really a lab in Ocean Beach; "Victor's Autocare" doesn't exist.)
  - **Near home or near work, not both.** A job can have places near the giver's home or near their work, but a job with places near both is refused.
  - **Givers answer straight.** Asked where (in person or by text), the giver names the exact place from the steps. No made-up streets or directions.
  - **People in a mission stay put.** Someone who gave you a mission that's under way, or is in its current step, doesn't go off visiting anyone. (Esther drove 3 km and turned up as you texted her.)
  - **No "Why" on the phone.** The message shows the job, not the reason restated. The dashboard keeps both.
  - **Dashboard.** Active and Offers show every stage, numbered, with its place and state; the current one is marked. Click a mission's title for its details: why, their text, the stages, the reward.
  - IntelEngine gets three tries at a job instead of two.

## 2.2.11

- **Walk-in customers ("Customer-facing?").**
  - There's a new "Customer-facing?" checkbox on the Hire and Edit job forms, on the dashboard's job editor, and per role in the Roles tab. It applies to the whole role.
  - Ordinary people come up to anyone in a customer-facing role, but only while you're within 150 m of the place and that employee is on the clock, not with you, and inside their work area. If they walk out of it, their customer leaves.
  - Customers take the look of the ordinary people around the place. Some (10% by default) aren't from around here. Their sex fits the place (a strip club gets mostly men, a nail salon mostly women).
  - Customers are never kept people, anyone's staff, police or story characters.
  - **On foot:** they appear out of your sight 40-70 m away and walk (sometimes jog) up.
  - **By car:** the car is parked at the kerb 70-100 m away, out of your sight, and they walk the rest of the way.
  - They ask for what the place offers and talk it through. The employee serves them (ServeCustomer) or turns them away (TurnAwayCustomer). The customer can also call it (CustomerDone), and gives up after a few minutes if nothing is settled.
  - Then they leave: on foot out of your sight, or back to the same car and off. They and their car are removed once you can't see them.
  - Settings: on/off, how often, at most per place, % by car, % from elsewhere.
- **About each workplace.** On the Places tab, each workplace card has an "About this place" box, with Save and Reset. Everyone within 80 m of the place knows it. Business visits and events at that place are written with it.
- **Missions:**
  - **Only real places.** A location is an exact place name from the game's own places, or someone's home or work. Made-up names and bare coordinates are sent back.
  - **A job has to need you.** If every place in a job is within 150 m of the giver's own home or work, it's sent back (the tuition job started and ended next to Vanessa).
  - **Money and things change hands with their own steps.** Paying, collecting, an envelope or a package must be a TransferMoney, CollectMoney, AcquireItem or DeliverItem step. A talk, visit or text that "pays" is sent back (the tuition was "paid" with one text).
  - **New people for a job's parts.** IntelEngine can now make up to 3 new people (a bursar, a landlord, a buyer) instead of reusing someone who has no reason to be there. Each gets an ordinary look of their sex and a ViceNet ID, and is brought to their step's place. They're dropped again if the job isn't used.
  - **Hand-overs are real.** When the person an AcquireItem step is about gives you something, that is the hand-over. Handing the DeliverItem person something is the delivery. Anyone else in a running step can no longer fake handing you something (Esther's envelope).
  - **The next step shows on the left.** When a step is done you get one notice with the mission's title and "Next: ..." (no second one for the new step).
  - **Who gave you a job shows in your messages.** In the ViceNet app, the contact list shows a "Mission" tag on whoever has a job out with you.
  - **Long job texts fit.** The text gets up to 7 lines (fewer if there's less room). The Accept / Deny / Deny (Silent) buttons always have their row, splitting into two rows if they don't fit on one.
- **Employees:**
  - **In uniform from the start.** On the clock at the place, they're put in their work outfit once per body, including when you start the game there.
  - **Spread out.** Employees brought back at work appear 4-25 m around the place on safe ground, not stacked on one spot.
  - **They talk shop.** Two of your people on shift at the same place mostly talk about the work. A manager runs the crew: checks in, hands out tasks, keeps standards (using your manager notes).
  - **Bad days are remembered.** When the place loses money, every employee there and the manager get a memory of it, with the amount. A missed business visit's loss is remembered too.
  - **Role only in the top-right list.** The ViceNet app's contact list no longer shows the role or manager. The message header still does.
- **Names are learned, not known.** People know someone's name only from family, being together as companions, working at the same place, being friends or closer, hearing it said, or being told ("I'm Lily"). Being nearby or some friendly points no longer teach it. A name once heard is kept.
- **Agony before death.** Someone down and writhing (hurt but conscious) can now speak through the combat model. A line stops the moment they die.
- **Custom map markers.** Mission pins and workplace blips use ViceNet's own markers (a gold "!" for missions, a briefcase for workplaces in different colours), drawn with VISE's map sprites. If VISE can't make them, the old coloured blips are used.

## 2.2.10

- **People in a mission step are really there.**
  - "Meet Flor at Quickscope": Flor never came, because the spot she'd be made on had to be out of your sight, and with you standing right there none was found. Nothing was logged either.
  - Now people are brought from 250 m, and also for the next step while you're still on the way, so they're there before you arrive.
  - If a spot right there can't be found, they're made 20 to 70 m off out of sight and walk over. As a last resort, anywhere at the place you're not looking.
  - Every reason someone couldn't be brought is now written to the log.
  - The pin is on them as soon as they're in the world.
- **No more walking into doors.** People brought for a mission are now placed on an outdoor spot first (Lily walked into a locked door trying to reach a spot inside).
- **The person who gave you a job knows all about it.**
  - They know every step, which one you're on and where you're meeting. When you walk up, they were expecting you and tell you what's next.
  - The people a step sends you to know you're coming and why.
  - Jobs that are waiting for your answer, done or failed are known too.
- **IntelEngine jobs:**
  - **No more "time ran out" while you're driving there.** Game time runs about 30 times faster than real time, so "2 hours" was 4 real minutes. Jobs now get at least two game days, about 1.5 real hours.
  - **Names and IDs must match.** "Meet Kavya at Rico's" had Vanessa's ID. A step whose words name someone else is sent back.
  - **Cars come with the job.** A job about someone's car must use the new AcquireVehicle step, which parks the car at the place, then take it somewhere with DeliverVehicle. "Drive the Sugoi" with no car is sent back.
  - **Their job now, not their old one.** Someone who works for you is written as your employee, with your description of the job. The job they ask for comes from that work (and for a manager, from running the place). Any other job in their bio is called the past.
  - **Companions never give you jobs.** This applies to every source, not just IntelEngine.
- **Missions, phase 4: fights and cars.**
  - **DefeatHostiles / SurviveEncounter:** the enemies are made out of sight near the place when you're within 120 m, and come at you.
  - **ProtectNPC:** enemies come for the person you protect.
  - **DefeatNPC / CompleteBrawl:** the person squares up when you're within 12 m. Pulling a gun fails a brawl.
  - **LoseWantedLevel:** done after 10 seconds with no stars.
  - **AcquireVehicle:** the owner's own car, or a named model, is parked at the place. Done when you're behind its wheel.
  - **DeliverVehicle / ProtectVehicle / KeepVehicleIntact:** checked against that car's position and health.
  - The map points at the car, or at the nearest enemy.
- **Missions, phase 5: things and money, handed over in person.**
  - **AcquireItem / DeliverItem:** the game has no way to put an object in the world here, so the item changes hands when you meet and talk, and the quest keeps track of it.
  - **CollectMoney / TransferMoney:** real money. Paying needs the cash on you.
- **Reactions to mission progress.** When a job moves on, is done, fails or runs out of time, the person who gave it reacts if they're with you, or else your nearest companion.
- **GPS follows the mission.**
  - Every new step puts its place, or person, on your GPS.
  - Asking a passenger to "put it in the GPS" puts their mission's next place in, if they're part of a running job.
- **Business visits have two endings, and they happen.**
  - Each visit now has a yes outcome and a no outcome that every visitor knows: what happens if you agree, what they do if you refuse, and whether they attack, leave angry or just leave.
  - New actions BizAgreed / BizRefused make the outcome happen. Money moves as agreed.
  - "Fuck off, I'm not paying" is now a refusal: a crew shaking you down goes for you, instead of walking off like nothing happened. "Deal, I'll pay" is an agreement.
- **Your gun stays yours.** A visitor or anyone after you can never take your gun. "I'm not giving you shit" is no longer read as handing it over.
- **No pace action.** The AI no longer changes your companions' pace on its own. Only `/pace` in the text box (and the menus) does.
- **Old copies are removed.** When someone is swapped for a fresh copy and the game keeps the old one, it's now deleted the hard way: out of any car and out of every task, then deleted. If the game still won't let go, it's hidden for good (invisible, no collision, underground).
- **Face and hair aren't taken off any more.** Whitney's face and hair went missing when her kept outfit went back on: pieces of her own body that the game counts as unnamed clothing were taken off with the change, and the game wouldn't take them back. No clothing change takes off a piece of someone's own body any more.
- **Someone standing close is an event.**
  - When the player, or anyone who's a threat, stands within 10 m of a person for 3 seconds, that's a short-lived event for them and whoever sees it. "A threat" means armed, aiming, swinging, in a fight on the move, or after someone.
  - Not for your companions, and not between people of the same group (the game's relationship group, or walking together).
  - Its importance follows the threat: 1 standing near, 2 right up close (3 m), 3 armed, 4 gun in hand or after them, 5 aiming at them.
  - When the game itself has that person react to you being too close ("what are you staring at", "watch it"), it's one higher, and the event says they let you know they didn't like it.
  - Once every 3 minutes per pair.
- **On duty, the job comes first.**
  - An employee at work now has it in their prompt that the role and your description shape what they do, how they talk to you (their boss), the jobs they ask for and how they talk with coworkers.
  - They know their work outfit by its pieces and that it's their uniform.
  - Everyone near knows who is in a work outfit, so nobody remarks on it, and a work outfit at work is never "dressed revealingly".
- **Manager notes.** A manager gets "[MANAGER]" context: keep the staff working, handle trouble, report to you. "Manager notes" is a new field on the Hire and Change Job forms and the dashboard's employee editor. It appears once Manager is ticked, and only the manager gets it.

## 2.2.9

- **Offer buttons back side by side.**
  - Accept, Deny and Deny (Silent) are on one row again, as words, with the selected one in "< >" (for example "< Accept >   Deny   Deny (Silent)"). Accept is selected until you press Left/Right.
  - The row is plain text, so it always shows whole. Before, a button could be cut off. On a narrow screen the text gets smaller rather than running off the card.
  - This replaces 2.2.8's buttons stacked one under the other.
- **What you do goes down as an event.** These are small events (importance 1) in the short-term event log. They're never big ones, and the people who could know about them do:
  - **The game's interaction lines:** greet, antagonize or threaten, thanks, insult and so on. Every line you say through the game's own options is an event. It's addressed to the person you're looking at (within 10 m), or else the nearest person in front of you (6 m). Threats, insults and provoking are marked as "antagonized". Heard by people in earshot, like any spoken line. This works whether or not game lines are being written down.
  - **Buying:** when your wallet goes down while you're on foot, you "paid $12 at Cafe Carraway". It doesn't count when the bank moved, ViceNet took the money, or you were wasted or busted. The place is the named shop, food spot, gas station or service within 40 m. If your health went up right after, "and ate or drank something" is added. A new weapon in hand adds "and has a new <gun> in hand". The game doesn't say what you bought, so it isn't said. Only people with a clear line of sight to you, or within 3 m, know: it's seen, not heard.
  - **ATMs:** cash up and bank down by the same amount means you took cash out. The reverse means you put money in. Seen the same way.
- **The quest pin is exactly on the person.**
  - For any step about a person (meet, talk, convince, find out, introduce, report in person), the map icon sits on exactly where that person is whenever they're in the world, wherever that is. It moves with them, updated every 2 seconds to within 2 m.
  - A tracked quest's waypoint follows them too: it's re-set each time they've moved 8 m.
  - Only while they aren't in the world yet does the pin show the place they'll be brought to.
  - A step that doesn't say where now uses their work, or else their home, so they're always brought somewhere. Before, such a step had no pin.
  - The same person showing in the game under another entity is found too.
- **People brought for a quest are put somewhere they can actually stand.**
  - They used to be placed at a random point near the place, sometimes inside a building with no interior.
  - Now the spot is the game's own safe spot for a person (`GET_SAFE_COORD_FOR_PED`): on its walking mesh, meaning a pavement or the floor of a real interior, and not in water.
  - Failing that, the pavement by the nearest road. With neither, they aren't placed until there is one.
  - Someone walking over walks to such a spot too.
- **No jobs on restricted or hostile ground.** Every quest step so far is non-violent, so a job can't send you where you'd be trespassing:
  - police stations, prisons, military and radar bases
  - airport airside (runways, hangars, the control tower)
  - power plants, substations, industrial yards, gated or secured sites
  - anywhere someone in the game warned you off in the last 15 minutes
  - Being within 60 m of such a place counts. IntelEngine is told this, and a job that uses one anyway is sent back with the reason.
  - Those places are also never offered as meet-up spots.
  - Hospitals, city hall, libraries and post offices are fine.
- **Restaurants are for meeting at, not eating at.** NPCs suggesting a meet-up, IntelEngine writing a job, and the person who gave you a job are all told: a restaurant, diner, cafe or bar can be where you meet (out front, at the door), never what the meeting is for. No "let's grab a bite", because you can't sit down and eat or drink with anyone. They meet there for a reason: to talk, pass on news, pick someone up.

## 2.2.8

- **The phone pill is short.** A text's notification shows its first few words (about 24 characters). A job offer shows only "Mission: <title>". The full text and the buttons are on the phone.
- **The offer buttons always show which one is selected.**
  - Accept, Deny and Deny (Silent) are now one under the other, full width, so all three always fit.
  - The selected one is filled and marked with ">". Accept is selected until you press Left/Right. A line under them says "Left/Right to choose, Enter to confirm".
  - Before, nothing was selected until you pressed an arrow, and the row of three could run off the card.
  - Long job cards show their first lines with "...". The full job is on the dashboard.
- **No IDs in what people say.** "Vanessa (vn-0625)" was in an offer. IntelEngine is told IDs go only in a job's data, and any ID left in a job's title, why, text or step words is removed. Older jobs' "why" lines are cleaned when shown.
- **Steps about a person have a place, and the map goes there.**
  - "Meet Brandi at The Vault" now points at The Vault.
  - A step about a person takes the place its words name ("at The Vault", "at her place", "at work"), or the place the step before ends at.
  - The map icon and waypoint go to that place until you're within 60 m, then to the person.
  - The step reads "meet Brandi at The Vault (0.8 mi away)" while you're on the way.
  - IntelEngine is told to give every person step a place.
- **The person is there when you get there.**
  - You stood at The Vault and Brandi never came (quest_000004): nothing brought her.
  - Now, once you're within 180 m of the place, anyone the step needs who isn't there is brought. Someone nearby walks or drives over. Someone far away is placed there out of sight. Someone gone from the world is made again there, out of sight, at least 25 m from you or out of the camera's view.
  - Your companions are never moved by a quest.
- **People you drive somewhere get out.** When a ride step is done, they get out of your car and walk to the place. Valerie stayed sitting in your car.
- **Escorts end properly.** Someone who joined you only for an escort goes back to their own life once they're there.

## 2.2.7

- **Quests, phase 2.** Six new steps, each checked against the game or the real conversation:
  - **SpeakToNPC:** talk with someone in person. It's done when they've answered your lines (2 by default). A line of theirs you didn't prompt doesn't count.
  - **TransportNPC:** they ride in your car, and you both get to the place.
  - **EscortNPC:** once you're within 8 m, they come with you as a companion. It's done when they get to the place alive.
  - **ReportBack:** tell the giver how it went, by text, in person, or either.
  - **RecruitNPC:** they agree to come with you as a companion.
  - **ReturnToNPC:** go back to the giver, or to someone else.
- **Quests, phase 3: the steps.**
  - **PersuadeNPC:** talk someone into something. It's done when they actually agree in what they say, in person or by text.
  - **ObtainInformation:** find something out from the right person. It's done when they actually tell you.
  - **IntroduceNPCs:** bring two people together. Both have to be within 5 m of each other and with you, and talking.
  - **MakeDecision:** pick one of 2 to 4 options and tell the giver. The choice is kept on the quest.
  - **AttendEvent:** be at a place at a set game time and stay for a while. Missing it fails the step.
  - **EndVisit:** someone's visit to you comes to an end.
  - **How "agree", "told you" and "chose" are judged:** one yes/no question to the model about the actual line they said, or you said. Nothing that wasn't said counts.
  - The people in a quest know their part. Someone you have to convince knows you may try, and decides for themselves. Someone with information knows it and decides whether to tell you. Someone being driven knows where they're going.
- **Quests, phase 3: IntelEngine writes jobs.**
  - Now and then, one of your contacts texts you a job of their own. It's written from their bio, how they stand with you, the people they know (by their real ViceNet IDs) and real places: theirs, yours, and named places near you.
  - It can only use steps the game can check. It goes through the same validation as any quest. A job naming a place ViceNet can't find, a person it doesn't keep, or a step it can't check is sent back once with the reason, then dropped. Every job has a "why".
  - One job at a time from the same person. Never from someone who's with you right now, or from an enemy. Never while you're wanted or in a fight.
  - **Settings:** Quests > Settings has "IntelEngine writes jobs" (on) and the real minutes between offers (at least 40). Needs IntelEngine on.
  - On the Quests page's test tab, IntelEngine can write one now, from the person you pick or from anyone.
- **Map icon and waypoint follow the step.** A step about a person points at that person (for a ride, the person until they're in your car, then the place).
- **`POST /api/v1/actors/{id}/goto`.**
  - Sends someone to a place (x, y, z, or a place name). A companion's following is paused for the trip and given back afterwards; nothing else about them changes.
  - Ends with one `actor_goto_finished` event: arrived, failed (dead, gone, called back, replaced) or timeout.
- **Leftover combat flags are no longer a fight.**
  - The game keeps people in its combat or flee state long after a fight. ViceNet now treats someone as fighting only when they're shooting, swinging, or have a threat they can see or hear: shooting within 80 m (a silenced gun within 15 m), a fist fight within 15 m, a gun on them, or someone after them who's actually moving. Nobody behind walls, in another building or shut in a car counts.
  - Without that, there's no combat model, no fight lines, no fight chatter and no "in a fight" in their prompt.
  - Your employees and companions left frozen in the game's combat task are taken out of it after 10 s.
  - The staff code also does this itself: someone in combat who's standing still and not shooting or swinging for 15 s is taken out of it.
- **Listeners turn to who's talking to them.** Brooks Beck answered Valerie without turning to her, because a leftover flee flag counted as a fight. With no threat around, the speaker and the listener face each other.
- **Staff at work use the place.**
  - A spot (a seat, a wall, a smoke, a drink) is theirs for 1 to 3 minutes, then they get up and go to another one.
  - Each try starts from a different random point around the workplace, so it's a different spot each time.
  - The walk-around now goes to another part of the place.
  - The reason they all stood in one place was the leftover combat flag (above). The staff code skipped anyone the game said was "in combat".
- **Staff move in a fight.** Your employees now take cover, advance on the enemy and flank (offensive combat movement, medium range), instead of standing on the spot and shooting.
- **Staff stand down for real.** At a business visit, standing down used a plain clear that left the game's combat task on. It now takes them out of it.
- **Business visitors arrive out of sight.**
  - If you're already within 90 m of the place when a visit comes, they pull up at a kerb at least 40 m from you, out of the camera's view, and walk over to you. They used to appear right in front of you.
  - A visit that's already going on (waiting, an argument, a fight) is spawned while you're still 90 to 200 m away, so it's there before you arrive.

## 2.2.6

- **Quest buttons on the phone.** The phone screen showed the job as a bubble with 0, 1, 2 and -1 under it. The job now shows as a gold card with **Accept**, **Deny** and **Deny (Silent)** under it, with arrows. The selected button is highlighted. Left/Right picks a button and Enter chooses.
- **Quests say why and what to do.**
  - The card now has **Why:** (what the job is for) and **Job:** (every step, in order).
  - The giver is told those exact steps, and not to ask you for anything the game can't do (knocking on a door, searching a house).
  - The Quests page's test mission now needs the "Why".
- **Every mission you accept is on the map.** The one you just accepted is tracked, and every mission in progress gets a yellow icon on its current step, named "Mission: <title> - <step>". The second mission you accepted used to show nothing.
- **Workplaces show on the map.** The game's own location icon draws nothing on 1.0.2.1. Workplaces now use VISE's map icons: blue, named "<place> (N working)".
- **Texts use the game's own phone notification.** On VISE 0.9.7, incoming texts show in the game's bottom-right phone pill, with its sound. A quest offer is one notification ("Mission: ..."), not two. On an older VISE, the old card is still used.
- **Urgent lines cut in.** A line from the combat model, or from a fear, threat, pain or shock trigger, now stops whatever ordinary line that person is saying and starts at once. Ordinary lines still waiting are dropped.
- **Hostile visitors come armed or with fists.** Nemesis visitors and crews now come either with guns out and shooting, or with fists up first. The roll doesn't depend on what you're holding. The chance of guns is set in Settings > Hostile visitors (default 60%).
- **NPCs answer each other's questions.** When one NPC asks another something, the other always answers.
  - This works past the follow-up and chain limits and the speaker-choice model.
  - If their reply was going to be nothing, they're asked once more.
  - They don't answer if they're too far apart, can't hear it, are in a fight, or are still busy after 4 seconds.
  - A chain of questions stops after 12 lines.
- **Business visit: one intro.**
  - Jalen said his intro to you, then a different intro to the cashier 0.4 s later. The line meant for your staff is no longer said once you're close or the leader has started talking to you.
  - A visitor's first line made ahead now only counts as ready once its voice is ready too. It used to be voiced a second time on the spot.
  - A line made ahead that comes too late, after they've already spoken, is dropped.
- **Business visitors know they're on the same side.**
  - **The cause:** in your log, the PandaMart ViceNet mod gave both visitors (Jalen and Rodolfo) the packages "[PANDAMART] works for the player" and "[YOUR BOSS OWNS THIS PLACE] You work at Salon Belle", plus the memory "Jason owns Salon Belle, where I work. He's my boss now". This happened one second after they arrived. Rodolfo then argued with Jalen as if he were the owner ("six hundred, fine... I ain't paying twice").
  - **Now:** while a business visit lasts, ViceNet refuses any mod's package or memory that says one of the visitors works there or for you. The refusal is logged once per person.
  - Each visitor's prompt now names who they came with ("you're on the same side, you back each other up") and says they don't work at your place and you aren't their boss.
- **Each business location is its own place.**
  - IntelEngine was shown every visit at all your places as one list, so an electrical crew came to the gas station over a film crew's permit from a different place.
  - Now it gets the visits at this place and the visits at your other places as separate lists. Each other place is named "a COMPLETELY different place", with its distance.
  - A visit only follows from another place when the visitors would really know about it and have a good reason to come to this address. Then the purpose and opener must name the other place.
  - The "word gets around" memory visitors get says where each earlier visit happened too.
- **Staff stand down once.** "stands down (none of them is still fighting)" was sent and logged every 2 seconds for each person. It's now once per person until they fight again.
- **Employees on the dashboard.**
  - The People tab has **Edit job & outfit**: role, description, terms, pay, cut, hours, 24 h, armed, manager, and outfit. The outfit can be the role's, what they wear now (custom), none, or like someone else.
  - The Roles tab has **Put on everyone in the role** and **Put on all employees**. Managers keep their own look unless you tick "Include managers".
- **Dismissed companions go back to their work outfit.** An employee you made a companion and then dismissed puts their work outfit back on.
- **Action events carry both ids.** Action events now include the live `entity` id and the persistent `vn_id`.

## 2.2.5

- **Quests, phase 1.** A quest is a job one of your contacts offers you by text.
  - **The offer:** the text comes with the job under it: mission, reward, place and when the offer expires. Below that are **Accept**, **Deny** and **Deny (Silent)**, in the in-game phone and on the dashboard's Phone & Texts page. In the game, with the text box empty, Left/Right picks a button and Enter chooses. Only texts that carry a job have the buttons. You can still text them about it before you choose.
  - **Accept:** your "I'm in" goes in the thread and they answer as usual. The mission starts, and your map's waypoint goes to its first step (the waypoint can be turned off).
  - **Deny:** a short no is sent as your text, and they answer as usual. It costs a little of how they feel about you.
  - **Deny (Silent):** nothing is sent and they're told nothing. To them you just never answered. Some game time later they may text again ("guess you're busy", "found someone else"). There's no penalty for it.
  - **Steps:** checked against the game itself, never decided by the AI. Phase 1 has five: go to a place, visit a place, meet someone in person, stay somewhere for a while, and wait. A quest that uses a later phase's step is refused.
  - **Rewards:** paid once when you finish, on BuckMe from the giver's own cash. BuckMe is ViceNet's ledger, not your game wallet. Each payment has its own transaction id, so it can't be paid twice. If they can't pay, it's kept as owed and tried again.
  - **Notices:** one per event: Mission Received, Mission Accepted, Objective Completed (with what's next), Mission Completed, Mission Failed, Mission Expired.
  - **Saved per save chain:** `saves/<chain>/quests/quests.json`. Offers, answers, progress and payments survive a restart.
  - **What the giver knows:** their replies know about the job they offered and where it stands, as they'd know it.
  - **API:** `/api/v1/quests` (list, create, offer, decision, abandon, cancel, track, objectives, participants, history, objective types, capabilities, debug) and `/api/v1/actors/{id}/quests`. Plus quest events, four decorators, and a `questId` on `/phone/npc-text`. Documented in API.md.
  - **Dashboard:** a new Quests page with Active, Offers, History, a test mission, objective types, Settings and a Debugger.
  - **Not yet:** nobody offers a job by themselves. IntelEngine writing quests comes in phase 3. Until then offers come from the API, mods, or the test tab on the Quests page.

## 2.2.4

- **Fix Face.**
  - **The cause:** your logs show the game refusing exactly the face and hair items it was asked to put back ("the game's outfit wouldn't take ... [886b7f9d 5c44f20d ...]"). The game won't take an item when something already in the outfit is in its place, and ViceNet always put the face in last, so whatever clothing sat there won every time.
  - **Now:** their own body goes in first. A piece of clothing that won't sit with their face is the one left off. It's remembered and never put back on them, including by the kept-outfit check.
  - **Invisible people:** the "look the model was made with" step is gone. That look came back with 2 to 5 items and no body, which is what left people invisible except their pants. Fix Face on someone who's invisible now puts their own body back first.
  - **The fresh copy (last resort):** the old copy is now checked in the game's ped list after it's removed, and the log says whether it's really gone.
- **No more duplicates of persistent people.** Two parts of ViceNet could bring the same person back at the same moment (Brianna Butler "is back" twice at 05:38:18, two of her in the game). Bringing someone back is now one at a time per person, and the second request finds the first one's ped.
- **Hostile visitors keep attacking.** Shawn Spencer said "I'm here to finish it", the game's fight ended 7 seconds later with nobody hit, and he stood there. Someone who came to hurt you now gets the attack again whenever they stand idle near you, for 4 minutes. It stops if they die, run, or are talked down (CalmDown), or if you're far away.
- **Business visits came back.** The day's visit was planned at 22:55 for the next morning, the game was closed before it came, and that game day stayed marked as done, so you saw no visit on 2019-10-25 after that. Now a visit that never came is planned again. If the game's date hasn't moved in 100 minutes of real time since the last plan, another one is planned.
- **Hit location fixed.** The game reports the hit bone by the hash of its name (skel_pelvis, skel_r_thigh, skel_l_forearm...), not by the GTA V ids 2.2.1 looked up. That's why your hand came out as "hip" and your right foot as "jaw". Checked against the hits in your logs. A bone ViceNet doesn't know is logged and left out of the line.
- **Talking to you: ViceNet_TalkToPlayerPackage.** It's separate from ViceNet_TalkPackage, which is now only for people talking to each other. It stays on until at least 30 seconds after they stop speaking, so you have time to answer.
- **People in the same group keep walking while they talk.** If the game has them in the same group, or they're out together, or both are your companions, they no longer stop, turn and face each other. They talk and keep going.
- **People look at who they're talking to for the whole line.** Before, the look lasted 3.5 seconds. Now the speaker looks at who they're talking to and an NPC listener looks back, companions included. It doesn't apply to anyone walking, in a car, fighting, fleeing or cowering.
- **Dismissed staff use the place.** At work, they look for the game's activity spots (benches, walls, smokes, drinks) up to 40 m around the workplace and from where they stand. Once at a spot, they're left there. The walk around now comes only once every six steps, in a small circle.
- **No carjacking your companions.** The moment the game starts you pulling one of your companions or employees out of the driver's seat, the jack is cancelled and you're seated as their passenger. This happens whatever key or button started it. Anyone else can still be jacked.
- **Carjacked, not "hit by a car".** Someone you drag out of their car is shocked because you just took their car. It no longer says a car hit them.
- **Smoother lip sync.** Each mouth shape now blends into the next instead of jumping every 40 ms. The movement goes by time rather than by frame, so it's no longer near-instant at high frame rates. The lip corners ease slowest and widen a little as the mouth opens.
- **NPC voices.** Your Inworld plan's 100 custom voices were full, and ViceNet found nothing of its own to delete ("0 of ViceNet's inworld voices deleted"), so nobody's own game voice could be cloned.
  - **More voices it can clear:** it now also reads the account's voice list and can delete ViceNet voices it had lost track of. Unused ones go first. Your own voices, voices you set for someone, and voice-bank clones are never deleted.
  - **Deleted voices are remade:** a voice that's gone from the account is dropped from everyone who used it, so their own voice is made again.
- **Hearing and fleeing.**
  - **Hearing:** the game's own check of whether someone can hear you is read for people within 40 m (`can_hear_player`). Something you do quietly where you stand doesn't reach people who can neither hear nor see you, so they can't talk about it or pass it on. Loud things still carry.
  - **Fleeing:** a new event, `npc_flee_changed`, fires when someone starts or stops fleeing. A new trigger, `vicenet_flee_stopped`, has them say something once they stop running. Starting to flee is covered by the terrified mood trigger.
- **Text box options:** **Hire NPC** next to the contact option, and **Edit NPC Job** for someone who already works for you.
- **Hire / job forms:** a long description wraps onto up to six lines while you're on it, so what you type stays visible. Off it, the first line shows with "...".
- **Map icons on your workplaces:** a blue, named icon on every place with at least one employee posted, showing how many. It's on by default (`workplace_blips`, Settings and the in-game settings).
- **Long guns on the back** are on by default now, and turned on for you once.
- **NPCs page:** you're at the top, as yourself, marked Player. Click to open your own page, where your bio and items are edited. Your bio is no longer edited on the NPCs page.

## 2.2.3

- **Guns change hands for real** (pull request #85, by shyncf-source).
  - **You give a gun:** it leaves your inventory, and the NPC gets the same model with the same parts and colours. They're told what's on it, but only the parts the game confirmed. You can name a gun you've put away ("take this Kozlov"); if you don't have the gun you named, nothing is taken.
  - **An NPC gives you a gun:** it goes into your inventory instead of dropping at your feet. If that fails, they keep it and know they still have it.
  - **Parts come back:** they're kept per person (`given_parts.json`), so a persistent NPC gets them back when they return.
  - **Give All Gun:** still gives each companion a plain copy of your gun.
  - **Long guns on the back:** a new setting, "Companions carry long guns on their back" (`back_guns`), off by default. A companion's put-away long gun shows on the game's own strap. It's hidden in vehicles and while the gun is drawn. Strangers near enough to see it know that person is armed, and the same goes for a long gun on your back.
  - **Turning parts off:** an empty `gunparts_off.txt` beside ViceNet.exe gives plain guns, which NPCs drop at your feet as before.
  - **Frame rate:** the plugin's memory check is cheaper, for every caller, not only this.
  - **Game build:** all of this is for build 1.0.2.1. The game's functions are checked byte by byte first, and a fault turns the feature off until the next start.
  - **Known problem:** the Vom Feuer VF5C "Scrapper" variant looks plain on the NPC.
- **API.md has 2.2.2's new API in it now.** The documentation for 2.2.2 (people's lives: schedules, homes, work, tourists and hotels, getting home and leaving for work, a day on hold, bonds and households; and what 2.1.47-2.2.1 added) went into the copy that the build overwrites, so it never shipped. It's in the real one now, together with the gun hand-overs and `back_guns`, and the dashboard's API page shows it.

## 2.2.2

- **API: people's lives** (docs/API.md, "People's lives").
  - **Their day, home and work:** `GET/POST /actors/{id}/schedule`, `POST /actors/{id}/home`, `POST /actors/{id}/workplace`. Real places only; the schedule they had is kept and can be brought back.
  - **Tourists and hotel rooms:** `GET/POST /actors/{id}/stay` (visitor kind, hometown, hotel, room), `GET /tourists`, `GET /hotels` (with who's staying where).
  - **Getting home and leaving for work:** every 10 s, each person with a ViceNet ID is checked against their day. Moves send `npc_schedule_changed`, `npc_left_home` and `npc_left_for_work`, then `npc_arrived_home`, `npc_arrived_at_work` or `npc_arrived` once they're there. "There" means seen within 40 m in the game, or the trip's time by car when they're not in the world.
  - **A day on hold:** `POST /actors/{id}/home-visit` (they stay home for a while, and know why), `POST /actors/{id}/schedule/override` (anywhere), `POST /actors/{id}/schedule/resume`. It goes on by itself when the time is up. While it lasts, it's their schedule everywhere ViceNet uses it. Events: `npc_schedule_override`, `npc_schedule_resumed`.
  - **Bonds and households:** `GET/POST/DELETE /bonds` (spouse, partner, parent, child, sibling, family, roommate, household, friend, coworker, ex). Bonds are kept both ways and in the save chain.
    - **What a bond does:** bonded people know each other's names, start well acquainted, and have their people in their prompt.
    - **Households:** `GET/POST /households`, `POST /households/{hid}/leave`, `DELETE /households/{hid}`. Members move in to one home (their own is kept for when they leave), are bonded to each other, and know who they live with. Events: `npc_bond_set`, `npc_household_set`.
- **API: what 2.1.47-2.2.1 added.**
  - **Moods:** `GET /actors/{id}/mood`, `GET /moods`.
  - **Companions:** `GET /companions` (since when, what happened together), `POST /actors/{id}/follow`, `POST /companions/give-gun`.
  - **Getting hurt:** `GET /actors/{id}/ordeal`.
  - **Employees and business visits:** `GET /employees`, `GET/POST /business-visits`.
  - **IntelEngine:** `GET /intel/stories`, `GET /nemeses`.
  - **Outfits:** `GET /actors/{id}/outfit`, `POST /actors/{id}/outfit/fix-face`, `/outfit/original`, `/outfit/copy`.
  - **Stealth:** `GET /player/stealth`.
  - **The rest:** the actions that came with these releases (hiring, outfits...) run through `POST /actions/{name}/execute`, as before; API.md lists them.

## 2.2.1

- **Meet-ups "at my location" no longer go to "Jason's House".**
  - **What went wrong:** a meet-up "here" was renamed "where Jason is" before it was looked up. The "jason" in that matched the story's "Jason's House" in the game's place list, so every "meet me at my location" was set there. After the story, that isn't even your house.
  - **"Here" stays here:** "here" (and "my location", "where I am", "my pin" and the like) stays where you are.
  - **Story homes left out:** places named after a story character's home (Jason's or Lucia's house, apartment, place...) are left out of meet-up matching, meet-up suggestions and the "where you are" text. You can still get one by asking for its exact name.
- **Visitors drive to you and get out.**
  - **Stuck getting into their car:** Elena was "seated in her car to drive over" every 40 s for minutes and never came. A visitor out of range who fails to get going twice is now taken away and put at the wheel of their car, on a road out of sight 120 to 320 m from you, and drives the rest.
  - **No closer while out of range:** a visitor driving over out of range who gets no closer is set down behind you after 1 minute (was 2.5).
  - **Driving away from you:** 50 m further than the closest they got, they're told where you are now at once. The second time, their car is set down on a road out of sight 120 m behind you and they drive the rest. Where they're heading becomes where you are now, not where you were when the visit started.
- **Actions written without asterisks get them.**
  - **What went wrong:** weaker models wrote stage directions as plain words ("doesn't look up from his screen That's 'cause...", "...not a course. beat And you'll get your forty", "Whole clip. shifts the Klose to his other hand").
  - **Fixed before the line is used:** a direction that starts with something done (shrugs, leans, taps, doesn't...), or a lone "beat" or "pause", is put in asterisks before the line is spoken, shown or filtered. This works up to where the spoken words start again; a name inside the direction ("the Klose") doesn't cut it short.
  - **The prompts:** they also say so now, with a wrong and a right example.
- **More moods, each with its own trigger.**
  - **New sudden moods:**
    - **Rides with you:** scared (you're driving over 85 mph), shaken (you crashed), terrified (you rolled the car).
    - **Danger:** terrified (cowering: the game's own check, new), panicked (underwater), startled (falling, or suddenly in the water).
    - **Other:** suspicious (they spotted you sneaking), nervous (companions, while you're wanted).
  - **New lasting states:** these set the mood and the prompt but leave the voice's own tone.
    - **Things they're doing:** impatient (honking), excited (burnout, partying), reckless (driving over 78 mph), hurried (sprinting), distracted (on the phone), busy (working out), tense (gun up or in hand).
    - **From the game's scenarios:** tipsy (drinking), relaxed (smoking), desperate (begging).
    - **From how they feel about you:** hostile, wary, friendly.
  - **One trigger per mood:** each of the 27 moods has its own trigger, `vicenet_mood_<mood>`, on the Triggers page.
    - **Sudden ones:** always get a line.
    - **Lasting ones:** get a line only now and then, with a lower chance and a longer cooldown.
    - **2.1.95's single `vicenet_mood_reacts`:** removed (if unchanged).
  - **Where they were hit:** the game's "last damaged bone" is read for hurt people within 40 m. If it's a known bone, the cry says where (head, chest, left leg...); otherwise the line still picks. Every bone is logged ("hit, bone N"), so the list can be checked against this game build.
  - **Faces show the mood:** while a mood lasts, the game's own facial mood is put on their face (stressed, angry, injured, happy, drunk...), and it's taken off when they calm down. Setting: "Their face shows that mood" (Conversations), on by default.

## 2.1.96

- **Every member of an IntelEngine crew knows why they're there.**
  - **The crew's reason, on every line:** "You came after Jason to hurt them, because ..." was written for crews but never put in their prompts. It now goes into every line of everyone in the crew.
  - **Off-duty cops who came by car:** they're marked as the attackers too. Only the ones who came on foot were marked before, so the 4 who got out of their car stood around and chatted.
  - **No chatter scenes for crews or visitors:** crew members and business visitors are left out of the Game Master's chatter scenes. Junior and Xavier had a chat about "gunfire this afternoon" in the middle of their hit.
- **Crews that get out of their car come at you.** Anyone out of the car who isn't fighting is told to attack again every 3 s, up to 4 times. The 4 cops stood there with their guns drawn: that wasn't meant to happen, they were supposed to attack.
- **People who get hurt out of nowhere cry out right away.** This is for someone who wasn't already hurt and isn't fighting you: a punch, a bullet, a car.
  - **How often:** about 85% of the time.
  - **The line:** one short line straight away, on the quick combat model: the pain and where it hurts, the shock, begging ("OUCH, MY LEG!", "MY CHEST, I'M BLEEDING, HELP ME!", "HE ACTUALLY SHOT ME, PLEASE DON'T KILL ME!").
  - **How they got hurt:** read from the game at that moment. Shot means you or someone nearby fired in the last 1.5 s; also hit by a car, or punched or beaten (and whether it was you). Being on the ground or knocked over counts too.
  - **Where the hit landed:** ViceNet doesn't read that from the game, so the body part in the line is the AI's pick.
  - **No doubled line:** the slower mood reaction from 2.1.95 stays out of it for that hit.

## 2.1.95

- **Moods from what happens in the game.**
  - **How it's read:** the game has no way to read how a ped feels (it only lets scripts push a mood onto a face). So twice a second, the mood of people within 30 m is read from what the game says is happening to them:

    | Mood | What's happening |
    |---|---|
    | threatened | a gun pointed at them |
    | terrified | running for their life |
    | in pain | knocked down, writhing or stunned |
    | shocked | hit by a car, knocked off their feet or their car rolled |
    | panicked | their car is on fire |
    | hurt | just lost health, and whether it was you |
    | angry | in a fight, or fighting you |
    | scared | shots right by them (alarmed, for companions) |
    | worried | a companion: another one went down, or you're badly hurt |
    | alarmed | the game says they're reacting to a threat |
    | shaken | their car hit something |
  - **What a change does:**
    - It's their mood: on the dashboard, in the `mood` metadata (with `moodWhy`) and in their prompts ("RIGHT NOW you're threatened: Jason is pointing a gun at you").
    - It sets their tone of voice while it lasts, unless the line already has a fitting one.
    - Each change makes them say something, through the new trigger **vicenet_mood_reacts** on the new event **mood_change**.
  - **One line per thing that happens:** they only react when nothing else already has them talking (the gun-pointed reaction, an answer to you, a hit-by-car line). The same person reacts at most once in 25 s.
  - **Calming down:** after 20 seconds of nothing, they're back to the mood they had.
  - **The setting:** "Moods from what happens in the game" (Conversations), on by default.
- **Business visitors introduce themselves and keep the deal straight.**
  - **Names first:** their first line has them say their name and who they're with, then why they came. On every later line, someone who hasn't said their name yet does that before anything else.
  - **Why they're here, on every line:** while the visit lasts, each visitor's prompt says who they are here (even if their profile says something else: Shane Paul's said chauffeur), why they came, the stage (waiting for you, or already talking to the staff) and the money.
  - **The money the right way round:** visits now come with a "deal" that says plainly who pays whom, how much and for what (e.g. "they pay Jason $4,000 to film there"). Visitors are told to keep it straight and say it so it can't be heard the wrong way round. Before, Shane Paul came to pay you but sounded like he wanted paying ("Four grand up front, cash").
- **Moods follow the tone of voice:** every tone now gives a mood (shouting, furious, menacing: angry; pleading, terrified: scared; and so on). Moods used to stay "neutral" whenever the tone wasn't one of the mood names.
- **Off-duty cops come in different cars.** IntelEngine's off-duty cop crews (and any crew with no car of its own) picked the first car on the list every time: the grey Stanier G2. Now it's a random one: the Stanier G2, the Buffalo or the Lowline (all unmarked), or any everyday four-door sedan or SUV.
- **IntelEngine crews get out of their car and fight.**
  - **What went wrong:** a crew set down far away (out of range of what ViceNet sees) was counted as "driver gone" 2 seconds in. They were told to fight from inside their car, so they circled and rammed things and never got out (5 off-duty cops, 23:50).
  - **Out of range isn't gone:** a driver out of range keeps driving over, and only counts as gone after 45 s unseen.
  - **Getting out:** when they pull up, the car stops, everyone gets out (told again while anyone's still inside), and each one is sent at you once they're on their feet. Anyone still inside after 8 s is sent anyway.
- **No more "at at" and "ago ago"** in IntelEngine reasons ("Jason killed Desmond at at Drug spot … 5 hours ago ago") and in several other texts: work visits, texts, last seen, fights, actions.
- **The text box shows the ViceNet version again**, next to the game's day and time.
- **NPC voice volume above 125%:** voices now carry further instead of getting louder sample by sample. Full volume reaches further from the speaker and the fade is longer. A voice that's already levelled most likely just clipped when it was made louder, so 260% sounded about like 130%. Below 125% the slider is the loudness itself, as before.

## 2.1.94

- **Fix face: a fresh copy when nothing else works.**
  - What went wrong: one of Sherrell's own items (7796F57D) wouldn't go back on in any outfit, so she stayed invisible. Each try showed her for a moment, then lost her again.
  - **New last step:** after the item-by-item try and the try from the look the game made her with, she's swapped for a fresh copy of herself, where she stands. The copy is in the look she was first seen in (her own face, hair and body, the way people come back after a restart).
  - **Clothes:** the clothes she had on go back on the copy. If they take part of her face or body off again, she stays in the clothes of that first look instead, visible.
  - **What carries over:** companions stay companions, and given guns come back by themselves.
  - **Limits:** this happens at most once in 3 minutes per person, and not while they're in a car.
- **Texting someone near you:**
  - **They react in person again.** 2.1.92 told people texting you never to say they're where you are unless "with" you, so someone nearby texted as if they were elsewhere. Being near you now counts too.
  - **The in-person reaction reaches further:** within 10 m as before, or within 25 m when you can see each other.
- **Texts know what just happened to them.** Their memories from the last 30 minutes (up to 3, newest first) now come first when they text you back, so "you hurt?" after a shootout gets answered by someone who knows they were in one.
- **No names of people they don't know.**
  - **What went wrong:** a scene's topic named someone ("Renee Pierce's horn honking"), and a man who'd never met her said her full name.
  - **Checked on every line:** every line is now checked just before it's said, in conversations with you and in scenes between NPCs. The full name of anyone the speaker doesn't know becomes "that woman" or "that guy".
  - **Scene topics:** these are masked like the rest of the scene.

## 2.1.93

- **IntelEngine business visits have variety, and they're good news as well as trouble.**
  - **Good news and trouble take turns.** Each visit is either good news or trouble, about half and half, leaning away from whatever the last visits were. After two bad ones, good news is very likely.
  - **New good-news kind, "opportunity":** an investor or buyer with a real offer, someone wanting to book the place, a supplier deal, a big order, a celebrity, a skilled job seeker, a tip-off, good press.
  - **No repeats.** A visit never has the same kind as either of the last two. The AI sees the last 8 visits and how each ended, and must come up with a completely different idea. If it picks a kind that isn't allowed this time, it's asked once more; after that a stock visit is used.
  - **Visits follow from each other.** One can be a consequence of an earlier one: someone sent after a fight, the paid-off inspector back for more.
  - **Fitted to the people there:** each one's role, pay or cut, terms, training level, how long they've worked for you, who the manager is, and how much the place holds. So you can get a recruiter after your best worker, or someone who heard what a worker gets paid.
- **Your enemies can send people after your businesses.**
  - When a nemesis's turf takes in one of your workplaces (their home is within 1.5 km, or their grudge started in that area), a trouble visit there is often (60%) sent by them. It names who sent the visitors, why that person hates you and what they want out of it.
  - That nemesis is then left alone for a while, like after their other stories.
- **The AI is told to get creative** with visits: strange offers, schemes, favours, stunts, rumours, people with a story. It's told to avoid the obvious stock visit.
- **Word gets around.** About 60% of the time, the visitors have heard what happened on the last visit or two, and can bring it up when you talk to them.
- **Visit history is saved.** Visits are now kept in employees.json with how each one ended (you there or not, and what it cost), the last 30 at most.
- **Your employees stop shooting people who are down.** After a business visit turns into a fight or shootout, the visit is checked every 2 seconds while it's on.
  - An employee in the fight whose visitor is down, dead, or hasn't fought back for 4 seconds goes for a visitor who's still up and fighting.
  - When none is left, they stand down.

## 2.1.92

- **IntelEngine's attacks are on by default.**
  - **Turned on:** ambushes, someone with a grudge coming after you, car jackings, drive-bys and shootings, off-duty cops after a cop killing, and a hit on one of your companions. Each can still be switched off on the Intel page.
  - **Your saved settings:** any of these that were still off (the old default) are switched on by this update.
- **Ambushes bring up to 10 attackers by default** (was 2). The setting now goes up to 20, and a saved 2 (the old default) moves to 10. The off-duty cops after a cop killing use the same limit.
- **Business visits:** protection rackets and rival crews now turn up with 3 up to 10 people by default (was 2 to 4). There's a new setting on the Intel page: "Business: at most this many in a gang or rival crew that turns up". Business people, the police, deliveries and inspectors still come 2 to 4 at a time. Business visits were already on by default.
- **Texts are written from where the person really is.**
  - Someone texting you is told where they are by name: the business or landmark from their real position, or where their day, their work or their home has them. They're also told how far that is from you and that it isn't where you are.
  - A contact across town no longer texts as if they were at your gym.
  - When nobody's position is known, they're still told they're not where you are.
- **"Sent their location" names the place the pin is on.** It used to show a place the AI made up. The notice and the map pin name it too.
- **Subtitles at the bottom of the screen: 2 lines at most.**
  - A long line now shows 2 lines at a time and moves on to the next 2 while it's on screen. Each part stays up for a time that matches its length, and that time stretches with the voice when one plays.
  - Only the newest line shows at the bottom. Lines no longer stack up from several speakers.
  - Overhead lines haven't changed.

## 2.1.91

Faces, combat and driving are untouched.

- **Silenced guns aren't heard by strangers.**
  - **How it works:** ViceNet.asi now reads whether the gun being fired is silenced (the game's _IS_PED_CURRENT_WEAPON_SILENCED), for you and for anyone shooting. A silenced shot is "muffled shots" instead of gunfire, and only your companions, plus anyone within 6 m of the shooter, know about it.
  - **What strangers don't do:** no reactions from people around, no scenes about it, and nearby talk isn't cut off by it.
  - **Not covered:** the game's own reactions are the game's.
- **Companions know how to shake the cops.** While you're wanted, they know the cops go on what they saw: new clothes (bought at a store, or changed into) or a different car make you harder to recognise and easier to lose them, and both is better than one. They can say so or suggest it. Once you've changed one of them, they know the cops have one thing less on you.
- **Employee outfits work like the companions' Outfit tab, any build.**
  - **The body-model limit is gone.** It wasn't the game's limit; it came from ViceNet's old way of respawning the person in an outfit.
  - **Set Role Outfit:** saves the clothing pieces the person is wearing and puts them on everyone in that role. A piece made for the other sex becomes the closest piece that fits them, which is CopyOutfit's matching. "Like that person" works the same way.
  - **Roles set before this update** hold the old whole-outfit data, so set them again once.
- **Getting hurt stays with them.**
  - **The problem:** a companion got run over, got up moaning, and offered to fetch someone a coffee. The hit was an event that left their prompt in seconds, and nothing told them it happened to them.
  - **Now:** being hit by a car, knocked out or knocked down becomes their own memory. For 15 minutes their prompt says it happened to them, that it's still the main thing on their mind (shaken, hurting, angry or scared), and that they don't act as if nothing happened: no cheerful small talk and no errands.
- **No repeated lines in conversations between people.** A Game Master scene line that matches, or nearly matches (75% of its words), a line said by anyone in the last 3 hours is dropped. A scene that's mostly repeats isn't played.
- **Conversations and gossip are rooted in what happened.**
  - **Game Master:** the scene planner and the scene writer now only pick topics that come from a listed event, something said around there, the place, or, for coworkers, their work. Gossip is about something that really happened, with no made-up incidents or scandals.
  - **Agency Engine:** its conversation topic also has to come from something that really happened: recent events, the recent conversation, a companion's "while you were together" list, the place, or work for two who work together.
  - **Custom prompts:** if you've replaced those prompts with your own, the new rules aren't in your copies.
- **Hiring and job forms: "24 hours?" hides the start and end times.** Their values are kept, so turning it off again brings them back as they were.
- **BuckMe and Snapmatic.** BuckMe is the money-transfer app and only for money. Snapmatic is the social app where people post and share photos, clips and stories. Both the setting description and World Knowledge say so: there's a new Snapmatic entry, and the BuckMe and "Phones and clout" entries are updated unless you've edited them.

## 2.1.90

Faces, combat and driving are untouched.

- **Companions know how long they've been with you, and what really happened.** (Agency Engine and every companion line)
  - **How long:** each companion's prompt says how long they've been with you, in game time ("about 4 days, since Monday 2:10 PM"), and that you were together the whole time. Before that they weren't with you, so anything they say the two of you did in that time has to have really happened.
  - **What happened together:** the notable things that happen with you around (importance 3 and up: a robbery, a fight, a death, being warned off, getting to your map pin) are kept for each companion near you, the last 30, in game time. Their prompt lists the last 8, newest first.
    - Those come first when they've got something to say, but only if they're notable; small stuff isn't worth bringing up, and saying nothing is fine.
    - The Agency Engine sees the same list, picks from it first when there's something worth raising, and answers "none" otherwise.
  - **Made-up past caught:** lines like "last night we…", "yesterday we…", "when we went to…" and "we were at…" are now checked against that list, their memories and their conversations. If it isn't there, the line is asked for again or dropped.
  - **Missing start date:** companions you already had get their start date the first time they're seen after this update, so for them the time counts from then.
- **Crouching is stealth.**
  - **Companions stay quiet:** while you crouch, they say nothing unless you speak to them yourself, or to the group, and they're answering. That means no scenes between them, no check-ins, no reactions and no chatter. In a fight they still shout.
  - **Your voice carries less:** crouched, only people within 45% of the usual hearing distance hear you (a setting).
- **Hostiles listen, and react when they catch you.**
  - **Who counts as hostile:**
    - the game has them disliking or hating you;
    - ViceNet has them as an enemy of yours;
    - their gang's people were hurt by you lately;
    - the police, while you're wanted;
    - anyone where you've been warned off.
  - **Hearing voices:** when they hear you or a companion talk and can't see you (out of sight, or more than 25 m off), the nearest two head for the voice. One calls out ("Who's there?", "What was that?"), tense, not chatty. Each does this at most every 45 s.
  - **Spotted while you sneak:** a hostile who suddenly has you in sight shouts at you and comes at you, at most every 60 s each.
  - **Trespassing:** when someone in the game warns you off (the game's own "warns off a trespasser" line), the area around them (60 m, 15 minutes) is somewhere you're not wanted. Everyone there knows it, so they're tense and warn you off instead of making small talk, and they count as hostile for the above.
- **New settings** (Stealth section): "Companions go quiet while you crouch", "Crouched: your voice carries (%)" and "Hostiles come to look when they hear voices". All are on by default.

## 2.1.89

Only companions' driving changed. Faces and combat are untouched.

- **No more reversing.** 2.1.88 let your companions' cars back up when stuck, and they did it far too much, sometimes whole stretches in reverse. That's taken out. They still go through lights and steer round traffic.
- **No more circling round you.** Once their car was up with you, the drive order every 6 s still sent them to the spot they were already at, so they circled.
  - **Now:** within 25 m of you while you're stopped or on foot, they pull up and brake, and stay put.
  - **Driving on:** they drive again once you're 35 m away or moving. On foot with Follow in car, they drive up again past 60 m, as before.
  - **Covers:** the extra car when yours is full, and Follow in car.

## 2.1.88

- **Companions' car speed is 100 mph by default.** This is the top speed their drive task gets, for the extra car when yours is full and for Follow in car. If your config still had the old default of 60, it's moved to 100. Any other value you set is kept. The setting goes up to 134 mph, the most ViceNet.asi takes. The game still slows them for traffic and corners.
- **Companions' cars no longer follow the traffic rules.**
  - **Honest account:** the drive-by crews and your companions both drove with the game's everyday driving style, which stops at red lights and queues behind cars. I claimed they drove "exactly the same" when the speed differed, and that same style is what made your companions stop at every light. What you saw the crews doing (going straight at you through traffic) is most likely the game's own combat driving once they're fighting, which a follow task doesn't give.
  - **Now:** your companions' cars after you (the other car when yours is full, and Follow in car) run red lights, don't queue behind cars, steer round cars, people and things instead, and back up when stuck. They stay on their own side of the road; the wrong-way driving was the chaos of the old chase style. The style bits are GTA V's, which the everyday style ViceNet already uses matches.
  - **Setting:** a new dashboard setting, "Companions' cars don't stop for lights or traffic", is on by default. Turn it off for the old rules.
- **Alejandra's hair: a new way back, from the look the game made her with.**
  - **What your 17:18 log shows:** Fix face put her two missing items (44E21C9012EFF88F, 44E21C905321E0F8) back three times. Each time nothing was in the way, and each time they were still missing afterwards. So the items themselves don't go back in item by item.
  - **2.1.87's later tries made it worse:** they also took off unnamed pieces, and at 17:18:40 that took 5 of her clothes off. That's removed.
  - **Now, when one try fails:** Fix face builds her outfit from the look the game made her with. The game puts her own hair and face in that look itself, not item by item. Her current clothes go on top, then any clothes from that look she wasn't wearing come off again.
  - **If that look has a face or hair that isn't hers** (the model's stock look, for someone ViceNet dressed differently), those come off and her own go back on, so Fix face never leaves someone with another face.
  - **The native this uses:** the game's _COPY_PED_BASE_OUTFIT_TO_COLLECTION. It's called with the same arguments as the outfit-copy native ViceNet already uses, because the two end in the same game function. Nothing else documents its arguments, and it has not been run in the game yet.
  - **The log now records:** how many items that look has, whether her hair was back right after it, whether it was still there after the leftover clothes came off, and any item the game's outfit refuses on any change of clothes ("the game's outfit wouldn't take …").
- **Companions stop standing next to enemies holding an aim.**
  - **Cause, from your 17:23–17:25 log:** mid-fight, the AI kept choosing AimAt for companions (Odette, Kayla, Ashley). That holds a gun on one person for 10–25 s without firing. ViceNet's companion loop leaves anyone who's aiming alone, so they stood there and nothing reassessed their target.
  - **Now:** when a companion is aiming at someone who goes down (dead, dying, writhing or knocked out), the aim ends and the companion loop picks the next target. When a fight is on, the companion fights the person they were aiming at instead of just holding the aim. A fight counts as on when you, the person aimed at, or the companion is in combat, or the person aimed at is shooting. AimAt as a threat with no fight going works as before.
- **"Put their own clothes back on":**
  - **What your log shows:** the outfit a companion keeps wasn't switched to their own clothes until after the change. Twice (17:20:27, 17:23:07) the keep check put Alejandra's last outfit back on ("their kept outfit is back on"). The 5 pieces 2.1.87 wrongly took off were part of that too.
  - **Now:** their own clothes become the kept outfit before the change, so the keep check holds them.
  - **Waiting instead of failing:** a change that comes while the face-and-hair check from the last one is still running now waits up to 20 s for its turn, instead of failing with "already changing".
  - **Logging:** every attempt is logged, so if it fails the log says why.
- **Companions turning their guns on you.**
  - **What your 17:26–17:27 log shows:** the game's own combat AI kept putting companions in a fight against you. Kayla was taken off you and turned back on you again 8 times in 20 s. ViceNet only undid the task each time, never the cause.
  - **Now, each time it happens:**
    - **Groups set to friends:** when the companion's relationship group is their own (your partner's or yours, the bodyguard setup you have), the game is told that group and yours are friends, both ways. A group that strangers share is never changed, because that would make every stranger in it your friend.
    - **Hits forgotten:** a hit they took from you is wiped from their memory.
    - **Logged:** what the game says the two of you are to each other, whether you hurt them, and which groups are involved. That way the log shows the real cause if it happens again.
- **Aiming at a companion by accident doesn't make them shoot you.**
  - **Why it happened:** being aimed at triggers the game's threat reaction, which puts them in a fight with you. ViceNet only checked for that once per 2 s pass, which was long enough for them to aim and fire.
  - **Now, every frame:** a companion in a fight with you is taken off you at once, back on their own foe if they have one standing. While your aim is on one of your bodyguards (who are in your partner's group), that group and yours are set as friends straight away, so the game has nothing to react to.
- **Enemies go for a companion they can see instead of walking past to you.**
  - **Someone already coming for you:** if a companion is at least 5 m nearer to them and in plain view, they now take that companion on instead.
  - **Someone hostile who hasn't noticed you yet:** they now notice a companion within 20 m whichever way they're facing, and up to 50 m in front of them.
  - **How often:** the check runs every 1 s, not every 2 s.
  - **Left alone:** a mission's own people, and anyone fighting someone else.
  - **Setting:** this is part of "Your enemies fight your companions too".
- **Riders in the other car shoot out of it.**
  - **Before:** armed companions riding in the overflow car or in a Follow in car car sat through every fight, because the companion loop skips those cars.
  - **Now:** every 1 s, each armed rider (not the driver) shoots out of the window. When you're in a fight, they pick a target the same way your own passengers do. Otherwise they go for anyone fighting them or another companion within 70 m and in plain view. The drive-by task keeps the driver driving.
  - **Settings:** the same as your own car: "Companions join your fights" and "Companions shoot from the car".
- **Companions pick the closest, most dangerous target they can see.**
  - **How a target is scored now:**
    - someone shooting right now counts 10 m nearer;
    - someone holding a gun counts 4 m nearer;
    - someone with nothing in their hands counts 8 m further;
    - past 20 m, every metre counts double;
    - of the best three, one with something in the way (a wall, a car) counts 12 m further, so they take the one they can actually shoot.
  - **How often:** a fighting companion's target is looked at again every 0.5 s (it was once per 2 s pass). The moment the person they're on goes down (dead, dying, writhing or knocked out), they switch. They also switch when someone else is clearly better, by 3 m or more on that score.
- **Give All Gun** under My Group in the text box options: every companion gets a gun like the one in your hand, in their own game inventory with ammo, checked by the game as with any hand-over. You keep yours. There's one notice for all of them.
- **The people strip under the text box:**
  - It wraps around: Left on the first name goes to the last one, and Right on the last name goes back to the first.
  - It only holds the names that fit in the box, so Left/Right can't land on a name you can't see.
  - Whoever is picked is always shown.
- **The text box hint** no longer says "Up: settings". Up hasn't opened them since 2.1.49. The right side now shows the game's day and time (e.g. "Saturday 9:41 PM").

## 2.1.87

- **Follow in car now uses the overflow car's loop.** Only the 2.1.86 overflow car drives decently, so FollowInCar has been rebuilt on that loop.
  - **Now, like the overflow car:**
    - ViceNet's companion loop leaves them alone completely.
    - They go straight into their own car at the wheel, with no walking to it, and are put back in at once if they come out.
    - Every 6 s they drive to where you are, the IntelEngine crews' way, at "Companions' car speed".
  - **Removed from the old loop:**
    - the busy hold, which any fight cleared, along with their driving;
    - the "that isn't their car: get out" check every 8 s;
    - walking over to their car;
    - the back-up-when-stuck moves;
    - pulling up 50 m from you.
  - **When you're on foot:** they wait in the car and drive up again once you're more than 60 m away.
  - **Kept:** they drive you when you get in their car as the passenger. When you've both reached your map pin, they park and walk with you.
- **They stop 15 m from you, not 10 m.** This applies to the overflow car and to Follow in car.
- **Fix face: still not fixed for Alejandra.** Your 12:01–12:02 log:
  - **What happened:** the robbery outfit had a beanie, and after the swimsuit change two of her own items (44E21C9012EFF88F, 44E21C905321E0F8) were gone. Fix face put them back twice. The game reported each change done, and both items were still missing.
  - **The repair found nothing in their place.** It only looked at items the game lists as body.
  - **Why I think it failed, not confirmed:** 2.1.85 kept every hair-named (GROOM) item on through a change of clothes and hid them from the list. If the beanie brought one with it (a hair-under-hat item), it stayed after the beanie came off and kept her own hair from going back.
  - **Changes:**
    - That guard now only protects their own items, so anything that came with a hat can come off with it.
    - Fix face now makes three tries. The first takes off non-own body and hair items. The next two also take off any unnamed piece that isn't theirs.
    - The log names every item put on, taken off and still missing, so if it still fails the next log shows exactly what's in the way.
  - **Not verified in game.** If her hair still doesn't come back, the log line "face and hair, try 3" is what I need.

## 2.1.86

- **The overflow car is driven only by the IntelEngine crew's drive loop.** I went back through what else was still acting on its driver and riders:
  - **The companion loop still ran on them.** 2.1.83–2.1.85 only held them with the "busy" hold. That loop's fight handling still ran first: any fight around them cleared their driving task and took the hold off. The hold also kept the ped-group logic going.
    - **Now:** ViceNet.asi has an overflow flag (OFCAR). While it's on, the companion loop skips them completely, the way nothing touches a crew in their car. That means no follow, no getting into your car, no catch-up, no fight handling and no ped group. Their own drive loop is all that moves them.
    - The flag comes off when the run ends, when they're told to get out, and whenever ViceNet.exe reconnects.
  - **Every spoken line turned them in their seat.** A companion talking turned to face who they spoke to, and that replaced a driver's driving task for 3 s on every line.
    - **Now:** nobody in a car is turned. Their head still turns.
  - **"Get out" fought the overflow loop.** FollowOnFoot or "get out" took them out, and the overflow loop sat them straight back in.
    - **Now:** telling the driver stops that car and everyone in it walks with you. Telling a rider takes only them out.
  - **What's left is the crew's loop:** every 6 s, drive_car to where you are, stopping 10 m short, with the same drive task, driving style 786603 and driver ability 1.0. The two differences, both asked for:
    - anyone out of their seat is put back in (you OK'd that);
    - the speed (below).
- **Companions drive faster after you.**
  - **Before:** the drive task had a fixed 18 m/s (40 mph).
  - **Now:** a new dashboard setting, "Companions' car speed (mph)", next to the other companion settings. It defaults to 60 mph and covers both the overflow car and Follow in car. Everything else about the driving stays the same. The game still slows them for traffic and corners.

## 2.1.85

- **Hostiles who see a companion go for them, even before they've noticed you.**
  - **Before:** someone hostile to you only went for a companion once they were already fighting you. A gang member who hadn't spotted you could stand looking at your companion and do nothing.
  - **Now:** every 2 s, anyone the game has as hating you who isn't fighting yet goes for a companion they can see:
    - **Can see:** the companion is within 50 m, in front of them (120°), and nothing is in the way.
    - **Then:** your companions fight back as in any fight.
  - **Left alone:**
    - your companions and your staff;
    - anyone already fighting;
    - a mission's own people (a game script owns them and ViceNet didn't make them), so a story mission isn't broken.
  - **Setting:** "Your enemies fight your companions too" (on in your config).

- **Fix face actually puts the face and hair back.**
  - **What it did:** applied their current body items again, plus any this session's readings remembered that had gone. Your log shows it didn't work: Elena's "4 of their own kits went missing: put back" came three times (11:25:21, 11:26:57, 11:27:08) and her face still didn't come back. The repair only ever added items, and anything the game had put in their place stayed on. That's the most likely reason the old items didn't stick. Your log doesn't say which items they were; from now on it does.
  - **Now:**
    - **What gets saved:** the first clean reading of each person's own body is saved with them. That's whatever the game lists as theirs that isn't clothing: face, head, hair, hands, skin, body shape. Before, it was only kept until ViceNet closed, and every later reading was merged in, stand-ins included.
    - **What Fix face does:** puts exactly that body back, in the same states. Any body item that isn't theirs (what the game swapped in) comes off in the same change. It reads them again afterwards, tries a second time if anything is still missing, and tells you on the dashboard if it still didn't work.
  - **After a change of clothes:** with nothing on their head, the same repair runs by itself whenever any of their own body went missing. With a hat or mask on, nothing is put back under it until it comes off.
- **A change of clothes never takes hair off.**
  - Taking pieces off now always leaves out their own body items and anything the catalogue calls hair, facial hair or hair colour (the GROOM items). That covers "everything else off" for a new outfit, Take off, and Remove outfit.
  - The Outfit tab no longer lists hair as a piece of clothing.
  - **Why:** a hair kit the game had once listed as clothing on someone could be shown as an unnamed piece and taken off with the rest.
  - **Fix face is the only thing that removes body items,** and only ones that aren't that person's own.
  - **Limit:** ViceNet can only save what it reads. Someone whose face was already broken the first time it reads them (after this update) has that saved as their body. To fix that, clear `orig_body` from their record.

- **Companions get in and set off faster when you get in a car.**
  - **What your 11:16 session (2.1.84) showed:** you got in at 11:18:35. Natasha and Elena sat down 4.3 s later and Isabel 6.2 s later. Only at 11:18:43, 7.6 s after you, was the overflow car told to go.
  - **Why:** the companion pass runs every 2 s, so it could be up to 2 s before anyone reacted to you getting in. Anyone who had reached their door waited for the next pass to be seated. And the ones who don't fit were sent toward your car's last free seat. They only found out it was full once the others had sat down.
  - **Now, in ViceNet.asi:**
    - **Starting:** the companion pass runs the moment you get in, not up to 2 s later.
    - **Seating:** while you sit in a car, a 0.4 s check seats anyone who has reached their door at once, with the same seat and the same distances as before.
    - **Running:** once you're sitting in the car, they run over instead of walking.
    - **Who doesn't fit:** anyone ranked past the car's free seats is told the car is full straight away, so the other car is set up right away and they don't walk to your car first.
    - **Who counts for a seat:** a companion held by another action (the other car after you, an errand), told to wait, or off on their own for a bit no longer keeps a seat from the ones behind them.
  - **Now, in ViceNet.exe:**
    - The other car is set up 0.5 s after the "full" report (was 1.5 s).
    - Its driver and riders are checked every 0.5 s until they've set off, so they're seated and driving at once. After that it's the crew car's 6 s rhythm, unchanged.
- **The other car no longer gives up when it falls behind.**
  - **What happened:** at 11:21:29 your log says "overflow car stopped: their driver is gone". Dulce was still on the road (at 11:21:06 she was on the horn). She had fallen out of the nearby list, which only covers 300 m, and the car was given up for lost. After that, nobody in it followed you any more.
  - **Now:** when a driver drops out of that list, the game is asked directly whether they still exist. If they do, they keep driving after you. The car is only stopped once the game says three times in a row that they're gone.

## 2.1.84

- **Visitors walk straight up to you and talk when they're with you.**
  - **What happened (Miller Pruitt, 11:03):** he said his piece from 32 m off, by his car. ViceNet then decided he was "stuck" every 3 s, because walking round his own car didn't bring him closer, and sent him on a 5 m sidestep each time. That's the back and forth. When he finally reached you he had already "said his line", so nothing was said.
  - **The line:** a friendly visitor's reason for coming is now said face to face, within 6 m, not from 18–35 m away. From further off they only call out to you ("Hey! Coming over") and keep the real line for when they're with you.
  - **Stuck:** someone only counts as stuck when they themselves haven't moved 2.5 m in 8 s and got no closer. Walking round their car isn't stuck. After a sidestep the 8 s count starts again, so the sidestep can't repeat every 3 s.
- **No gossip about a companion who's standing right there.**
  - Lines that talk about anyone present (a companion, or anyone else ViceNet has a name for, within earshot) in the third person are now caught, the same way lines about you already were. In a conversation they're asked once more: say it to them or say something else. Still the same, the line isn't said. In a Game Master scene the line is dropped; a scene that was mostly about them isn't played.
  - Fixed along the way: "Natasha, you good?" in quotes wasn't recognised as said *to* Natasha. That also applied to lines with your name.

- **Companions stop aiming at people who are down.**
  - **What happened (your 10:56–10:59 fight):** Elena, Essence, Natasha, Dulce, Renee and Isabel stood around Lazaro Cruz for two minutes with their guns on him while he lay there groaning. ViceNet only counted a foe as out of the fight when the game said dead or knocked out; a wounded enemy writhing on the ground still counted as a target.
  - **Now:** writhing on the ground (the game's IS_PED_IN_WRITHE) counts as down too, everywhere companions pick or keep a foe: choosing who to fight, switching to someone closer, and the "aiming but not firing: made to fire" burst. They move to someone still fighting, or go back to following when nobody is left.
- **Enemies go for your companions too.**
  - **When:** sending enemies at your companions only ran while you yourself were in the fight. Now it also runs when only your companions are fighting.
  - **How many:** about two in three enemies now go for your companions (it was one in two), always leaving at least one on you.
  - **Setting:** this is "Your enemies fight your companions too", which is on in your config.
- **Busted or wasted wipes the slate, and companions know it.**
  - **Cleared at once:** the wanted level, the chase, what the police had seen of you (the car, the clothes), and the laying-low state.
  - **What companions are told:** for the 15 minutes they remember the bust or the death, unless you're wanted again since: the wanted level is gone, no cops are after you, and the old chase is over. They don't talk as if the police are still looking for you or know your car.
  - **Their first line after:** also knows the chase is wiped.

## 2.1.83

- **Overflow cars rebuilt on the IntelEngine crew car's own loop.**
  - **What happened (your 2.1.82 log):** the overflow car was run by the "follow in their own car" system. Its "that isn't their car" check put Natasha out of her car every 9 s for a minute (10:46:23–10:47:17); she got back in and was put out again. That's the stuck, wrong-way driving.
  - **What also happened:** Natasha's report came while the first car was still being set up, so she got her own car instead of riding along. Dulce never reached Elena's car on foot and ended up driving a third one.
  - **Now:** that system isn't used for overflow cars at all. Each overflow car runs a copy of crewcar.go's loop: a look every 1.5 s, and every 6 s drive_car to where you are, stopping 10 m short, ",fast". Nothing else is sent to the driver.
  - **Carpool:** one assignment at a time. Anyone whose report arrives while a car is being set up goes into that car if it has a seat (up to 3 riders); a second car is only for the ones who don't fit.
  - **Seating:** everybody is put straight into their seat (driver at the wheel, riders in seats 0, 1, 2). Nobody walks over to the car.
  - **Getting out on their own:** a driver who gets out (a crash, the game's reaction) is put straight back at the wheel.
  - **No seat after all:** a rider who still isn't in after 2 tries (a 2-seater) gets their own car.
  - **Kept as before:** they wait in the car while you're out beside it, and get out once you're 20 m from it or out for 20 s. A car still standing near you is used again.

## 2.1.82

- **Companions follow you in their car with the IntelEngine crews' exact driving.**
  - **What was still different:** 2.1.80 only matched the drive call inside ViceNet.asi's own follow-in-car "chaser". That system was re-evaluated twice a second and handled differently on top of it, while the crew is simply sent one command every 6 s.
  - **Now:** a companion after you in their car is sent exactly what the crew is sent. It's the same command from the same place (ViceNet.exe), with the same values: drive_car to where you are, stopping 10 m short, ",fast", every 6 s. The chaser no longer takes over when they get in.
- **Overflow cars carpool.**
  - **What happened:** your last session made two cars, Dulce with Elena, then Isabel on her own, because Isabel's no-seat report came 2 s later.
  - **Joining:** a companion with no seat in your car now gets into an overflow car that still has room (up to 3 riders) before anyone else drives. With 2 extra followers and one with a 4-seater, both go in that car.
  - **No room after all:** a rider who still isn't in after 3 tries (a 2-seater) gets their own car after you.
- **Their car is used again.** When you get in and it's full, whoever's own car is standing within 100 m of you drives (last time's driver first), so the car that's still there is used rather than another one being brought.
- **They get out when you walk off, not the moment you step out.** They stay in their car while you're out next to it. Once you're 20 m from their car, or out for 20 s, they get out and walk with you.
- **Companions never aim at you or fight you.** The game's own reactions (your gun swinging past them, a stray hit, a group they share with someone you're fighting) could put a companion in combat against you. ViceNet.asi now checks every companion on every pass: a fight with you is taken off them at once, and they're put back on the foe they had. It's written to the log when it happens.

## 2.1.81

- **"ViceNet Settings" in the pause menu works.**
  - **What happened:** clicking it only counted up a number that nothing reads, while telling the pause menu the click had been handled. Nothing opened and the pause menu was left stuck.
  - **Now:** ViceNet's settings open right away over the paused game. The row takes the page the way VISE's pause-menu API is meant to be used, so the pause menu doesn't react to the keys you press in ViceNet's menu.
  - **Closing it:** the focus goes back to the "ViceNet Settings" row, with the game still paused.
  - **If ViceNet.exe isn't running:** the click is passed straight through.
- **Asterisks only ever around roleplay actions.**
  - **What happened:** the dialogue model put emphasis (*pendejo*), names (*Crocodile Dundee*) and whole spoken lines (*Ay no, she's armed, get down!*) in asterisks.
  - **Now:** every line is checked after the model writes it. A *pair* stays only around an action or look in the third person (*glances at the street*, *shrugs*, *her eyes narrow*). Anything else loses the asterisks and stays as spoken words, including anything with ! or ?, "I", "you" or "we".
- **Your car is full: the rest of your followers follow in another car.**
  - **How:** ViceNet.asi reports each companion with no seat left in the car you're sitting in. One of them (at random, among those with a car of their own) drives their car after you, with the IntelEngine crew driving, and up to three others who didn't fit ride with them.
  - **Getting out and back in:** you get out, they get out and walk with you. You get back in and it's full again: the same driver and car go again while the car is still there, otherwise another one of them drives.
  - **Follow in Car:** companions you told to follow in their own car aren't touched. Telling an overflow driver to follow in their car makes it theirs to keep, so it doesn't stop when you get out.
  - **Setting:** "Full car: the rest follow in another car" (on).
- **Outside seats are a setting.**
  - **What happened:** some cars have seats on the outside (the hood, the back), and companions ended up riding there.
  - **Now:** "Companions may ride on the outside of a car" is off by default. A car is then full at its inside seats (4 in a four-seater, 2 in a two-seater).
  - **Not affected:** boats, helicopters and planes keep every seat.

## 2.1.80

- **Companions following you in their car now drive exactly like the IntelEngine crews.** That's the same call the crew car makes (crewcar.go's drive_car "…,10,fast"), which drove sensibly in your drive-by. What changed:
  - **Where they drive to:** where you actually are. Before, it was a point worked out 10 m behind your car, which could fall off the road or in the other lane and kept changing their route.
  - **Speed:** 18 m/s with no cruise-speed override (was 20 m/s plus an override).
  - **Stopping:** 10 m short of you (was 6 m).
  - **New route:** every 6 s (was 5, 10 or 20 s by distance; the "follow in car" seconds in Settings no longer apply to this).
  - **Unchanged:** the everyday driving style and driver ability 1.0, which were already the same. Pulling up near you when you're on foot and backing out when stuck for 30 s stay as they were.

## 2.1.79

- **Outfit tab: clothing only, every piece of it.**
  - **What happened:** 2.1.78 listed every item with no name, and some of them were face and body parts.
  - **How it's decided now:** the game itself says which items are clothing, the way Hot-CofVIe gets its clothing list. ViceNet.asi lists each person's outfit twice in the same moment: everything (needed for dressing), and the game's clothing-only list, which leaves out the body, head, hands, hair and body shape.
  - **What's shown:** only clothing, named from the catalogue when it can be and by its id when not ("Clothing 1A2B3C4D (no name)"). Face and body parts never show.
  - **Also using it:** "take off the outfit / all clothes", a new outfit replacing the old pieces (unnamed clothing included), and the face repair, which now knows exactly which kits are body.

## 2.1.78

- **Attack a peaceful visitor at your business, and they all turn on you.**
  - **When:** you hurt any of them (a hit, a shot; not a car bump) while they came to talk.
  - **What they do:** every one still standing arms up and attacks. The first goes for you; the rest spread across your companions near you (60 m) and your employees there.
  - **Your side:** your employees fight back, and companions stay on your side.
  - **How it ends:** when they're all down, or when you've left. They stop walking up and talking, and never "head off" mid-fight.
  - **Afterwards:** they remember why it happened, and it's an event the people around know about.
- **Companions hold the aim steadily.**
  - **What happened:** while a companion held a gun on someone, their follow and fight handling (the bodyguard "busy" ends when there's a fight, combat positioning, the forced burst of fire) took turns with the aim, which was also re-issued every 2 s. So they kept raising and lowering the gun.
  - **Now:** while they aim, nothing else touches them. They keep the aim until its time runs out, it turns into a fight (someone gets hurt), or you get in a car, which ends it. The aim is only re-issued when the game's combat AI has just taken them over, or every 8 s to be sure.
- **People walk over to talk.**
  - **When:** out of a fight, someone talking to a person 5 to 60 m away (you, or another NPC). This covers Game Master scenes too: the one starting walks over.
  - **How:** they walk over first, or run when it's more than 20 m or urgent, and start talking once they're within 3.5 m (15 s at most). The one they're talking to stops for them.
  - **Never:** on the phone, to themselves, in a car, or while aiming. A companion is held from following you while walking over, and follows again after.
  - **Not with their own people:** no walk to the people they're with ("Who they're with"), their crew, or between you and your companions or two companions.
  - **Always facing:** they turn to face who they're talking to every time, walking over or not.
- **Outfit tab: every item they have on is listed.**
  - **No name anywhere:** a piece shows by its id ("Unnamed item 1A2B3C4D", could be part of their body), with Take off behind a confirm.
  - **Outfit sets and other named items:** shown by their internal name.
  - **Hidden:** only what the catalogue names as body (hair, face, tattoos, nails, teeth).

## 2.1.77

- **ChangeOutfit no longer spawns a new person.**
  - **What happened:** when Natasha was asked for a raid outfit, she used the old ChangeOutfit. It swapped her for a freshly spawned copy in a look the game picked.
  - **Now:** it works through the clothes system and takes any outfit asked for ("a raid outfit", "something sexy", "formal and black", "what a nurse wears"). The person's own AI names the pieces for their body in the line it's already writing (e.g. black tactical vest, black cargo pants, black combat boots, black balaclava, gloves), so there's no extra AI call. Each piece is found in the game's clothes.
  - **Colours for the whole outfit** ("all black") go on every piece without a colour of its own.
  - **Fallback:** a known style (fancy, sexy, beach…) fills in the pieces only when none were named; anything else without pieces is refused, so nothing random goes on.
  - **DressInStyle:** merged into ChangeOutfit.
  - **Letting an employee go:** their own clothes go back on through the clothes system too, instead of a respawn.
- **The matcher knows raid gear:** tactical, bulletproof and kevlar vests and plate carriers (body armour), combat, tactical, military and work boots, and gloves.
- **Pieces the game's clothing list doesn't have:** a garment that only has an internal name (in Hot-CofVIe's catalogue) is now listed, named from that name, and can be taken off or matched. Fingernails and teeth grills count as body and are never shown or taken off.
- **Items no catalogue names at all:** listed under "more items no catalogue names", where Tara's helmet would be (some body parts show up there too, so there's a warning).
- **Never "naked" from one early reading.**
  - **What happened:** Tara copied Erin's outfit and was announced "out naked", which set off a whole conversation about it. Her clothes were read 0.6 s after the change, before the game had them on.
  - **Now:** clothes just put on are read again until they show (up to about 4 s); if they still don't, nothing is announced.
- **Face and hair kept.**
  - **Put back:** the body's own named kits (face, hair, tattoos) are remembered whenever nothing is on the head. After a change, any that went missing go straight back on.
  - **Redrawn:** when a helmet, hat, mask, glasses or outfit set comes off, what they wear is applied once more as it is, which redraws a face the game left blank.
  - **Unnamed kits are never put back on their own:** one could be the helmet that was just taken off.
  - **Fix face:** a button on the Outfit tab does the same by hand.
- **TakeOffAccessory:** "take off your helmet" now uses the clothes system. The old knock-off is only for a prop it doesn't have, and the face is checked after it.
- **Leaving in the car they came in.**
  - **What happened:** Flor's visit ended, she didn't get into her car within 35 s, and she walked off into a bush.
  - **Now:** a person who doesn't get in walks right up to the car and is told to get in again. Still not in, they wait by the car, and are seated in it once you're 60 m off (never in front of you). They only walk if the car is gone.
- **Outfit tab:** "Any outfit" (the look and its pieces), Fix face, and the list of unnamed items.

## 2.1.76

- **Finding clothes from a description, rebuilt.** Runs on your PC, no AI call.
  - **What happened:** Shelby was told to put on a bandana and got "Drip Drops Cap, Red". "Bandana" only narrowed it to Hats & caps, so every red cap scored the same. The second try was a green headscarf, because "tied" and "head" (in "headscarf") outweighed "red".
  - **What's indexed:** every piece once, by the words of its English name from the game's assets (clothing.tsv), its colour/style, and its internal name split into words (Hot-CofVIe's GARMENT_S01_BANDANAPIRATE_FR1 → bandana, pirate).
  - **The kind comes first:** bandana, heels, tank top, crop top, sports bra, cocktail dress, dress shoes, flip flops, knee-high boots and 120 more. Only pieces of that kind can win, and pieces whose real name says it beat pieces that only match by internal name.
  - **Then the colour:** colour families count, so scarlet and burgundy are red and charcoal is grey; the very word counts a little more.
  - **Then where it's worn:** "around the face" puts a bandana on the face; on its own it goes on the head.
  - **Then any word of the piece's real name:** "ringer", "satin", "joggers", "leather".
  - **Tested against your 4,859 pieces:** "a red bandana", "black heels", "white tank top", "red bikini", "knee high boots", "dress shoes" and 20 more all return the right kind of piece, and the asked-for colour when one exists for that person. Women's head bandanas don't come in red, so the closest one goes on.
  - **Several pieces in one go:** "a black dress and heels, gold earrings" is three pieces.
  - **Bikinis:** "a red bikini" on a woman is the top and the bottoms.
- **New action, DressInStyle:** "wear something fancy", "something sexy", "formal and black", "beach clothes", "gym clothes", "club outfit", "all white casual", "street", "comfy", "business", "biker", "country".
  - **The look:** a whole outfit for a woman or a man (a dress and heels; a blazer, shirt, trousers and dress shoes…), each piece found by the matcher in the colours asked for (leather, satin and the like count too).
  - **What comes off:** the current outfit; underwear, socks and jewelry stay unless the look has its own.
  - **All or nothing:** if a look can't be put together, the next one is tried; if none fits, nothing changes.
- **New action, RemoveOutfit:** every piece of clothing comes off, underwear included.
- **CopyOutfit:** a piece made for the other sex now becomes the closest one that fits (same kind and colour) instead of being left out. The dashboard's copy box also finds people by name, and has "Dress like you".
- **ChangeOutfitItem, WearClothes, TakeOffClothes:** unchanged, now on the new matcher.
- **The kept outfit no longer undoes a change.** Shelby's headscarf was swapped back 1.2 s after it went on: the keep check ran before her kept outfit was updated. Someone whose clothes changed in the last 90 s, or are changing now, is left alone, and the new outfit is read until the game answers.
- **One clothes change per line:** action scaffolding no longer adds TakeOffAccessory or a second clothes action to a line that already changes clothes. It had knocked off the "hat" right after the bandana went on.
- **NPC page tabs:** Identity (first), Meta Data, Packages, Usual day, Outfit, then the rest. The Meta Data tab is now just the metadata, items, "say something" and plugin data.
- **Outfit tab:**
  - **Each piece:** Change (describe what it becomes, e.g. "a black one") and Take off.
  - **Take off:** the outfit, all clothes, or a group.
  - **Dress in a style:** one-click styles with an optional colour box, or a style in your own words.
  - **Also:** put on pieces, copy someone's outfit (or yours), their own clothes back on, keep or forget the outfit.
  - **Settings for everyone:** folded away below.

## 2.1.75

- **Men's and women's clothes (MR / FR).**
  - **How it's decided:** the piece's internal name comes first: MR is men's, FR is women's ("GARMENT_S01_TSHIRTCREWNECK_MR1_013_024"). The names are read from Hot-CofVIe's catalogue_names.tsv (5,602 pieces carry the code). After that come Hot-CofVIe's L/J fits, then words in the piece's name.
  - **Picking a piece by hand:** a piece for the other sex is refused.
  - **Copying an outfit:** only the pieces that fit the person go on.
- **People change clothes by themselves.**
  - **New action, ChangeOutfitItem:** take something off and/or put something else on. It's used when you ask, and on their own when what they have on doesn't suit where they are or what they're doing (they say so in the line). WearClothes says the same now.
  - **When the place changes:** somewhere new for 20 s, going inside, rain starting or stopping, or night falling. One quick check then looks at the companions near you (and people talking with you) and what each has on. Someone whose clothes clearly don't fit, and who would care going by who they are, says so in a line and changes. Most of the time nobody does.
  - **Place rules go first:** anyone a rule dressed is left alone.
  - **Settings:** NPC page > Clothes tab > Outfits: on/off, "and say so", also people talking with you, at most one check every N minutes (8), and how often they really change.
  - **Already in every person's context:** what they have on and where they are.
- **No made-up shared past.**
  - **What happened:** Marcus said "you remember that clown from the Robinson file?". Agency's Stories topic was a story from his own life (a client in a red bandana), but it was said as if Jason already knew it.
  - **Stories:** a story is now always told as new ("I had this client once…").
  - **Every line:** each person's rules now say their past with anyone is only what's in their memories and conversations.
  - **New guardrail:** a line with "you remember…", "like I told you" or "we talked about…" about something that's nowhere in their conversations or memories is asked again once; if it's still made up, those sentences aren't said.
- **Visits to your business.**
  - **What happened:** the two plainclothes detectives at Gas Station Xero waited by their car 47 m from Flor, never moving or saying anything. Then "they left" came up 3 minutes later while nobody went anywhere.
  - **Coming for one of your people:** they now walk over to that person and have it out (the leader says why they came, your employee answers).
  - **Coming to talk to you:** they walk up to you once you're within 80 m of them, or 45 m of the place.
  - **Ending:** it counts as talked out only after lines said during this visit. With nobody saying anything, it waits the full 10 minutes.
  - **The notice:** it comes once they're really going: back in their car, or walked off.

## 2.1.74

- **Lip sync on the face stays on by default.** It's been the default since 2.1.71, and your config has it on.
- **No more hitching while someone talks to you.**
  - **The cause:** while the talk package lasted, people were given a 2-second "face them" task every 2.5 seconds. Between two of them, the game's own AI turned them away for a moment, and they turned back: a hitch every 1-2 seconds.
  - **Now:** they stand and keep facing you for as long as the package lasts. They get one long facing task, given again only before it runs out, if they turn away or if they start to walk. When the package ends (a few seconds after you last spoke to them), the task is cleared and they go back to what they were doing.
- **People you've talked to react to gunshots.** When there's gunfire within 90 m of you (anyone's, yours included), or someone starts running from something, ViceNet lets go of them at once. Their facing task is cleared and their talk package dropped, so the game has them run or take cover like everyone else. Before, the talk kept them standing there facing you through a shooting.
- **Companions walking the wrong way.** When something stood between you and them, companions retraced your path from the crumb nearest to them, even an old one. After you turned back past them, they walked your whole old path away from you first. Now they start from the crumb with the shortest way to you. They only retrace your path when that way is at most about twice the straight distance; otherwise the route planner takes them straight to you. They also stop retracing as soon as you come back toward them.
- **Companions stuck on objects.** Every other try, a stuck companion first steps 3 m clear to one side (left, then right), then the route planner takes them to you again. Before, the planner sent them straight at you again and again, into the same car or post. Each try is now in ViceNet's log ("[follow] … stuck … m from you").
- **Companions repeating each other.** When a line goes to the whole group, the second answer is checked for the same point in other words: three or more shared key words ("followin' through", "here's to a Sunday"). If it matches, they stay quiet. The older checks only caught near-identical wording.
- **No more talking about you in the third person while you're right there.**
  - **NPC-to-NPC scenes:** when you're within earshot, the scene planner is told not to pick you as the topic. (Shelby and Erin's scene was planned around "the stranger's spending habits" while you stood with them.) Lines that still call you "the stranger", or use your name but aren't said to you, are dropped. If that leaves less than two lines, the scene isn't played.
  - **Lines to someone else:** a line to someone else that talks about you like that while you're right there is asked for again once: say it to you directly, or say something else. If it's still about you, it isn't said.
- **Tone words in lower case.** "amused You walk up…" (the scene's "[tone]" came back without its brackets) is caught now too.
- **Hostile visitors fire right after their line.**
  - **Timing:** they open fire half a second after their line ends. Before, they waited until 2-4 s after it started.
  - **The bug behind "too long":** a hostile visitor whose arrival set off the game's own threat reaction counted as "already fighting", so their attack was skipped. The game's fight then ended by itself and they never came at you (Tammy Ortiz at 03:44: she said her line, then talked and walked away).
- **A hostile visitor's crew on foot comes running from out of sight.** They spawn behind you, 45-70 m off and out of view, and run in. They raise their guns once they're within about 16 m. Before, they appeared 4-8 m round the leader, right in your face, and were easy to drop the moment they showed up. A hostile visitor who has to come on foot now starts 95 m off (was 65).
- **Someone who came to hurt you never becomes your companion.** Wayne Bradshaw, sent with Carlos Delgado for payback, became a companion through FollowPlayer, added mid-fight by action scaffolding.
  - **Refused now:** any action that would put them on your side (follow, come along, fight alongside, bodyguard, hire) is refused for anyone who came after you, for 30 minutes.
  - **Already a companion:** anyone like that who is already your companion is let go.
- **Companions no longer stay "in a fight" after it's over.** The game's combat flags linger long after a fight. Sitting in your car with nobody around, your companions stayed "in a fight": they said nothing normal, and kept shouting about enemies who were gone ("Three on the left, Wayne's down!"). Now a fight only counts while it's real: you're shooting, someone within 70 m is shooting, or someone is fighting you or your companions, within the last 12 s. Without that, there's no fight chatter, companions talk normally, and their fight ends. A callout also needs an enemy near them.
- **A crew that pulls up says what's going on.** When a carload of a hostile visitor's crew gets out and goes for you, one of them shouts why they're there, and tells you to get out of the car if you're in one. Before, you could be dragged out of your car by people who never said a word.
- **Fight callouts without metres.** Companions' callouts no longer say exact distances ("23 meters"). They say it the way people shout in a fight ("behind you!", "he's close!"); the AI gets "close", "not far off" or "a way off" instead of numbers.
- **Dynamic bios are set per person.** Use the switch on someone's Character Bios tab. The all-NPCs switch is gone from the NPCs page and from Settings. Anyone you haven't set follows the old switch, so nothing changes by itself.
- **NPCs page filters:** "Alive" and "Alive and persistent", next to "Deceased".
- **Persistent people kept alive at once: 32** (was 16). You can change it in Settings > Memory, bios, vision. If yours was still the old default of 16, it's raised to 32.
- **ViceNet's own clothes** (no Hot-CofVIe bridge needed). ViceNet reads what someone wears and dresses them with the game's own outfit collections and outfit tasks, following VISE's research notes (layouts only).
  - **NPC page > Clothes:**
    - **See the pieces** they have on, named from the game's catalogue.
    - **Take off** one piece, a group (top, outerwear, bottom, feet, hat, glasses, mask, jewelry, underwear, full), the outfit (all but underwear and socks), or everything.
    - **Their own clothes back on:** what they first had on.
    - **Put on** pieces: describe them or pick them, several comma-separated. A piece of the same kind comes off first.
    - **Copy someone's outfit.**
    - **Keep this outfit, or forget it.**
  - **AI actions:**
    - **WearClothes**, **TakeOffClothes**, **PutOwnClothesBack** and **CopyOutfit**.
    - **Who:** themselves, someone nearby, or you.
    - **Descriptions are matched on your PC:** names, styles, colours, and men's or women's pieces. The fits come from Hot-CofVIe's catalogue when it's installed; otherwise the piece's name decides.
  - **Companions keep their outfit:** what they change into goes back on when it's gone (a new game, a respawn, rejoining you).
  - **Companions dress for the place**, with rules you can edit in Outfits (everyone), on the NPC page's Clothes tab.
    - **Rules:** place or weather words, places that don't count, pieces to put on, groups to take off.
    - **Default:** Beach and pool (swimwear) is on; Gym and Rain are off.
    - **When:** after 15 s somewhere a rule fits. They say so if you want, and their own clothes go back on when you leave.
    - **All or nothing:** if a piece can't be found for them, they don't change.
  - **People another mod is handling are left alone:** anyone carrying a mod's state (Hot-CofVIeNet's "topless", a scene) isn't re-dressed.
  - **Not tested in the game yet.**

## 2.1.73

- **Fixed: tone words spoken at the start of lines** ("Amused", "Flirty", "Surprised"). In Game Master scenes the AI sometimes put the tone word in front of the line with only a space after it, or alone on a line, and the old check only caught "Amused:" or "Amused -". Now these are caught too: a tone word alone ("Amused" is no longer spoken as a line), a tone word before a quote (`Amused "Ay...`), and a tone word before a new sentence (`Amused Yeah, well...`). "Happy birthday" and "Bored out of my mind" stay as they are. The tone still sets how the line is said.
- **Why Inworld kept its designed voices:**
  - **Voice limit:** your Inworld plan's custom voice limit was full (100 voices; your log at 22:05:51 shows "exceeded your plan's maximum number of custom voices"), so no voice-bank clone could be made.
  - **Two lines needed:** someone's voice bank was only learned after two of their lines agreed. Most people were heard once, so only Efrain and Zulema had one.
- **Free voice slots…** (Game voice banks, with Inworld or ElevenLabs): deletes as many of ViceNet's own older designed and street-sample voices from your account as you choose, oldest first. It never deletes voice-bank clones, voices you imported, or voices you set for someone. It asks first; it can't be undone.
- **New option, off by default:** "At the limit, delete ViceNet's oldest own voice to make room for each voice-bank clone".
- **One line learns a voice bank:** one line clearly tied to that person alone is now enough. Later lines can still change it by majority. "Lines needed to learn someone's voice bank" (1-3) is in the same section.

## 2.1.72

- **Game voice banks for every voice engine.** The recordings (npc_refs.rar) now have their own section in the voice settings, shown whatever engine you use.
  - **Download and install:** downloads the archive from the Google Drive link, and only from there. Other web addresses are refused.
  - **Choose the file…:** picks npc_refs.rar (or a .zip) you downloaded in your browser.
  - **Delete the recordings:** removes them from your PC and forgets the clones made from them, so people go back to their other voices. They aren't downloaded again by themselves until you install them again.
  - **Also in the section:** learning voice banks, downloading them by themselves when missing, and a different folder.
  - **Automatic download:** also happens for Inworld and ElevenLabs now (with "Game voice banks first" or cloning on), not just Qwen3-TTS and Pocket-TTS.
- **README:** a "Game voice banks" section with the Google Drive link and where to put the file.

## 2.1.71

(2.1.70 was built elsewhere; this version follows 2.1.69.)

- **Lip sync through the game's FaceEngine** (issue #38's findings, after VISF's method; reimplemented, no code copied).
  - **Why the old method failed:** writing the jaw bone barely moved GTA VI mouths, because the game poses the skeleton again after animation.
  - **How it works now:** ViceNet.asi hooks crExpressions::ProcessAll (through VISE's hook API, ABI 1.6). Right before the game evaluates a speaking person's face, it writes their face controls into the animation frame, so the game itself moves the jaw, lips, teeth and tongue.
  - **Jaw:** follows the line's loudness.
  - **Lips:** take a shape per 40 ms: shut on M, B and P, lower lip to the teeth on F and V, rounded on O, puckered on W and U, pushed on CH and SH, wide on EE. With Inworld (Visemes from TTS on), the shapes are Inworld's own per-word visemes. Other engines get shapes guessed from the text's spelling, spread over where the voice is heard.
  - **Mood face:** the line's tone sets eyelids, squint, brows, cheeks and nose. It's blended with max/min so the game's own blinks keep going.
  - **Lip sync delay** (default 95 ms): the mouth waits this long when VISE plays the line, because VISE starts the audio about 80-110 ms after it's asked to. This is a fixed setting; issue #38 measured the delay live from the loopback recording, and ViceNet doesn't.
  - **Lip sync strength** (default 100%).
  - **Fallbacks:** people whose animation frame has no FaceEngine jaw control get the older jaw-bone movement. So does everyone, if the hook can't be placed, for example when VISF already hooks the same function. The settings page says which.
  - **On by default:** "Lip sync on the face" is switched on once by this update. Streamed Qwen3-TTS lines still get no lip sync.
- **Game voice banks first (Inworld, ElevenLabs), on by default.**
  - **What it does:** someone whose game voice bank has been learned, with the recording installed, now speaks with a clone of that recording. It comes before a designed voice, a matched library voice and the voice they were first heard in, and it's cloned even when "use each NPC's reference voice" is off.
  - **Waiting for the clone:** their first line waits up to 8 s for it. Until it's ready, or if cloning fails, they keep their usual voice.
  - **Where to switch it:** in the voice settings next to cloning, and on the Settings page.

## 2.1.69

- **Fixed: Qwen3-TTS not loading ("property 'upsample' of 'Qwen3TTSTokenizerV2Encoder' object has no setter").** The streaming add-on was to blame.
  - **What broke it:** since version 0.4, faster-qwen3-tts installs transformers 5 and swaps qwen-tts for a fork, qwen-tts-hf. The fork writes over qwen-tts's own files, and Qwen3-TTS can't load after that.
  - **The fix:** ViceNet now installs faster-qwen3-tts 0.3.2. It's the last release built on qwen-tts and transformers 4.57.3 (the version qwen-tts asks for), and it streams the same way.
  - **Broken installs repair themselves:** the next time ViceNet starts, it fixes an install once. It removes qwen-tts-hf, reinstalls qwen-tts, and puts transformers back to 4.57.3. The status line says "Fixing Qwen3-TTS's packages" while this runs; it takes a few minutes. If it fails, press Reinstall under "Manage the Qwen3-TTS install".
- **The Qwen3-TTS status says "the model couldn't load" when it failed,** instead of "loading the model" forever.

## 2.1.68

- **Fixed: the Qwen3-TTS box stuck on "checking…".** This was a mistake in 2.1.67: the line that loads its status was accidentally commented out.
- **Fixed: Pocket-TTS setup failing with "'tokenizers.Tokenizer' object has no attribute 'get_vocab_size'".** tokenizers 1.0, just released, removed that call, and Pocket-TTS still uses it. Every Pocket-TTS and Qwen3-TTS install and update now keeps tokenizers below 1.0. Press "Try the setup again" to repair an install that failed.
- **Managing the Qwen3-TTS and Pocket-TTS installs:** the voice settings have a new "Manage the … install" section. It shows how much disk space each part takes.
  - **Uninstall:** you can keep the downloaded models or delete them too. An uninstalled Pocket-TTS doesn't set itself up again until you press Set up.
  - **Reinstall:** the packages are installed fresh. The models and the download cache are kept, so no re-download.
  - **Update the packages.**
  - **Qwen3-TTS models:** switch between Light (0.6B) and Full (1.7B), download either one ahead of time, or delete one.
  - **Qwen3-TTS streaming add-on:** add it, remove it, or try again after it failed.
  - **Pocket-TTS models:** delete the downloaded models.
- **Long pages are in tabs:**
  - **Which pages:** a page taller than the window shows one section at a time, with a tab for each. This applies to LLM Roles & Providers (LLM roles, the recommended models, Speech-to-text, Text-to-speech, All providers), API Keys, Dashboard, Actions, Triggers and ViceNet API.
  - **Remembered tab:** each page remembers the tab you were on.
  - **Pages that already had tabs keep theirs:** Settings, Voices and the NPC pages.

## 2.1.67

- **One notification per text.** 2.1.65 added a second one, a hint saying where to read it. That hint is gone. The text's own notice now says it: "<name> (ViceNet app)".
- **The voice bank recordings install themselves.**
  - **Automatic:** with Qwen3-TTS or Pocket-TTS as the voice engine and none installed yet, ViceNet downloads npc_refs.rar (about 200 MB) from the author's Google Drive link about 45 s after it starts, and unpacks it into `ViceNet\voices\bank\refs`. If that fails, it doesn't keep trying by itself; the dashboard button tries again. You can turn it off.
  - **Download and install** on the dashboard does the same thing on demand.
  - **Choose the file…** lets you pick npc_refs.rar (or a .zip) you downloaded in your browser, and installs it from there.
  - **By hand:** step-by-step instructions are on the dashboard: where to put the .rar, or where to unpack the .wav files (don't rename them).
  - **If something goes wrong:** if Google Drive sends a web page instead of the file (not shared publicly, or its download limit is reached), the dashboard says so and tells you to download it in the browser. A .rar is unpacked with Windows' own tar (Windows 11). If that can't, re-zip it or unpack it there yourself.
- **The folder field no longer resets while you type in it.** The box was redrawn every couple of seconds. The folder setting moved under "A different folder", with its own Save button.

## 2.1.66

- **Install voice banks** (dashboard, Qwen3-TTS box, "Game voice banks"): give the path of `npc_refs.zip` / `npc_refs.rar` on your PC, or a download link, and press the button. ViceNet downloads the archive if you gave a link, unpacks it into `ViceNet\voices\bank\refs`, and says how many of the 704 recordings it found. A `.zip` is unpacked by ViceNet itself; a `.rar` needs Windows' own tar (Windows 11).
- ViceNet doesn't ship or host the recordings.

## 2.1.65

**Game voice banks: which of the game's own voices each person speaks with.**

- **How it works.** VISE's notes for 1.0.2.1 show that the game's speech line function (RVA `0x02A91C10`) gets a speaker id whose low 32 bits are the voice hash: the joaat of the voice bank's file name.
  - ViceNet.asi hooks that function through VISE's hook API (ABI 1.6, the "hooks" capability). The hook only copies the two arguments into a ring buffer and jumps on to the game's own code, with every register as it was.
  - Each call is then paired with a person whose line started at the same moment, and only when it can't be anyone else: exactly one line start within 0.4 s of exactly one call. The player never counts.
  - The old ambient-voice native isn't used. It returns a pointer on this build and caused crashes.
- **Matching.** Each pairing is a vote. A voice becomes someone's once it has been heard from them twice and has at least two thirds of their votes. Every pairing is logged (`[voicebank]`: who, the voice, its bank, how many times, the line key and the speaker id's high bits), as are lines that couldn't be tied to one person, so you can check it stays consistent and nobody gets swapped.
- **Reference recordings.** The lookup table from the reference archive (704 banks) is built in: voice hash → bank, role, sex and age, and the WAV's name in the archive.
  - Put `npc_refs.rar` (or its WAVs) in `ViceNet\voices\bank`, or set another folder on the dashboard (Qwen3-TTS box, "Game voice banks"). A `.rar` there is unpacked once with Windows' own tar (Windows 11 reads RAR); if that can't, extract it there yourself.
  - The WAVs aren't shipped with ViceNet.
  - Once someone's bank is known and its WAV is there, it's the reference that Qwen3-TTS and Pocket-TTS clone for them, ahead of any recording ViceNet harvested.
- **Settings:** on by default ("Learn game voice banks"). If VISE is older than ABI 1.6 or won't place the hook, the reason is shown and logged, and nothing else changes.

**Qwen3-TTS: streaming, with Pocket-TTS as the fallback.**

- **Streaming:** a line starts playing once its first piece is made (about 0.7 s of audio), instead of when the whole line is done.
  - It uses faster-qwen3-tts (MIT), which ViceNet adds to the Qwen3-TTS install by itself once and then restarts the server. The result is in `qwen3tts\stream.log`.
  - Without it, lines are made whole, as before.
  - Streamed lines skip the game-voice treatment, the jaw envelope and VISE's spatial audio, because those need the whole line. They're positioned by ViceNet.exe's own playback.
- **Pocket-TTS fallback:** when Qwen3-TTS can't speak a line (still loading, out of video memory, an error), Pocket-TTS speaks it on the CPU, cloned from the same recording when it can. Someone with no reference yet gets Pocket-TTS's voice for them instead of a Windows voice. Pocket-TTS is set up and started alongside Qwen3-TTS while this is on (default on).
- **Not measured in the game.** The README's benchmark (first audio after about 0.15 s on an RTX 4090) was taken with the game closed.

**IntelEngine.**

- **Crews carpool.** A nemesis who comes by car brings their crew in cars, four to a car, in as many cars as it takes (up to three), driven up from out of sight behind you. They pile out and go for you when they get there. The off-duty police hit also fills more than one car now; before, anyone past the fourth was dropped.
- **A crew on foot no longer stands in a row saying nothing.**
  - They turn up spread around the leader and draw on you while the leader has their say.
  - One or two of them speak up too.
  - They open fire when the leader does, or after 20 s.

**Phone.** The F2 key is gone. Your texts are in the ViceNet app on the game's phone (or F3 → Phone).

- The first time each session you take out the phone, the hint box says where your messages are and how many are unread.
- When a text arrives, a hint (at most every 5 minutes) says who it's from and to open the ViceNet app.
- Dashboard, README and INSTALL updated. A saved phone key is cleared.

## 2.1.64

**Employees.**

- **They remember they work for you, in every prompt.** Their job is now its own section of the bio, never rotated out: role, terms, hours, workplace, manager, coworkers, and what they did before. It's headed as true now, so they never act as if they're waiting to be hired (Vy Wu's "you hire me, or you just like the view?").
  - The same goes into the profile used for writing their memories.
  - Anything going on at their workplace right now is in it too.
- **What they bring in starts at 1.2 times their pay** (was twice, at least $150). Partners stay at $400. +25% per training level, and it varies day to day.
- **Preset role "Guard":** "Keeps the place safe: watches the door, checks who comes and goes, steps in when there's trouble and protects the staff, the takings and the boss". It's on the Role field's list from the start.
  - A Guard hired without a gun of their own gets the game's police-officer loadout. It's the only loadout known to work on this build, the same one the companion menu's Give Gun uses.
  - Someone who already has a gun keeps theirs.

**IntelEngine: someone turns up at your business.** Reworked.

- **One a day, at one place.** The chance is now for ALL your places together. Never two in a game day, even at different places, and never a second while one is going on. The day's roll is saved, so restarting ViceNet doesn't roll again. "Start a story" won't start one while another is going on, and says so.
- **8 to 11 minutes to get there,** a random length each time. Inside that window, getting within 200 m brings them in at a random stage that fits who they are:
  - just pulled up
  - standing around waiting
  - already arguing with one of your people (the two of them trade lines)
  - in a fist fight with your people
  - in a shootout (a racket or a rival crew)

  Your people fight back.
- **It plays out and ends.** It ends when:
  - they're all down;
  - it's talked out: at least 3 minutes, then a minute with nothing said between you and them. They go back to their car and drive off.
  - you've been gone (over 300 m) for a minute;
  - 10 minutes have passed.

  A notice says how it ended. The pin goes, and your people there remember it.
- **If you don't make it,** the pin goes and a notice says how it ended without you. The ending is written by the AI to fit who came and who works there. It also says what it cost, out of the manager's holdings and capped by what kind of visit it was:
  - a racket: up to 35% of what the manager holds
  - a rival crew: up to 25%
  - the police: up to 15%
  - unhappy customers: up to 10%
  - inspectors and insurance: up to 8%
  - anything else: nothing
- **Your people there know** it's happening while it happens (it's in their bio), and remember it after.
- **Cars.**
  - The police come in a patrol car: the game's police build on a road car, the same one police officers drive.
  - Everyone else gets a car that fits them, picked at random from that kind each time: a luxury car or SUV for business people, a lowrider or muscle car for a crew, a truck or van for a delivery. Before, it was always the same car.
  - It's parked at the kerb on the side nearer the place, facing along the road, not in the middle of the road.

**Phone (PR #55, by shyncf-source, merged in).** ViceNet opened from its icon on the game phone is drawn on the phone's own display (the new `scripts\lib\vicenet_phone_screen.luau`, installed and removed by install.bat / uninstall.bat). Without that module, ViceNet keeps its panel over the phone.

**Visits.**

- **A short visit doesn't end before you've talked to them.** Vy Wu's first real line was her goodbye: after her opener she chose "EndVisit" without you having said a word. Now:
  - EndVisit only becomes possible once you've spoken to them.
  - If you don't, they stay around up to 3 minutes before going.
  - Once you have, they go when it's been quiet for 35 seconds, or after 6 minutes at most.
- **Stuck walking up** (into a pole, a wall): no closer for 8 seconds within 60 m, they step to the side and carry on. Stuck 12 seconds within 35 m, they say their first line from there.

## 2.1.63

- **The IntelEngine page broke with "Cannot read properties of null (reading 'length')".** When the Director's log is still empty, as it is at the start of a session, the server sent `null` instead of an empty list, and the page fell over on it. Fixed on both sides: the server sends an empty list, and the page copes with either.
- **What an employee makes can't be set by hand any more.**
  - The "Makes ($ a day)" field is gone from the hiring and job-change forms.
  - The box is gone from the dashboard, and the server no longer accepts it.
  - It's always worked out from their terms and pay: twice the pay (at least $150), or $400 a day for a partner, plus 25% per training level. It still varies from day to day.
  - Any figure set by hand before is ignored.

## 2.1.62

**IntelEngine: someone turns up at your business.**

- **"Start a story" always failed. Fixed.** The list of people it could spawn read only your persistent characters, then skipped every one of them. So it never had anyone to use, and you got "no business story fits right now".
  - It now uses everyone ViceNet has met (cops for the police), then the people the game has around you.
  - It never spawns a copy of someone with a name.
- **"Start a story" works wherever you are.** It picks your nearest workplace.
  - Within 200 m, they're brought in at once.
  - Further away, you get the notice and the map pin now, and they're brought in when you get there.
- **The daily visits came too late in the day.** They were planned for "some time before 22:00", but a game day passes in under an hour of play, so the time often hadn't come yet when you stopped.
  - They're now planned for 1 to 4 game hours after the day's roll, between 7:00 and 23:00. If that's too late tonight, tomorrow morning.
  - Each roll is written to the log, hit or miss, so you can check it.
- **The plan is written by the default model,** not the decisions one (on your setup that's a classifier that answered "choice: none" or 404). If the AI doesn't answer, a stock plan for the place is used instead of nothing happening.

**Employees.**

- **They know they work for you in every prompt.** The job was only in the face-to-face conversation prompt. Texts, reactions, visits, combat lines and memories still had their old job ("sugar baby"), so Tamika came over not knowing she worked for you.
  - The Occupation in their bio is now their job for you, at the workplace, with what they did before. That bio goes into all of them.
- **On their hours, their workplace comes first.**
  - Their usual day, leaving by car after you let them go, and other trips no longer take them away from it.
  - At work, they stay. Elsewhere, they head to work instead.
  - Off duty, they head home on foot, or by car when home is far.
  - This was the walking between their car and their spot.
- **At work they settle in.**
  - They use the game's own activity spots around the workplace: a bench, a wall to lean on, a smoke.
  - In between, a stretch on the phone and a short walk.
  - Someone in one is left alone, and so is someone you're standing next to (talking). Before, they were re-tasked to wander every minute.

## 2.1.61

**Employees.**

- **The hiring and job forms change with the terms.**
  - Partnership: no Pay field. "Worker's cut (%)" shows instead: the share of what they make that the worker keeps, up to 100.
  - Sworn: no "Makes" and no cut, because they don't bring money in. They keep their daily pay.
  - Employed: pay and "Makes".
  - The job-change form has the pay field too. GiveRaise for a partner is a bigger cut.
- **"Makes" can be set on the dashboard:** a box per employee on the Employees tab. Leave it blank to work it out from the pay.
- **Daily takings vary.** Each person brings in 60–140% of their average each day.
- **Bad days come out of the manager's holdings,** sized by how bad it was:
  - minor setback: 3–10%
  - bad day: 10–25%
  - serious trouble: 25–45%
  - disaster: 45–75%

  The reason and the severity are written to fit the place and the people. The notice says what's left with the manager.
- **Employees stay in the world.**
  - They're never let go to make room for other people. ViceNet renews its hold on them every minute.
  - Clearing NPC records on the NPCs page skips them.
  - If the game removes one, they're made again where they should be: at work on their hours, at home off them. This happens once you're within 200 m, so the spot is loaded.
- **Directions button** per employee on the dashboard: their location goes on your map with the GPS route to them.
- **Every employee knows** their manager and who they work with (names and roles).
- **SeverActions page:** tabs at the top. Settings & actions, Employees, Locations & ledger, Work log, Roles.
- **Phone:** in the Messages list and at the top of a chat, an employee's role is shown in bold next to their name and relationship, with a green **M** for a manager.
- **HireNPC triggers.**
  - When you offer someone a job ("come work for me", "I want to hire you", "I've got a job for you", "join my crew"...), the hiring form opens on their reply, even if they answer with questions. Their questions get answered while you fill in the form, and Deny is always there.
  - Once per person every 3 minutes.
  - The action's description now tells the AI to choose it even while it has questions.

**Live location.** Text someone "send me your location" / "drop me a pin" / "where you at?" (ShareLocation). A pin with their name goes on your map with the GPS route to them. It follows them as they move: checked every few seconds, and the route moves when they've gone more than 25 m. It ends when you reach them (20 m), after 15 minutes, or when someone else sends theirs.

**IntelEngine.**

- **Someone turns up at your business every day, not only when you're near.**
  - Each game day, each of your places rolls a chance (40% by default; setting "Chance per place per game day"). If it hits, someone is planned for a time later that day.
  - At that time you get a notice with who, why and where, and a pin on the place.
  - They're brought in once you're within 200 m: car parked nearby, the group walks up and talks first. They wait up to 30 minutes.
  - If you don't come, your manager deals with it. It goes in the work log and your staff remember it.
  - Your companions know while it's waiting.
- **Friendly visits speak on time, like hostile ones.**
  - Their first line is made as they set off, also when IntelEngine sends them to someone else.
  - They get out of the car at 30 m instead of parking at the curb first, and speak within 18 m.
  - Told to get out again every 5 s while still in the car. After two tries they speak from the car, never sitting there silent.
- **Fixed: "Vy Wu".** She was a second copy of one of your employees. Tamika was out on an IntelEngine visit, driving over. The employee code saw she wasn't near her workplace and brought "her" to work: a new body, with her record moved to it. The first body went on with the visit as a stranger the game named Vy: driving up, sitting in the car, saying nothing.
  - Employees on a visit are now left to the visit. They're only brought back when the game really removed them.
  - A visit whose person's record moves to another body now goes on with that body. The old one is taken away if it's out of sight (over 80 m off); otherwise it's left to the game.

## 2.1.60

**Employees.**

- **HireNPC (anyone).** "Come work for me" opens a hiring form in the text box's style. Up and Down move between the fields and the buttons (the one you're on is lit, with a teal bar). Typing fills a text field and Backspace deletes a letter. Left and Right go through a field's choices. Enter moves to the next field, or presses the lit button. Esc is Deny (silent).
  - **Who:** the person you're talking to. Left/Right picks someone else within 15 m; Enter adds or removes them, so you can hire several people at once.
  - **Role:** Left/Right goes through roles you've given before and fills in their description too. **Description.**
  - **Terms:**
    - **Employed:** your daily pay, and they make money.
    - **Partnership:** no daily pay. They take the cut (%) you set from what they make.
    - **Sworn:** your daily pay, and they make nothing (butlers, maids, janitors).
  - **Pay ($ a day), Partner's cut (%), Makes ($ a day):** left blank, it's worked out from the pay (twice the pay, at least $150; $400 for a partner).
  - **Manager of the place?** One manager per place. If none is set, the first person hired there is the manager.
  - **Start time, End time, 24 hours?, Hold weapon.**
  - **Outfit:** None, Role outfit, or "Like <someone nearby>".
  - **Work location:** Here (where you are), the places your staff already work (with how many are there), or a place you type to search for.
  - **The buttons:**
    - **Accept** sets the terms. They get a detailed memory of being hired, including what they did before, and their employment data is filled in (employer, role, terms, pay, workplace, status). Their bio's job becomes the new one.
    - **Deny** gives them a memory that you decided not to hire them after all.
    - **Deny (silent)** closes the form.
  - Hiring someone also gives you their number and makes them a persistent character, if they weren't already.
- **FireNPC, UpdateNPCRole, GiveRaise, TrainEmployee and CollectEarnings** each open their own form with the same controls and buttons.
  - GiveRaise fills in the new pay if you said it out loud, and leaves it blank otherwise.
  - TrainEmployee costs $500 times their level and makes them 25% more productive per level, up to level 5. The money comes from your account.
- **Fired:** they take off the work outfit. Their own outfit goes back on, or a fresh look of their own model if theirs was never recorded. Their bio's job goes back to what they did before, with what they used to do for you noted. A home that came with the job is put back. Their employment data keeps the previous job. They know the job is over and what they do now.
- **Payroll and earnings,** when the game's day changes:
  - **Wages** for employed and sworn staff come out of your money (BuckMe) and go onto each employee's balance in ViceNet, with a notice saying how much was paid. If you can't pay, a notice says so and they remember it.
  - **Earnings:** employed staff and partners make money, which goes to their workplace. Partners get their cut onto their balance. The rest is held by the place's manager. Go to the manager and ask for the takings: a form opens, and Accept puts the money into your bank.
  - **Bad days:** now and then, not every day and not everyone, something at a place costs part of the day's takings. The reason is written to fit the place and the people involved: a short delivery, a shakedown, a fight out front. It goes in their work log, they remember it, and you get a notice.
  - Employees who die come off the payroll.
- **On your side, like companions.**
  - Your shots don't hurt them and theirs don't hurt you (any damage is undone).
  - They join a fight you're in when they're within 60 m.
  - At work they stay around their workplace, wandering within about 15 m of it the way the game's own people do, and they go back to it if they stray. "Hold weapon" keeps their gun out.
  - During their hours, if you're near their workplace and they aren't around, they're brought there. After hours they head home.
  - They can still become companions. When you let them go, they head back to work or home depending on their hours.
  - The game can still let you aim at them. ViceNet has no verified way to stop that, but your shots won't hurt them.
- **SetRoleOutfit and FixRoleOutfit,** by talking or from the dashboard. "Make this the outfit for everyone on the door" makes what that employee is wearing the role's outfit: others in the role, including new hires, put it on, and you get a notice. "Fix your uniform" puts it back on.
  - Limit: GTA VI keeps an outfit per body model, and nothing known moves clothes between different models. A role outfit only goes on employees of the same model as the person who wore it. Everyone else keeps their own, and the notice says how many.
- **What people know.** Employees know their job now (terms, hours, workplace, on duty or not, the takings if they manage the place) and what they used to do. Your companions know who's on your payroll, and where.
- **SeverActions plugin page,** in tabs, each with a search box:
  - **Employees:** terms, pay, level and what they make, hours and on/off duty, workplace, home, where they are now, the manager badge, and their previous job. Buttons for outfits and firing, each with a confirmation.
  - **Locations & ledger:** each place's manager and what they're holding, and the ledger of what was made, bad days, partner cuts and collections.
  - **Work log:** what went wrong at work, and for whom.
  - **Roles:** each role's description and outfit.
- **Paying into your bank** (CollectEarnings) uses the same money items the BuckMe change in #46 takes from. The amount is added to your bank item, then the game's own balance is read back to check it went up by exactly that much. On any other game build, BuckMe stays a ledger.

**Fixes.**

- The mute list (vanilla speech muted only for ViceNet's people) never reached the game: the command carrying it was read as the plain mute command, which also switched pain-sound muting off each time the list was sent. It's read properly now.
- The integration test's "a reply before the number" failure was the test's fake AI not recognising "hows" without the apostrophe the test types, not ViceNet.

**IntelEngine: someone turns up at your business.**

- While you're near a place where your employees work, now and then a group of people turns up there. They're picked to fit what goes on at the place, judging from the roles and descriptions you gave: businessmen to see a legit operation, the police asking questions, a gang after protection money, a rival crew sizing it up, an insurance assessor, an inspector, a big delivery, a customer with a problem.
- Their car is parked on a road nearby, and two to four of them get out and walk up. The leader's first line is written and voiced as soon as they appear, so it's said the moment they're within earshot of who they came for: one of your people there, or you. They come to talk, not to attack.
- You get a notice and a map icon, and your companions know about it.
- IntelEngine settings: "Story: someone turns up at your business" (on), and at most once every 30 minutes per place. It's also under "Start a story".

## 2.1.59

- **The ViceNet phone app no longer makes the phone disappear.** Your settings have "hold a phone" animation on (phone_anim). Opening ViceNet started that animation, and because it's a scenario task, it replaced the game's own phone task: the handset went away the moment you tapped the tile. The VISE log shows it: "phone_open", then "the handset isn't held up". Opened from the game phone's tile, the animation is now never started. While ViceNet's app is on the phone, the phone's own controls are switched off, the same way Hot CofVIe does it for its pages, so Enter, Backspace and the arrows don't also work the home screen underneath.
- **IntelEngine attackers say their piece before they shoot.**
  - Damian Reyes got out of his car and went straight into a fight. The game's own threat reaction pulled him off the aim task before he'd said a word, and your companions joined in at once.
  - While someone is only aiming, they now ignore the game's own reactions. They open fire about 2 to 4 s after their line has actually been said (at most 25 s in), not on a 7 s clock that could run out before the line was even written. If someone gets hurt, it turns into a fight at once, as before.
  - Visitors' first lines are now written as they set off, at any distance, even before they're near you. Ambushers who are close by when their line isn't ready yet wait up to 10 s more for it, instead of asking again and having the fight drop it.
- **Crime Syndicate recruiting works the way the mod does: a scan, then a pick.**
  - If the person is the only one within 12 m, ViceNet scans twice: they're top of the list, so the mod's quick recruit takes them.
  - With other people around, ViceNet does the scan and tells you which row is them in the mod's Scan & Recruit list (by their distance, e.g. "(3m)"). The mod only lets you pick a row in its own menu; it gives other mods no way to choose one.
- **New: SyndicateSendMeHome.** A backup soldier you tell to go home goes on their own. If they're the only backup soldier with you, the send-home key does it. With others, you're told where to send just them in the menu (Crew → Crew Roster → them → Send Home), because the mod's key sends everyone.
- **New: SetHome and SetWork, for companions.** "This is your place now" / "you work here now": where you're standing becomes their home or their workplace, and they remember it.
  - Dashboard: on their page, Set Home here, Set Work here, Reset home and Reset work. Each one asks you to confirm first.
  - The first change keeps what they had, so Reset puts it back.

## 2.1.58

Includes 2.1.49 to 2.1.57, and the BuckMe change merged into main (PR #46, by shyncf-source):

- **BuckMe takes the money for real.** What you send leaves your bank first, then your wallet, and the HUD shows the new totals. Game build 1.0.2.1 only; on any other build BuckMe stays a ledger, as before.
  - Without enough money nothing is sent: you see a notice and the NPC gets nothing.
  - A /buck followed by the NPC's own AcceptBuck is charged once. A /buck typed again is a new payment.
  - The amount can be what you said ("buck her 10000", "$10k", "5 grand") when the AI leaves it out.
- **NPCs can't send more than they have.** With $50 on them, "I sent you $200" sends nothing. This covers BuckPlayer in person and by text, loans and repayments. A failed loan makes no debt and a failed repayment leaves it as it was.
- **An NPC's cash is remembered.** A respawn or a restart no longer fills an empty pocket again.
- **An action written into the spoken line** ("...no story. AcceptBuck PARAMS: {...}") is run, not read out.

And PR #6 (two-person animations, by shyncf-source; written against 2.1.25, merged in here):
- **They ended as they began:** the animation block had the duration and flags at the wrong offsets, so the game read a duration of 0. The layout is corrected.
- **Hug, kiss and handshake are the game's own pairs now.** The catalog's lines were photo poses and a dismissive wave. Those three lines are updated in your list if you haven't changed them. New: kiss on the cheek, passionate kiss, long kiss, supportive hug, fist bump.
- **The two stand where the clip has them,** read from the animation files, so the lips and hands meet.
- **The long kiss goes on until you move** (W/A/S/D or the left stick).
- **Faces kiss too:** eyes shut, lips puckered; in a deep kiss the lips open and close.
- **The AI sees the list of animations.** It never reached the prompt, so it nearly always picked "kiss".
- **An animation that didn't play isn't noted as done,** and the first minute after loading no longer drops them silently.
- **Adults only, checked on both people right before it plays.** If it can't be shown, it doesn't play. The adult/child model tables come from Modmee (KLVS and Z-ROX, GPL-3.0-or-later, credited in licenses/Modmee-LICENSE.txt and plugin/third_party/modmee).

New in 2.1.58:
- **Only companions (and cops) know your wanted level.** The stars were in what every NPC is told about you, so strangers on the street knew you were wanted. Now only your companions get it, and police officers. Strangers also no longer get the "police are after the player" / "lost the cops" news.
- **Your companions aren't automatically friends with each other.** Two companions walking behind you side by side counted as "together", as if they'd come out together ("a partner, family or friend"), and as close. So they called each other friends right after meeting. Now they're each other's crewmates, and how well they know each other comes from their own relationship, built by actually talking ("you've only just met, through Jason: not friends").
- **No more companions put in mid-air after a ladder.**
  - Following you up a ladder, a companion was put on the last spot of your path dropped while you climbed: beside the ladder, in the air. Now they're put where you stepped off it, where there's ground. While you're still on the ladder, they wait at the bottom.
  - Brought up to your floor (a roof), they go to a spot of that floor you actually walked on, never 2 m behind you over the edge. If there isn't one yet, they go a step ahead of you.
  - Spots dropped on a ladder are never used to place anyone.
- **Bios rotate.** A dialogue line gets the core of the bio (summary, job, personality, how they talk, traits) plus 3 of the other parts (car, background, looks, skills, relationships, aspirations, home, birthday, quirks), a different 3 each line. A part the line is about is always included. Setting: "Bio parts per line" (World events; 0 = the whole bio, as before).
- **Crime Syndicate plugin:**
  - Its badge on the Plugin Hub says if the mod is connected, installed but not running, or not installed. It checks the game's mods folder for the mod too (the game's folder is remembered between runs), not only whether the mod is running right now.
  - Soldiers know the roster: who's free, away on a job or locked up (and the bail), the fallen, and morale.
  - Your companions know you run a crew, can call in backup and send it home, and can be recruited.
  - The crew's news is typed (event "syndicate", field "kind": recruit, arrest, released, job_back, loss, morale, rep, ops_log) for triggers. New trigger: companions take a loss hard.
  - A soldier with you, or a companion, says something about the big news.
  - What's not possible: the mod has no way for another mod to ask it for anything except its three keys (recruit, backup, send home). Jobs, payday, bail, the garage, investments and managers stay in its own menu and phone. Recruiting takes the mod's own best prospect within 12 m of you, so ViceNet checks afterwards who actually joined and says so.

## 2.1.57

- People know whether they're under cover or out in the open. ViceNet.asi checks straight up from each person's head (30 m against buildings, objects and foliage): you, and everyone within 30 m of you, each re-checked every 3 s, one check at a time. It goes into their sense of themselves, and into everyone's view of you:
  - "under cover: in the shade, out of the sun" on a clear day; "sheltered from the rain, staying dry" when it's raining;
  - "out in the open: standing in the direct sun"; "getting rained on".
  - Indoors and in vehicles are left as they were.
  - A tree only counts if the game gives its canopy collision. The check is about what's directly overhead, not which way the sun's shadow falls.

## 2.1.56

Phone actions, from your 17:45 session with Daniela:
- **"20 min" now counts as a time.** Her meet-up was held as "no time agreed yet" even though she texted "20 min" and the action said "in 20 minutes": the time check didn't understand "minutes", "20 min" or "see you in 20". Fixed. A meet-up held for want of a time is also kept, and goes through as soon as a later text settles the time, instead of being forgotten.
- **Only real places.** The Game Master made up the invite: "Green Gento in Morningwood". Neither exists in Vice City, so her meet-up and the GPS directions had nowhere to point, and nothing happened.
  - Texts (the Game Master's and their replies) now get a list of real places near you to meet at: food, drink, fun, landmarks, shops.
  - A Game Master invite to a place the game doesn't know is asked for again, then dropped.
  - A MeetPlayer to a made-up place is held, with the reason in the log.
- **GiveDirections works on foot too** ("put it on my GPS"), and says in the log why when it can't: an unknown place, or the marker couldn't be set. Before, it failed silently.
- **No more silently dropped actions.** A text action from someone close by that wasn't one they could do in person was thrown away silently. It now goes through as a phone action, or the log says why not. A MeetPlayer at your spot while they're already on their way to you keeps the visit going, and says so.

## 2.1.55

- **A lone companion talks much less.** In your last session Rachel spoke 9 times in 2 minutes of driving. There were two causes:
  - Losing the cops set off three separate reactions from her within 5 s: the built-in one, the relief trigger, and another. Each was its own AI call. Now a companion who spoke in the last 15 s gets no unprompted line: no reaction, no trigger meant for whoever's around, no check-in.
  - The Game Master's companion check-in picked her every 15 s (your gm_followers_s), because while you drive there's always "something going on": horns, places you pass, the GPS. Now a check-in skips a companion until 60 s after their last line, or 90 s when they're your only companion. Your check-in setting is unchanged: it still checks every 15 s, it just won't pick someone who has talked recently.
  - Answers to you, and anything urgent (a gun on them, a fight, a visit), are never held back.
- **No harping on the same ache.** Her shoulder came up in 5 of 8 lines. Once someone has mentioned an ache twice in their last 8 lines (in words, or acting it out like "*rolls her shoulder*"), their prompt tells them to drop it. They don't bring it up again unless someone asks how they are or they get hurt again.

## 2.1.54

- No more lines that only back up what someone else just said, like "She's right. Rockridge is a bad place", "Exactly", "Facts" or "What he said". If a line opens by agreeing with another person's line from the last 30 s, and that line wasn't said to them, it isn't said at all. Answering a question someone put to you ("Yeah, I'm in") and agreeing with you are left alone. The prompt also tells them not to repeat someone else's point in other words: say something of their own, or nothing. (In the session that showed it, two companions reacted to two events from the same drive, the district and the county line, and the second one echoed the first.)

## 2.1.53

- Phone: the ViceNet app is drawn on the phone's screen again instead of ViceNet.exe's panel beside it. 2.1.52 waited for a drawn frame before telling ViceNet.exe the phone was ready, but ViceNet.exe only sends what to draw once it's ready, so nothing was ever drawn. Now the app counts as ready as soon as the phone is open, and only falls back to the side panel if a frame really fails to draw (the VISE log says why). Accent line under the app's title bar.
- Companions no longer teleport when they get out of a car. The "stuck for 20 s" catch-up counted the time they sat in the car, and moved them onto the road you'd driven the moment they got out. Time in a car no longer counts, and the catch-up waits at least 15 s after they get out.
- People carry on with what they were doing after a conversation. The conversation ends after 10 s without a line (it was 20; changed only if you had the old default). A walker walks on. Someone StandUp took off a bench or out of a scenario goes back to the nearest one within 8 m, or walks on if there isn't one. Before, they stood where they'd talked. Someone a "face" had already stopped before the conversation started also counts as a walker now.
- Several people answering you:
  - Who answers is decided by name first. A line with no names that's said to several people ("you two", "guys") now goes only to people already in it with you: your companions, the first one's company, and anyone who's talked with you in the last 3 minutes. Before, it went to anyone near you.
  - They answer one after another. Each waits for the answers before theirs, hears exactly what was said, and either adds something of their own (reacting to it, building on it, disagreeing) or stays quiet. A line too close to one just given ("I'm good, man" twice) isn't said. The same goes for the second companion answering a line to My Group.
- Visits (friendly, hostile, ambush, off-duty cops, hitman): the visitor's first line, and its voice, are made while they're on their way (from 300 m, or when the attack is set up). It's said the moment they're within earshot. A friend on foot now speaks at 15 m instead of 4 to 8 m. If the line isn't ready in time, it's made then, as before.

## 2.1.52

- **Phone apps open again.** In 2.1.51, ViceNet's script read the game (which view you're in, whether the handset is up) from its drawing callback. With that, no app on the phone opened: the game's own, Hot CofVIe's, PandaMart's and ViceNet's.
  - The game is now read only from the script tick, every 0.5 s while the phone is open. The drawing only uses what the tick read.
  - ViceNet.exe is told its app is on the phone only when the script really drew it in the last 1.5 s. Otherwise ViceNet.exe draws its own panel.
  - Before, an app that was open but not drawn could hold the phone's keys (Up, Down, Enter) with nothing on screen.

## 2.1.51

- **ViceNet's phone app is drawn on the phone.**
  - It was drawn in VISE's default phone rectangle (0.775, 0.445 of the window), which is beside the handset, not on it.
  - Now it's drawn on the phone's glass, from where the glass sits at 16:9. There are separate places for on foot and at a car's wheel, and for Jason and Lucia (they hold it differently). Other window shapes are scaled about the middle.
  - It shows only while the handset is really held up (the game's phone state 9). The phone's home object also exists when the phone isn't up.
  - You can set each place by hand in Settings, Notices & phone ("x y w h", 0..1 of the window). There's a separate one for the first-person camera.
  - The tile's icon is now drawn at 64 x 64. A script callback only gets 20,000 loop steps.
- **Provoke someone and they answer it.**
  - Threaten or insult someone who isn't with you ("fuck you", "I'll kill you", "bitch"...), and they don't let it slide.
  - Depending on the odds (you have a gun out and they don't, you've got people with you, they're armed), they go for you (AttackPlayer, or AimAt with a gun), or they back off with a threat of their own ("fuck you too", "I'll get you one day").
  - Either way it counts toward a grudge. A threat back counts more. Enough of it makes them a nemesis who comes back (IntelEngine). They remember it.
  - Police and your companions aren't affected.
- **People who aren't with you only know what they can see.**
  - Their nearby people are only those they can see: within 8 m, or within 45 m in the same place (both outside, or the same interior) and not behind them. Their cars around are only the ones they can see.
  - The people they're with are always known.
  - Companions still know everything around you.
- **Nobody hears a crash from deep inside a building.**
  - A big event (importance 4+, a crash) used to be known to everyone. Now someone indoors doesn't get it, and neither does anyone more than 120 m away.
  - Gunfire and explosions still carry up to 250 m, through walls too.
  - People in a different place from where it happened (inside while it's out on the street) only count as witnesses from within 8 m.
  - Nobody indoors reacts to a crash they "saw".
- **Teleported companions stay with you.** A companion moved by ViceNet (Teleport All, a warp to you) drops what pinned them to where they were: their fight area (the defensive circle around where you were) and their old target. They used to run back there.
- **No more imaginary dogs.**
  - Any animal within 2.6 m (a bird, a rat, an unknown model) made people "walking a dog on a leash".
  - Now it takes a pet the game's model says is one (a dog or a cat), moving along with them (both walking, or both standing).
- **Crew count.** The IntelEngine page said "crew of 1" for two people (the one who came and 1 more). It now says "2 people (them and 1 more)".
- **Names on the dashboard.**
  - "Make new names now" asks the character model for a batch at once.
  - A box takes typed names ("Maria Lopez, Tony, Reyes"): the first word is a first name, a second word a last name.
  - Both are in Settings, Persistent NPCs.
- **VISE DevBridge (VISE 0.8.0's local debug API).**
  - When it's switched on in vise.ini ([dev_bridge] enabled = true), ViceNet checks its own work in the game: a picture a moment after an AimAt starts (up to 6 a session), and one when its phone app is first shown. They're saved next to the session's logs.
  - The session log says whether it's there.
  - The settings (on, address, token) are in Settings.

## 2.1.50

- **AimAt (new action).** Someone pulls their gun and holds it on a person without firing, to threaten them or to defend themselves or someone else. Companions and NPCs can both use it; a companion never aims at you or another companion.
  - Nobody opens fire just because someone's aiming.
  - When someone aims at you or a companion, up to two of your companions may draw on the aimer in return, each with a short line ("drop it").
  - Someone else who's aimed at and carries a gun may draw back.
  - If the person aimed at gets shot or hit by the aimer, they go after the aimer at once, and the aimer fights.
  - If the aimer gets hurt by the person they're aiming at, they fight back.
  - How it works: it uses the game's go-to-coord-while-aiming-at-entity task (in this build's script command table), standing in place, with the shoot rate at 0 while they only aim. The task's arguments come from how the game's own scripts call it, not from a log yet. If someone fires while only aiming, the log says so and their aim is dropped.
- **Hostile visits and ambushes aim first.** A hostile visitor, gang ambushers, off-duty cops and a hitman now hold their guns on the target and say one or two lines first: who they are and exactly why they're here (the actual thing). Then they open fire about 7 s later, or at once if they get hurt. Someone more than 35 m away, or without a gun, attacks as before.
- **Visitors say why they came first.**
  - Jessica's "You ain't dead yet" was a passing remark on her way over. Her arrival line, with the reason (the gunshots you both saw), came later, and by then you had a gun on her.
  - Someone on a visit to you now says nothing to you until their arrival line, unless you talk to them.
  - The arrival line has to name the actual thing that brought them.
- **No more visitors set down in front of your car.** While you drive (3 m/s+), nobody and no car is placed within 300 m ahead of you (75 degrees either side of where the vehicle is heading).
  - This covers road spots, cars taken over from traffic, driven-road spots and crew cars.
  - "Behind you" is now behind the vehicle, not wherever the camera points.
- **Speaking to several people at once.**
  - "Hi Johnathan and Frederick": everyone the line names answers, one after the other.
  - "You two", "guys", "everyone": the decisions model picks who else it's for (one person, or everyone nearby).
  - Up to 4 more people besides the first.
- **HijackCarForPlayer works with any car near them.** It used to need you to be looking at the car, so it hardly ever fired.
  - "Cars around" now lists up to 10 cars within 60 m, nearest first, with where each is from you and which one you're looking at.
  - The action picks one of them.
  - When the companion can't tell which car you mean, they ask, naming the nearest few.
- **A gun is news once.** The first time you draw a gun, people react. After that, companions know you carry one and don't comment on you drawing it or putting it away (unless you point it at them or use it).
- **A glass isn't a gun, and a throw isn't a shot.**
  - Food and drink in your hand (the game's food and drink items) is "holding a drink", not a weapon.
  - Only a real gun firing counts as gunshots. Throwing something is "the player threw something".
- **Your trunk.** When you're on foot by the car you were last in and its trunk opens, people know you're getting something out of it or putting something in.
  - How it works: it reads the game's "door fully open" for door 5, the boot's index in the game's scripts as in V. It's unconfirmed for VI until a log shows it.
- **Whose car is really here.**
  - Companions and NPCs know whether their own car is actually nearby (spawned, how far) or not anywhere near.
  - When ViceNet brings their car in next to them, it's understood as delivered by Scooter Bros: they remember it, and it's part of what they know.
- **Many more names, and more as you play.**
  - There are about 50 more first names for each sex in each of the three main backgrounds, 30 more for Caribbean and Asian, and last names by background (about 35 to 70 each; there were 30 for everyone). New people get a last name that fits their background.
  - Every 60 minutes of play (paused time doesn't count), the character model adds 30 new names. They're kept in names_extra.json and used for everyone new.
  - On or off, how often and how many are in Settings, Persistent NPCs.
- **People who come after you know they started it.**
  - Dwayne Rivera came on a payback visit. His fight began as "you got into a fight with Jason" and then "Jason hit you again", so his first line sounded like you'd jumped him.
  - Hostile visitors and their crews, ambushers, off-duty cops and hitmen are now marked as the ones who came after you, with the reason. Their side of the fight says so: they started it, you're defending yourself, and when you hit them it's you hitting back.
  - Every line of theirs carries it for 30 minutes.
- **Deleted peds are never asked about again.** VISE 0.7.1 found that on 1.0.2.1 a deleted entity's handle still finds the freed entity, and any native called on it reads freed memory (their Clear Area crash).
  - When ViceNet deletes a ped (ChangeOutfit's despawn), it takes it out of every list it keeps.
  - Any later command from ViceNet.exe naming that ped is ignored.
- **ViceNet on the phone's home grid.**
  - There's now a ViceNet tile (its own icon, drawn by the script) on the game phone's app grid, using VISE's phone app tiles, the same way Hot CofVIe adds its tile.
  - Opening it brings up ViceNet's phone (your texts and contacts) inside the game phone.
  - VISE's log says when the tile is asked for. If VISE refuses it, ViceNet tries again every 5 s and logs why.
  - **Not possible yet:** putting ViceNet's texts into the game's own WhatUp app. VISE 0.8.0 lists WhatUp message sending as not supported (it can only read stored messages), so texts stay in ViceNet's phone screen inside the game phone.
- **Not possible: duffel bags.** ViceNet can't see what bags you carry or move them to someone else. No known game call reads or hands over a carried bag in this build.

## 2.1.49

- **Riding with you isn't being hit.**
  - The cause: at 20:04 the game flagged Camila as "hit by a vehicle" while she sat in your car. ViceNet turned that into "Jason hit Camila Tucker with their vehicle", and she said "You hit me. With the car."
  - "Hit by a car" now only counts someone on foot who actually went down or lost health. Passengers never count.
  - Anyone riding while you drive is also told that bumps, jolts and crashes are rough driving: nobody hit them, and a knock taken in the car is nothing to complain about.
- **In a car, much less fight talk, about cars.**
  - The car gets one line every 20 s at most, and each companion speaks at most every 40 s.
  - Enemies are cars ("the police Buffalo on your tail"), never counted one by one or "how many are left".
  - Each line is a driving call, a warning about that car, a taunt, or a word on your driving.
  - Companions are told not to repeat what was just said.
- **Up arrow no longer opens the settings page.** In the text box, Up opened ViceNet's settings page in the game. That's gone. The page is on its own key (Settings, keys) and in the pause menu (ViceNet Settings).
- **Whose car you're in.**
  - Before, a companion whose car you got into was told "the car Jason is in, not yours".
  - When you get into a companion's own car (the one ViceNet spawned for them), they now know it's THEIR car and that you're driving it. Everyone else knows it's that companion's car: not yours, and not stolen.
  - Your own car and stolen cars work as before.
  - Getting into someone's car is a new world event ("Player takes someone's car").
- **No more made-up falls.** "Got knocked to the ground" now needs someone on the ground for 1.5 s or more. A stumble, a shove or a moment's ragdoll doesn't count.
- **Companions know why an IntelEngine attack is happening.** The moment one starts, every companion near you gets a memory of who came after whom and why, taken from the record that started it, in case you didn't hear the attacker's line. This covers:
  - a nemesis or grudge visitor attacking;
  - a gang ambush;
  - off-duty cops;
  - a hitman sent at a companion.

## 2.1.48

- **In a car, companions go for the closest enemy too.** Passengers shooting out of your car now pick their target the same way as on foot: the closest person after you, whoever's shooting at them first, spread over the enemies. They check every 1 s; before, it was every 5 s, and then they were stuck on that target for 6 s. A passenger stays on their target unless another one is 3 m+ better, or theirs is down, gone, fled or 70 m+ away. The driver still only drives.

## 2.1.47

- **Companions talk in a fight.** Their fight lines used to go through the normal dialogue path, which drops every line while a companion is fighting. Your last session logged 158 of them as "no dialogue line". Now each line goes to the combat model, along with what that companion sees right now:
  - how many are after you, and how many of them are cops;
  - where the nearest is from them (in front, behind, left, right) and how far;
  - anyone coming up behind them, behind another companion or behind you;
  - who's hurt, and an enemy running off;
  - who's on your side.

  Each time they say one kind of line:
  - a warning to someone by name;
  - a tactical call (cover, flank, push, fall back, stick together, cover me);
  - a callout of where they are;
  - a taunt at the enemy;
  - checking on whoever's hurt.

  It's still at most two lines per beat and one per companion every 12 s (Combat chatter setting).
- **Companions can't hurt you.**
  - A companion within 3 m of you in a fight can't damage you for that moment. This uses the game's "can't be damaged by this relationship group", only against that companion's group, never the police's, and it's taken off as soon as nobody is that close.
  - Damage from a companion that still gets through (a stray shot) is undone the same frame.
- **After you're wasted or busted:**
  - What happened is noted the moment it happens: a shootout with the police, a fight with a few people, an arrest at N stars.
  - Once you're back on your feet, every companion with you is healed to full health.
  - The first thing one of them says is about it: how you're feeling, the fight you lost or the cops who arrested you, and trying again when it makes sense.
  - They remember it, and for 15 minutes it's part of what they know in every line.
  - The shout at the moment it happened is gone, since nobody heard it mid-fight.

## 2.1.46

- **Companions spread out over the enemies.** Each enemy another companion is already on counts as 6 m farther away, so two companions take two different attackers instead of all shooting the same one. With only one enemy, they all still go for that one.
- **Whoever's shooting at a companion comes first, behind them too.** Targets come from ViceNet's own scan of everyone around (all the way round, not only what the companion is facing). Someone fighting that companion within 20 m now counts as 8 m closer, so a companion turns on the person shooting them in the back.
- **Enemies walking up aren't ignored any more.** Someone armed, in a fight, who hates you (the game's relationship) and is within 25 m of you or the companion now counts as a target. Before, they only counted once the game had them "in combat with you", so they could walk right up.
- **Switching uses the same score.** Every 1 s in a fight (was 1.5 s), a companion switches when another enemy scores 3 m+ better than the one it's on, or when its target no longer counts (down, fled, not after you).
- **ViceNet Settings pause row:** now added on the first tick instead of while the plugin loads, the same way VISE's own Custom Radio Settings row is added.

## 2.1.45

- **Companions switch to the closest enemy.** Before, a companion locked onto its first target and stayed on it, even after that person ran off, while others shot at them from close up. Now:
  - the closest person who's after you wins (who's fighting you or a companion only nudges the choice a few metres);
  - someone fleeing, or 35 m+ from that companion, only counts when nobody closer is after you;
  - every 1.5 s in a fight (was 4 s), a companion moves to someone clearly closer (3 m+), or off a target that's running away.
- **"ViceNet Settings" in the pause menu.** It's a new row next to Settings and Custom Radio Settings, using VISE's own pause menu API (VISE with ABI 1.5 and the pause_menu capability, as your VISE 0.5 log shows). Choosing it opens ViceNet's settings page, the same page ViceNet's own key opens. If your VISE doesn't have that API, the row is left out and the log says so.
- **Handing a companion your gun works when they take it in words.** If you say "take this gun" (or "here, this is your gun", "use this one instead") while holding one, and they take it in their reply without refusing, AcceptItemFromPlayer runs even when the AI skipped the action. Your last session had this: Camila and Elena said they took it four times and nothing moved; only Paola's one try fired the action, and her Duke 556 was confirmed in her inventory.
- **No talking about people behind their back in front of them.** Everyone within earshot (15 m) of a speaker is now listed in:
  - NPC lines;
  - Game Master scenes;
  - Agency's topic picker.

  The rule: never talk about someone within earshot in the third person as if they weren't there; say it to them or talk about something else. Agency conversations between companions are never about you while you're right there.

## 2.1.44

- **Companions are hanging out with you, not your bodyguards.** Everywhere a companion learns what they are, "bodyguard" is now "hanging out with {player}" / "spending time together":
  - their tag and role in their own prompt and in other people's;
  - their phone context;
  - the "follower changed" event ("Yolanda is now hanging out with Jason");
  - the BecomeCompanion action's description, event and memory;
  - StopFollowing ("stop hanging out with the player");
  - the companion package description.

  Fighting at your side is unchanged; "bodyguard" stays only as the name of the companion script in Settings, which the AI never sees.
  - **Older memories:** memories they already wrote with "bodyguard" in them stay as they are.
  - **Your own actions folder:** if you edited BecomeCompanion's text there, your version still wins.

## 2.1.43

- **Companions vs the police: why they stopped, and the fix.** Your 01:09 fight was against a gang, and your companions did well. In the police fight from 01:11 they aimed at cops and didn't shoot: "aiming at Cody (2 m) without firing", again and again. The cops never went for them either.
  - **The cause:** the game's combat AI won't open fire on, or be fired on by, a relationship group it doesn't hate. Your companions' group and the police weren't hostile to each other, so they held their aim.
  - **The fix:** while you're wanted, your companions' group and the police are now hostile to each other, both ways. The relationships as they were (read from a companion and a cop beforehand) are put back as soon as you're no longer wanted.
  - **"is attacking you":** companions did attack whenever that notice came up. It shows when a cop is actually in combat and hostile to you, which made that cop a target they would fire at.
  - **Setting:** this is part of "Your enemies fight your companions too" (Settings, Companions). Off: no change to relationships.

## 2.1.42

- **Several actions per line: checked; it works, and the extras are now real actions.** Your last two sessions ran it 8 times ("the same line also does …" in the log): Simone changed her outfit and took off her sunglasses on one line, and Yolanda approached you and ended the visit on another. 6 of the 8 extras were PerformActivity, though: a small gesture like "tugs at tank top" that the line's *roleplay* already shows. That's why you never noticed. Those are no longer picked as extras, and the extra-actions prompt says so, so what's left are actions you can see happen.

## 2.1.41

- **"Out loud:", "Nervous:" and the like are never said.** The AI sometimes echoed its instructions or named a mood in front of the line ("Out loud: Red lights are just decoration to you, huh."); your last session had 17 of them.
  - A label in front of a line (up to 4 words then ":" or a dash: "Out loud", "Say it", "Nervous", "Quietly"…) is now taken off before the line is shown or spoken.
  - A tone word goes to the voice's tone, as before; anything else of the kind is dropped.
  - This happens when the reply is cleaned, and once more just before anything is said.
- **Companions in police fights: they keep fighting.** Your 23:49–23:53 log shows the game's combat AI pointing companions at you or each other again and again ("turned on you … stopped"). Each stop took them out of the fight for 2 s, and it kept happening, so after a while they mostly stood there.
  - Now a companion it happens to is put straight back onto someone who's really after you.
  - Only when nobody is after you are they stopped, as before.
- **Less chiming in on each other's lines.** "Oh, you're carrying a gun" → "Yeah, he's carrying a gun" is gone.
  - A companion who isn't named now only sometimes gets the chance to reply to someone else's line (1 in 4 for a line to you, 1 in 2 otherwise), and never twice in a row.
  - Whoever does reply has to add something (an answer, a different view, something only they know); agreeing or repeating is never a reason.
  - When the decision can't be made, nobody chimes in (it used to be the closest).
- **Red lights:**
  - at most one every 10 minutes, across all your rides (it was one per ride);
  - only companions actually riding with you comment;
  - the chance is 40% (was 60%), with 15 min between comments (was 2).
- **Reacting to actions:** only actions the Actions AI picks from a line of dialogue, and only the important ones (attacks, fleeing, hands up, calling or calling off the police, following or leaving you, handing you something, driving somewhere, breakups and the like). Those still stop a scene and come first in what that person says next. Other actions (from mods, the dashboard, phone texts, small ones) no longer do.
- **Fight reactions stay as they were in 2.1.40.**
- **RydeMe (and other rides the game runs): companions stay out.** In your last session, the first RydeMe stopped as soon as your companions got in. The game then crashed about 3 s after you got into the second one, while ViceNet was dealing with them. Now a vehicle a game script owns, driven by someone who isn't you or one of your companions, gets no companions: no boarding, no putting them in a seat, no Teleport All into it. ViceNet also doesn't keep teleporting them after the ride. They stay behind, and the usual catch-up applies once you get out.
  - **Not proven:** the crash log has no crash entry, so I can't prove the boarding caused the crash; the timing points to it. If it crashes again, the next start's `ViceHook.log` names the native that was running, so send that.
- **Your enemies fight your companions too, the police included.** 2.1.38's REGISTER_TARGET made no difference you could see: the police and hostile gangs kept going only after you. Now, every 2 s, about half of the people fighting you within 60 m are given your nearest companion (within 40 m of them) to fight. The game's own combat task is used (the one companions get), for 20 s at a time, and anyone already fighting a companion counts towards that half.
  - **One enemy:** they take on a companion who's closer to them than you are.
  - **Setting:** Companions, "Your enemies fight your companions too" (on). Off: they go only after you, as before.
  - **Police radio:** whether the dispatch then describes your companions isn't something this can change. That depends on which relationship group your bodyguards are in: your partner's, once ViceNet has seen them (2.1.39).
- **Strangers don't know names.** Since 2.1.29, a stranger's name was hidden only in the recent events, so names still leaked through the rest of what the AI was given (the fight facts, the notes, who's around, who they're talking to). That's how Daniela knew the cop was "Dwayne". Now a stranger's name becomes their look everywhere in it ("a man in a police uniform"). Words someone said out loud stay as heard, and you learn a name by hearing it.
  - **Your name** was already hidden from people who haven't heard it.
  - **If someone still says your name without having heard it, send me the log:** that would be a different leak.

## 2.1.40

- **In a fight, talk is about the fight.** At 21:02 Yesenia and Daniela were planning drinks at the Lucky Longhorn while people were being shot around them. A fight now counts as on when you're fighting or shooting, a companion is in a fight, or there are gunshots within 80 m, and for 20 s after the last of those.
  - **What people say:** everyone's prompt says a fight is going on, and what they say stays on it or close to it: the shooting, who's hurt, getting out. No small talk or plans for later.
  - **Scenes and check-ins:** the Game Master starts none, and Agency lines nothing up.
  - **Scenes already playing:** a scene stops when a fight starts.
- **Hit by a car: they react to that, now.** At 22:43 Simone was knocked flat by a car mid-conversation, and her next line was the rest of the conversation ("*amused* Rental company gonna charge her…"). Two things were wrong:
  - the scene kept playing its pre-written lines;
  - the game counts a car hit as a fight, which blocked her pain line.

  Now a scene stops the moment one of the two is hit, knocked down, hurt or pulled into a fight. Their pain line always comes, ahead of other chatter, and they only react to the hit.
- **Actions come first.** When someone does an action, a scene they're in stops, and for 25 s their prompt says what they just did. If it matters, that's what they talk about next, not the earlier topic.
- **Companions remember who died.** Each person now keeps a record of the deaths they know about, and every prompt of theirs lists it: "People you know are dead…". Memories alone come and go with what's retrieved. What goes on the record:
  - a death they saw;
  - someone they knew dying;
  - a companion dying while they were out with you, even if they weren't right there.

  A companion who just died is now recognised as one of the crew. Before, they had already stopped following by the time the reaction ran, so it was treated like a stranger's death.
- **Agency, calmer and making sense from where you stand.**
  - **No made-up details:** topics have to come from something real (the conversation, what just happened, the place, their own life). Agency no longer invents details in the scene, like the parked van "with someone inside watching" that a conversation ran on for minutes.
  - **One sentence:** a topic is one short sentence, not a scene description.
  - **No vague forced topics:** "Something about relationship has been on your mind" is gone.
  - **Short talks:** two-person talks Agency lines up are capped at 4 lines (new setting).
  - **New defaults:**
    - each kind of topic is looked for every 12 min (was 8);
    - after a topic is used, that kind rests 25 min (was 15);
    - at least 5 min between cues (was 3);
    - one person at most every 12 min (was 8);
    - forced topics off (was 0.1);
    - at most 2 topics waiting (was 4).

    Settings you left at the old default move to the new one; ones you changed stay.
  - **No more "lenses":** the word is gone. The plugin now explains what it does, and each "lens" is a "kind of topic" ("Topic: a story from their life", "Topic: something they notice"…). "Your own lenses" is now "Extra topics of your own (optional)", with an example. Its status table uses plain words too.
- **Teleport All:** on foot, each companion lands 1 m from you, each in their own spot (behind, behind-left, behind-right, left, right…). In a vehicle with no free seat it's next to the vehicle, as before.

## 2.1.39

- **Companions fight again: 2.1.38's mistake fixed.** Your 20:31 log showed what went wrong. Whenever a companion got more than 10 m from you, 2.1.38 walked them back to you. While walking they were out of the fight, so they never fired. Then they ran off again and got walked back again, every few seconds ("drifted 22 m … 64 m: brought back"). That's gone.
  - **How it works now:** while you're in a fight, each companion gets the game's own defensive area, a circle around you (10 m by default) that moves with you. Their combat AI keeps fighting the whole time and picks its spot and cover inside that circle, so they stay with you and shoot from there.
  - **When it ends:** the area comes off when the fight is over.
  - **Firing:** "aiming but not firing → made to fire" (2.1.38) stays.
  - **Setting:** Companions, "Companions keep to your side in a fight", with the size of the circle. "Brought back to (m)" is gone.
- **Bodyguards are wanted with you again, like your partner.** Since 2.0.5, bodyguards join your story partner's relationship group (Lucia's when you play Jason, and the other way round), so the police treat them like your partner. ViceNet only learned that group when the partner was actually with you. In a session without them, bodyguards were put in your own group, and the police ignore that one.
  - Now ViceNet keeps the partner's group once it has seen it, per character, across sessions. Bodyguards join it from the start, and the ones you have are moved into it as soon as it's learned. The log says when it learns it.
  - **One-time step:** until then it has to be seen once. Have your partner with you once (in your group) after updating.
  - **Your own shots** can't hurt your bodyguards: the damage shield is against your own group now.
  - **Unverified:** whether the police radio then describes your companions, as you remember from an earlier version, I can't check from here. This restores the setup that version had.
- **Plugin Hub: one list, one scrollbar.** The built-in plugins and the API mods are in one list now (API mods are marked, with a Details button). The second scrollbar came from a name clash: the list used a style meant for the prompt editor's side list, which has its own scroll area.

## 2.1.38

- **NPCs thinking you're naked.** The cause was in your logs. During the scene at 07:28, Hot-CofVIeNet marked Jason "naked" and reduced its list of what he wears to the brogues and the pendant. When you got dressed again it never took that back (at 08:07 it still said "now naked"), so NPCs kept seeing a naked man in a suit.
  - **The check:** now, whenever a mod says you're naked, topless or in underwear, ViceNet checks it against a screenshot. This needs "Read the player's outfit" (Vision) on.
  - **If the picture shows you dressed:** NPCs get what the picture shows and the mod's "naked" is set aside, until the mod says something new.
  - **If the picture agrees:** the mod's word stands, and only then do the "out naked in public" reactions fire.
  - **Dressed again:** when you get dressed after a naked moment, an event says so.
  - **What it can't fix:** memories NPCs already wrote about it stay. You can delete them on each NPC's Memories tab.
- **Companions in fights:**
  - **Targets:** only the people after you count, meaning those in combat with you, then whoever is fighting a companion, then the one you're shooting at or who hurt you. An armed person who just dislikes you (a gang member standing around) no longer counts, so bodyguards no longer go after "everyone the game says they hate within 60 m".
  - **Keeping to your side:** like the formation outside a fight. A companion more than 10 m from you for 1.5 s is brought back along the game's own walkable paths (navmesh) to 4 m from you, then fights on from there, so the cover they take is cover near you. Their combat AI is also set to defensive, so it takes and holds cover.
  - **Aiming but not firing** (your rooftop fight with the police): the game's combat AI holds aim when it wants a better spot it can't reach. A companion with a clear line of sight to their target who hasn't fired for 3 s now fires a burst at them, using the same native as the warning shots. They never fire when you or another companion is within 1.5 m of the line of fire.
  - **Settings:** Companions, "Companions keep to your side in a fight", with both distances. The log says each time someone is brought back.
- **Down but conscious: begging.** Someone shot or beaten down who is still awake (the game's writhe state: on the ground, crawling or writhing, or its "dying" state while not limp) now begs for their life. They plead, bargain and apologise, in short, broken, shaky sentences, with no threats or attitude. The knocked-out still only groan.
- **The police fight your companions too** (Settings, Companions; on by default). The game's police only go after you, even when your companions are shooting at them. Now, while you're wanted and a companion is fighting or shooting, the cops within 60 m of them who are after you, or whom that companion is fighting, add the companion to their targets (REGISTER_TARGET: their own task stays). Turn it off to have the police go only after you, as before.
- **The police, for companions:**
  - **Laying low / grey stars:** now goes by whether any cop can actually see you (each cop's line of sight to you, up to 8 cops within 120 m), not just "no cop within 90 m". After 6 s unseen, companions know you're laying low with the stars greyed out. ViceNet can't read the stars' colour itself, so this is how it tells.
  - **Seen:** while a cop can see you, companions know the police are on you.
  - **What the police have seen:** while a cop can see you, ViceNet notes your car (in one) or your clothes (on foot). Companions are told what the cops have on you and whether you've changed it since. The record is kept for the chase and 10 minutes after it.
  - **Limit:** this is ViceNet's own record of what the cops could see. The game's own identifiers can't be read: there's no known native for them.

## 2.1.37

- **Companions and "NPCs nearby" after loading in.** The last session's log showed that the game closed once while PLAYER_PED_ID was running. The crash guard then switched that native off for good, so ViceNet couldn't see the player. That caused "game not running", AI calls on hold, an empty NPCs nearby list, companions that didn't come back, and "Nobody close enough heard you".
  - The natives everything depends on (player ped, coordinates, entity exists, game timer, health, heading, is dead) can no longer be switched off.
  - Any that were switched off before are switched back on when you update.
  - Closing the game normally no longer counts as a crash.
- **Typing in the text box.** While you type, or pick an option under the box, letters type even when one of them is your menu or talk key (for example N). Esc closes the box and Enter sends.
- **Native notices only.** Every ViceNet message is now one of the game's own HUD messages, in three kinds you choose on the dashboard (Notices & phone):
  - **Actions:** the white tip text by default.
  - **With a picture:** the card with the NPC's picture by default.
  - **Info without a picture**, such as a companion starting to follow you: the game's help text by default.
  - **Testing positions:** each kind has a "Show a test" button, so you can see where each style shows up in your game before you pick.
  - **One message per action:** an action shows a single message when it has worked (and one when it fails, where you need to know), not one when it starts and another when it's done.
- **Fight Summaries take in much more.** Each person's part now says:
  - what car they were in, whether they were driving, and whether it was your car;
  - their weapon, and whether they shot, swung or only aimed;
  - how far away and in which direction they were at the start and at the end.
  - The summary also gives the time of day and whether the fight was indoors.
  - **Your side:** companions are always counted on your side, every update.
- **Recommended models per role** (AI Roles page) replaces "per provider". For each role:
  - **Default:** the default setup.
  - **Low-end:** the cheapest model that still works.
  - **High-end:** the best one.
  - **Applying them:** one role at a time or all at once. Voice models stay under "Recommended voice models".
- **Action scaffolding** (Settings, Dialogue; also in the text box's settings menu). Off by default. When it's on, after a line's action a second Action-evaluation call picks any other actions the same line also does, at most 3 in all by default (2 to 5). The extra actions are never embedded in the line, and they run one after another.
- **Settings page:** tabs, a search that looks through every tab, and a tidier layout.
- **Plugin Hub:**
  - The hub is now a list.
  - Leaving a plugin's page (Back, another page, or the Plugin Hub link) always brings you back to the hub.
  - "Back" on an API mod's page goes to the hub.

## 2.1.36

- **Talk key setting.** "Talk to the person you face" is now a setting on the dashboard (Settings, keys), in the text box's settings menu and on the in-game ViceNet page (VISE Mods page, World tab: Talk Key).
  - **F (default):** works as before, with the game's TALK prompt.
  - **Any other key:** a tap talks to the person you face straight away. The game's own TALK prompt isn't shown with another key, because the game decides which key its prompt uses and that can't be changed.
  - **Unchanged rules:** like before, it does nothing while you type, right after the text box closes, or with the phone out.
- **Texts don't cut conversations.** Sending a text message no longer stops the voice line playing or drops the conversations going on around you. Only a spoken line, or one typed in the text box, does that.
- **Agency checked and finished:**
  - **Crash guard:** a lens could crash if the game hadn't sent its first update yet.
  - **Conversations:** a lined-up conversation now always starts with the companion, so the Game Master's companion check-ins can use it.
  - **New commands** on the plugin page: "Say a lined-up topic now" (to test) and "Clear what's lined up".
- **Fight Summaries checked and finished:**
  - **Lingering combat flag:** the game keeps someone flagged "in combat" after their opponent is down. That alone no longer keeps a fight going, so a fight now ends 8 s after the last real fighting even while a companion stands over someone knocked out or dead.
  - **Test:** a test now plays a whole fight through (companion shoots, foe hurt, foe dead, fight over) and checks the summary: sides, who was hurt, who killed whom, and that the fight's events are folded away for those in it.
  - **New command:** "Forget the recent fights".
  - **Turning it on:** the plugin is off until you switch it on in the Plugin Hub, like the other plugins.
- **PutOnItem removed.** It only wrote a memory and changed nothing in the game.

## 2.1.35

- **Your line comes first.** When you finish a voice line or send a text, the voice line playing stops right away. Lines waiting to play and lines being written are dropped (Game Master cues wait their turn).
  - Until the person you spoke to has answered (45 s at most), nothing else is prepared and nobody else is voiced. No text-to-speech is spent on anyone else meanwhile. The next line you hear is their reply.
  - Talking to My Group lets any of them answer.
  - A text on the phone stops the line playing. Replies to texts come as texts, as before.
- **Agency runs in the background.** Its lenses still ask on their own clocks, but nothing is said straight from them anymore. What they find is lined up (topic, speaker, and for conversations who with) for the Game Master:
  - **Companion check-ins:** the Game Master's companion check-in uses a lined-up item first (one of them raises their topic, or two of them talk), instead of its own guess and its decision call.
  - **Scenes:** the Game Master's NPC scenes use a lined-up conversation when those two are standing together.
  - **New Conversation lens:** finds two people (two companions, or a companion and someone close by) and what they'd talk about.
  - **Queue:** up to "Lined up for the Game Master: at most" items (4) wait, each up to 15 minutes. A lens with something waiting doesn't ask again.
  - **Status:** the plugin's status shows what's lined up.
  - **Game Master off:** with the Game Master (or its companion check-ins) off, Agency cues what it lined up by itself, in a lull, with the old gaps.
- **New plugin: Fight Summaries** (after Battle Summaries for SkyrimNet). It follows each fight involving your side (you, your companions, or anyone you hurt or who goes for you) as one battle.
  - **When it ends:** a fight is over when nobody in it has fought for 8 s. Knocked out counts as down, like dead, and so does anyone who ran off. Fighting again within 20 s is the same fight.
  - **The account:** everyone in it then gets one short, factual account from their own side: who was on which side, who got hurt and how badly (in words), who was knocked out or killed and by whom, who ran, and how many each took down. Bystanders within 35 m get a shorter one. It's built from what the game reported, with no AI calls.
  - **In prompts:** the account stays in their prompt for 30 minutes, and the fight's own events (shots, hits, "fight started", knocked down...) are left out for them while it's there.
  - **In memory:** those events aren't observed one by one. Each person gets one entry: a memory of its own for a big fight (someone on your side went down or nearly died, 3+ on the other side, or 30 s+), otherwise it joins their next memory.
  - **Instructions:** they're told to react in character, but not to deny or change what happened or claim things they didn't do.
  - **Settings:** everything above is a setting in the Plugin Hub.

## 2.1.34

- **Debug page fixed and rebuilt.** In 2.1.33 the spawner's back end was never hooked up, so the dashboard got "not found", the model list stayed empty and only "All categories" showed. I've checked the new page in a browser against a running ViceNet.exe without the game: the 2,462 models list, and searching "beach f" gives 28 matches. Spawning itself still needs the game. The Debug page (in the menu, under Game Assets) now has four tabs:
  - **Status:** game connection and when the game last updated, where you are, heading, on foot or in a vehicle, indoors, health, game time, how many peds, people and companions are around, and how many ped and vehicle models were loaded.
  - **Spawn a ped:** search words in any order with a live match count, a category filter, double-click or Spawn, Random, distance, how many (1-5), keep from despawning, and whether they say something to you.
  - **Spawn a vehicle:** the game's vehicle list (name, model, class, make), searchable with a class filter, spawned in front of you.
  - **Spawned:** everything you spawned this session, with Talk to me, Remove (people are taken out of the game; cars are left to the game to clear) and Remove all.

## 2.1.33

- **Uninstaller.** uninstall.bat now ships next to install.bat in the zip. It finds your build the same way the installer does, waits for the game to close and stops ViceNet.exe. Then it removes:
  - ViceNet.asi
  - the plugins\ViceNet folder
  - the scripts ViceNet.asi wrote: scripts\vicenet_ui.luau and vicenet_apps.luau, plus their scripts\.data\*.json

  **K** keeps your settings, keys, saves, voices and prompts by moving them to ViceNet-backup\ViceNet-removed-<date> in the build folder. **D** deletes everything for good, after asking a second time. VISE and the game aren't touched. INSTALL.txt and the installer's last message point to it.
- **Debug: Spawn a ped** (new dashboard page, under Game Assets). It lists every ped model ViceNet knows: the built-in list plus your pedmodels.txt.
  - Search by words and filter by category, then pick one and click Spawn (or double-click it). Random spawns a random model from the filtered list.
  - Options: distance in front of you (default 4 m), how many (1-5), keep them from despawning, and whether they say something to you.
  - They go through ViceNet's normal new-NPC creation, and the result links to their NPC page.
  - Not every name in the list is a model this build can spawn. A failure says so.

## 2.1.32

- **IntelEngine visit reasons come only from what's on record.** The AI now gets the visitor's memories, diary and texts with you, and the reason has to come from one of them (it names which). If none gives a reason, it's a plain one ("was in the area and stopped by to say hi"). The old prompt listed examples like "returning something", which is how Fabienne came to return a spare tire she never borrowed and Julio to bring back a laundry bag you never gave him. The Director log now says which fact each reason came from.
- **IntelEngine visits are short, and nobody becomes your companion from them.** Before, a friendly visitor on foot within 100 m (Julio, 1.5 s after spawning) or anyone who reached you became your companion. Now they walk up, say why they came and talk. Once nobody has talked with them for 35 s (after at least 45 s there, or 5 minutes at the most), they say a quick goodbye and leave in their car, or walk off if they have no car on record. If you make them your companion yourself, they stay. Visits you set up (texts, invites) work as before.
- **No correcting you.** NPCs and companions don't tell you what you should have done or should do instead, don't lecture and don't second-guess how you handle things. They can still react (laugh, swear, complain once), but it's your call.
- **Pronouns.** Dialogue, combat lines and Game Master scenes now list he or she for you and everyone in the prompt (people around, people in recent events, who they're talking to). They're told to use exactly those.
- **New IntelEngine action: EndVisit.** A visitor on a short IntelEngine visit can head off when what they came for is said, when you tell them to go, or when they've had enough. They say goodbye and leave right away instead of waiting for the quiet timer.
- **Calm Down for companions.** There are three ways to make companions stop fighting:
  - **Say it.** Any line like "relax, calm down guys, we're good now", "stand down", "hold your fire", "chill", "stop shooting", "cool it", "that's enough" or "put the guns down" calms every companion within 60 m at once, without waiting for the AI. It also cancels any attack you ordered.
  - **Menu.** There's a "Calm Down" option under My Group (all companions) and in each companion's own options.
  - **Action.** The new StandDown action covers wording the pattern misses.

  A calmed companion drops their fight. For 20 s they don't react to threats, join fights or shoot from the car, then they follow you again.
- **Car damage isn't you hitting people.** When someone gets hurt by a car and nobody is shooting, it's no longer "The player attacked X". It's told as what it was: riding in your car when it crashed, their car hit by yours, or hit by your car. It doesn't make anyone a nemesis or start a fight. Anyone hurt while sitting in a car with no shooting around isn't in a fight from it either (riding with you, a crash used to be "Jason hit you").
- **GoOver to you by name works.** "GoOver Jason" used to find "nobody like Jason around".

## 2.1.31

- **IntelEngine page rebuilt with tabs:** Now, Start a story, Stories, Who gets picked, Timing & rules, Errands, Log & nemeses, Actions.
  - The **Now** tab shows every story with who's coming, to whom, why, what to expect, their live state (setting off, driving over, walking over, arrived, didn't happen) and distance. It also shows whether they're in a car or on foot, their crew, whether they became your companion, and whether they've said why they came. It refreshes every 4 s.
  - Each visit has buttons: **Bring closer** (moves them out of sight behind you), **Speak now** and **Call it off**.
- **Friendly visits have a real reason.** Before a friend sets off, the AI picks one concrete reason from what's on record for them (their life, your texts, the last time together) and what you can expect. The Director note shows both ("Madison Carter is coming to see you: wants to ... (expect: ...)").
  - When they walk up, they open with why they came, told it was their own idea. For 40 minutes after arriving, their lines know they came on their own. Before, Dex acted as if you had called her ("you got some explainin' to do").
  - A visitor who became your companion on the way (within 100 m) never said anything: the visit ended before they were close. Now they say their line once they're within 8 m or in your car.
  - New setting: "Give each friendly visit a concrete reason (AI)" (on by default).
- **People coming after you mostly arrive by car.** New setting "People coming after you arrive by car (%)", default 80.
  - Nemeses and grudges use it.
  - Off-duty cops and hitmen now come in a car: it's spawned on a road out of sight about 140 m behind you, pulls up, and they get out and attack. If the car gets stuck for 40 s, they get out and come on foot.
- **Visitors stuck far away get unstuck.**
  - A visitor driving over out of sight who gets no closer for 2.5 minutes has their car set down on a road out of sight about 160 m behind you. Julio sat 400 to 680 m away for 20 minutes.
  - Someone who walks to their car twice without getting in, while 100 m or more from you, is now seated in it and drives off. Julio did five rounds of this.
- **Combat lines get the facts.** The combat model now knows:
  - how the fight started, including that you ordered the attack ("you went after Todd because Jason told you to; Todd hadn't attacked you");
  - how many times they've been hit;
  - the opponent's state: fighting you, running, knocked out, armed or unarmed, and the distance;
  - whether you're fighting too.

  It's told to claim nothing beyond those facts. Before, Dex shouted that Todd had put his hands on her.
- **A fight ends when the opponent is down.** Someone whose opponent is knocked out, dead or gone, and hasn't hit or shot in 4 s, is out of combat. In the game, a companion whose foe is downed (not only dead) goes back to following.
- **Companions fire at the attacker beside them.**
  - People ViceNet spawned or keeps (story attackers and their crews, visitors, persistent people) used to be left out of companions' targets completely. They count now, but only when they're actually fighting you or a companion, or you aim at them or were hit by them.
  - Anyone fighting a companion, or in a fight within 8 m of them, comes first.
  - A companion whose foe is 15 m or more away checks again for someone closer.
- **Asterisks are only for roleplay beats.** The prompts now say every beat opens and closes with one asterisk, never for anything else.
  - Game Master scenes were eating the opening asterisk of a beat ("B: *laughs*..."), so the beat was spoken aloud as part of the line ("Laughs, letting go of the door handle Mmm..."). Fixed.
- **Live Feed:**
  - The AI job tag (DIALOGUE, META, ACTION, GAME MASTER...) is now in the same colour as its row's coloured edge, boxed.
  - Clicking any line opens a window with everything about it: the line, real and in-game time, kind, who, and its data. If there's an AI call behind it, the window also shows the job, role, provider, model, endpoint, HTTP status, latency, reply speed, prompt tokens (with cached tokens and %), reply tokens, cost, the full prompt and reply, and copy buttons.
  - Name links in a line still go to the person.
- **Text box options wrap around.** Left on the first option goes to the last ("My Group": Left from Dismiss All goes to Teleport All), and Right on the last goes back to the first.
- **Groans aren't voiced any more.** Unconscious people's groans were a text-to-speech call each. They're silent now (a groan still shows in the feed when someone down is spoken to).

## 2.1.30

- **NPCs go with the flow.** When you ask someone to do something (come along, follow, help, have your back, get in, wait, go somewhere, do a job), they decide right away and act. They no longer quiz you about the plan, the reason, how long or what's in it for them. At most one short question per line, only when they really can't act without the answer, and never the same kind of question twice in a row. This applies to spoken dialogue, voice and text messages.
- **Becoming a companion is easy.** BecomeCompanion now tells NPCs to say yes readily when asked, unless it truly goes against who they are or you wronged them. A short ask is enough. Before, it said "only if convinced, paid or loyal", which made people grill you first.
- **Texts: meet-ups settle fast.** "Come through", "pull up" or "come over" with no time means now, at your place or where you are. Otherwise they ask one short question ("when?", "where at?") and decide.
- **NPC-to-NPC scenes keep moving.** Game Master conversations are no longer question after question about each other's plans: questions get answered, and suggestions get a quick decision.
- Prompts you edited yourself on the Prompts page don't update automatically. Reset them to get these rules.

## 2.1.29

- **Live Feed: who did each call, in words.** Every AI line now shows the job in its colour (DIALOGUE, ACTION, META, GAME MASTER, MEMORY, CHARACTER BIO, VISION, COMBAT LINES...), then the provider, model, latency and cost. The search box also matches job, provider and model ("game master", "openrouter", "action").
- **IntelEngine grudges need a real reason.** A "grudge" story only picks someone with an actual reason: a nemesis record (you knocked them out or beat them) or a memory of you that's hostile. That reason is what they say. Before, an attraction memory could start a grudge.
- **Attackers always speak.** A story attacker who's already in combat when they get close still says why they came: the line goes out as a fight line instead of being dropped.
- **Companions' fight shouts.** Only a companion who is actually fighting, or close to a fight you're in, shouts. Each person waits at least 12 s between shouts, so no more lines repeating with no fight going on.
- **Junk thoughts dropped.** Thoughts that echo their instructions ("Max 25 words. ---", "# Thinking") are thrown away.
- **F5 removed.** The F5 key no longer opens the settings page; the "Key: ViceNet menu" setting is gone. The page is still on VISE's Mods page (F10) and on the dashboard.
- **In-game settings page: diagnostics.** Changes made on the in-game page are now logged on both sides ("ViceNet page: ...", "in-game page event: ..."), and the plugin reads up to 32 KB of page events (4 KB before). I haven't found why toggles there didn't stick, so the next log will show where they stop.
- **Strangers don't know names.** When someone writes a line from events, triggers, overheard talk or a fight, the names of people they don't know become how those people look ("a young woman started a fight"). They know a name if they're together, both your companions, acquainted or closer (enemies too), or heard the name said within earshot this session. Words actually heard in quotes stay as they are. Game Master scenes do the same for people neither of them knows. In a scene where only one of them knows your name, the other is told not to say it.
- **Talking to the person, not about them.** Dialogue and witness reactions now get where the people in a recent event are: within 8 m, they hear every word, so the line is said TO them ("hey, stop that!"); within 20 m, it's said to them or kept low; farther away, it can be about them.

## 2.1.28 - IntelEngine crime stories and nemeses, memories, outfits, Live Feed, companions in fights

Everything here builds and passes the test suite. None of it has been tried in the game yet.

**IntelEngine (Plugin Hub > Intel)**
- Nemeses: people you knock out cold or attack are written down (who, what, where, when; saves\<chain>\nemesis.json) and made persistent so they can come back. The Leonida Living World script's nemeses are merged in when it runs.
- Ambush: a nemesis comes back for you with a crew (people of their own group) and says why, from the record ("you knocked me out at Hyper Ink two hours ago"). Otherwise gang members nearby jump you only for something you did to their people. Nothing on record: no ambush.
- New stories: police hit (you killed a cop: off-duty cops come for you, saying so), a hit on one of your companions (someone who's their enemy, for a reason in their own memories), drive-bys and gang shootings (at you only with a reason on record, otherwise at a rival gang), fist fights, someone jacking your car while you're stopped, a friend coming to see you, a friend of a companion coming to see them, texts and group chats.
- Carjackings now pick gang members, dealers, tweakers and the desperate. Gang models alone almost never showed up (14 of 1,780 people seen), which is why you'd never seen one.
- Grudge visits say why, from what the person remembers about you.
- Companions and anyone who's your friend or closer are never in these stories.
- Someone coming after you (or a companion) says their line once they're within 10 m (a setting). Isaiah's line was dropped at 27 m and he stood there quiet.
- Who gets picked: for close friends, friends, acquaintances, enemies and gang members, choose Anywhere, Prefer near home/work (default for friends: four times likelier there, never fewer stories) or Only near home/work.
- Start a story now: choose the kind (ambush, gossip, drive-by, hijack, visit, texts...) and give background for it.
- A visitor who couldn't walk to their own car twice is seated in it (they're over 100 m away, out of sight) and drives over. Isaiah spent 18 minutes trying to get into his car.

**Companions**
- AttackTarget: a companion attacks someone only when you EXPLICITLY tell them to ("shoot him", "get that guy") in your last line. In a car they shoot out of it.
- Companions riding with you shoot out of the car at whoever's fighting you (a setting, on by default); once you're out of the car they fight on foot as before.
- Experimental (off by default): companions join your relationship group while they follow you and go back to their own when dismissed.
- NPCs are told plainly whether they're sitting in a car (driver or passenger) or on foot.
- Companions in your car know the fuel level (low, the light's on, empty) and the engine's and body's condition.

**Talk and memory**
- Memories happen half as often (segment gap 4 min, 20 min max, 80 events; your own values are kept) and are 3-6 sentences instead of 1-3.
- Only 35% of lines come with a thought (a setting). Thoughts are no longer memories of their own: they go into the next memory, which then includes what the person was thinking.
- Memories that echoed their prompt ("25 words max. ## ...") are thrown away.
- Money: poor people talk like money's tight; with the right traits (corruptible, greedy, opportunistic, crime-loving, materialistic) they'll do almost anything for enough of it and haggle. The well-off think in reasons and the long run. Everyone looks after their own skin.
- Vice Hearts: desire is its own score, apart from friend or enemy (an enemy can still want someone). It starts from who the person is, flirting raises it, and it sets how frankly they talk about sex: like hunger or being tired.
- Contact: when you ask for a number, the NPC decides even after a run-in with you, and saying a number out loud now gives it (Isaiah said his number but no action ran).
- Who you're talking to: a line goes to the person riding with you only when they're the only one in the car, the line isn't for a group ("girls", "y'all"), and nobody else is in the conversation. The log had every line go to Ivy.

**Outfits**
- Mods can send what someone wears (POST /api/v1/actors/{id}/worn, Hot-CofVIe short ids). ViceNet names each piece from the game's clothing catalogue, and those come before the Vision description. ViceNet itself still can't list what a person wears, so Vision stays as the fallback (a setting).
- People react to someone revealing (swimwear, underwear, topless, naked) somewhere people don't dress like that (not a beach, pool, club or home), once per person per place.
- Bios use what someone wears as a clue to their job and money, without describing the clothes.

**Dashboard and API**
- Live Feed: each AI line shows the model, latency and cost in the line's colour, plus the in-game time. The list holds still while you're scrolled down or searching (or with "Hold the list"), with a button for new lines.
- Mods can keep their own fields on people (POST /api/v1/actors/{id}/meta). The NPC page shows which mod set each one and when.
- Each mod on the Plugin Hub has its own page: its actions (with YAML, run on someone), triggers (with YAML, fire a test event), decorators, event types and fields.
- Overhead lines from people standing close together no longer overlap: older ones are lifted clear, cut to two lines and dimmed.
- Visits re-send the walk order only when needed, and step back and retry at a door they're stuck at.

## 2.1.27 - #11 and #12 merged in

Everything from 2.1.26 (red lights) plus the two pull requests merged on GitHub since:

- (#11) `POST /api/v1/dialogue` takes `"remember": false`: the line is said (or shown) but left out of the dialogue log and
  the speaker's and listener's histories. Mods can play moans and other sounds without pushing real conversation out
  of the 60-line history. Without it, nothing changes.
- (#12, shyncf-source) Companions draw and put away their guns properly again.

## 2.1.26 - Red lights: only real ones, once per ride, never when you're a passenger

Your log from tonight showed two problems with the red-light check:
- At 01:57 you got into the Emperor Vectre as the passenger with Marisol driving, and ViceNet still reported "Jason ran a red light" at 01:59, 02:02, 02:05 and 02:08. The check never looked at who was driving.
- It fired 9 times in about 40 minutes. It counted any car stopped at a light within 15 m of you while you were moving fast, including cross traffic waiting at its red while you had a green.

Changes:
- A red light only counts when you're the driver.
- It only counts when a car is stopped at the lights in a lane right beside yours (within 5.5 m to the side and 8 m ahead or behind) while you go through at speed. Cars waiting on the cross street don't count.
- At most one red light per ride. Once a companion has said something about a red light, red lights are done for that ride (speed comments still follow the old rule: two, then quiet).
- When you're the passenger, companions in the car are told who's driving and not to blame you for the driving, the speed, the lights or anything the car does. If the companion is the one at the wheel, they're told it's them.
- All other driving commentary is unchanged.

Memories from earlier sessions that say "Jason kept running red lights" are still in the NPCs' saves. They can be deleted on the NPC page if they keep coming up.

## 2.1.25 - mod APIs from #7 merged in

Everything from 2.1.21 to 2.1.24 plus the two mod APIs merged on GitHub in #7:

**Paired animations for mods: `POST /api/v1/animations/paired`**
- Mods can have any two people, NPCs or the player, play a two-person animation with their own dictionaries and
  clips. It uses the same lining-up and playback as PairedAnimWithPlayer / PairedAnimWithPerson.
- The animations don't go into the Settings list, so the AI doesn't get them as gestures.
- `maxApart` refuses two people too far apart; `POST /api/v1/animations/paired/stop` stops it.
- For Hot-CofVIeNet's scenes between two NPCs. API.md has the details.

**Status tags for mods: `POST /api/v1/actors/{id}/status`**
- A mod can keep a few words on a person ("topless", "in a scene with Jason, playful").
- They show after that person's line in everyone's nearby list, and in their own prompt as "Right now: ...".
- One short, always-current line instead of events that pile up. Empty text removes it; `ttlMs` lets it run out.

Not tested in the game yet.

## 2.1.24 - NPCs stop dwelling on old memories

Your log from tonight (Wanda's prompts) showed why NPCs kept circling back to old events: every single prompt carried the same long "what you've been up to" summary from two hours earlier (the Harrelson Building, the sidewalk), and the memory search kept pulling the same old memories line after line. Nearby NPCs were also being handed their own "I thought:" notes from a minute ago, which fed loops like the Rebla-in-the-rain and follower-count talk.

- Memory retrieval: a memory that already came up in the last 20 minutes is ranked much lower unless it closely matches what's being said now, so the same event doesn't resurface every line.
- An NPC's own "I thought:" notes from the last 15 minutes are no longer fed back to them as memories.
- "What you've been up to" now covers the last 6 hours (was 12), at most 2 entries, each cut to 200 characters, and is labelled as background: NPCs know what you've been doing together but are told not to retell it or steer back to it.
- New prompt rule: stay in the present; once an earlier event has been brought up in the last few lines, drop it unless you ask about it.
- The "Memories that come to mind" section now tells NPCs to use a memory only if it fits what's being said right now.
- Prompt files you haven't edited update automatically; edited ones keep your text.

## 2.1.23

**Game Assets > Clothing**
- A new Clothing tab lists all 4,859 clothing pieces in the game. Each one has:
  - its id (the 8 hex digits Hot-CofVIe's menu shows)
  - its category (T-shirts & shirts, shoes, hats & caps…)
  - its name and style, plus the Brazilian Portuguese name and style
- You can pick a category or search any word: an id, a name, a color, or a Portuguese word.
- The lists ship with ViceNet in `gamedata\runtime\items`: `clothing.tsv`, and Hot-CofVIeNet's `clothing_names.tsv`.
- All 4,813 pieces named in `clothing_names.tsv` are in `clothing.tsv`, with the same names.
- A `clothing_names.tsv` you keep next to ViceNet.exe (names you gave pieces at http://127.0.0.1:5140/clothing) is read last. Its names are shown as each piece's menu name, and a piece only it has is added.
- Six categories have no name in the game's data. They show as "Other (category <id>)".

## 2.1.22

**Every mod using the API is on the Plugin Hub**
- **The problem:** the Plugin Hub only listed ViceNet's own packs. A mod like PandaMart, which adds its actions through the API without registering itself, showed up only as `api:PandaMartViceNet` tags on the Actions page. Registered mods weren't shown anywhere, and were forgotten when ViceNet restarted.
- **Now there's a "Mods using the ViceNet API" section under the packs.** It lists every outside mod that registered itself or added actions, triggers, prompt values or event types under its name. Each card shows:
  - its version, author and description (when it gave them)
  - connected or not
  - when it was last heard from and first seen
  - how many actions (and how many are on), triggers, prompt values and event types it added, with the full list under "What it added"
  - a switch that turns all its actions and triggers on or off at once
- Mods are remembered in `mods.json`, so one that isn't running stays listed as not connected instead of vanishing.
- ViceNet's own Plugin Hub packs aren't repeated in this list.

Tested on the dashboard here, with a mod that only added an action and a mod that registered itself. Both showed up, and the switch turned the action off.

## 2.1.21

**Companions on a boat with no seat left for them**
- They used to stay behind on the dock or in the water. Now, once you're aboard a boat that has no free seat for someone, they're brought aboard wherever they are: on the dock, far behind, or in the water.
- They ride standing on deck, near you, a little toward the middle of the boat, side by side when there are more of them. They're held to the boat so they don't fall off at speed.
- When you get off (or into another vehicle), they're let go where they stand and follow you as usual.
- Companions who do have a seat still get put in it, as before.
- Not tested in the game: where "on deck" lands depends on the boat's shape. On a very small boat they may stand partly in the hull or over the water at the back. Tell me which boat if so.

**RageMC's PR #5: Leonida Living World, merged and wired in**
- **Its 15 triggers are added to your triggers once**: companions checking on you when you're hurt, gas-stop and respray banter, comments on walking inside, relief after losing the cops, a chase bond written into companions' bios, police calls and robberies remembered, and witnesses' inner thoughts.
  - Six start off, each with the reason in its description, and you can switch them on on the Triggers page:
    - Town, district and weather comments: ViceNet's own Area and Weather reactions already do these, so you'd hear two.
    - Bystanders at fights and explosions: ViceNet's own witness reactions already do these.
    - The brawl-rivalry bio: a fight's target can be one of your companions, and it would write a grudge against you into their bio.
  - All 15 load: their event types and fields all exist in ViceNet.
- **Its script runs when you turn it on (Triggers page, off by default).** ViceNet starts it with uv and its own Python, downloaded the first time.
  - It includes the drama director (texts from contacts in quiet stretches), the nemesis system (threat texts and visits), street rumors and reputation, "take me to…" voice GPS, and your voice's loudness from the microphone (volume only, nothing recorded).
  - One change: a fight with one of your companions never makes them a nemesis.
  - I ran it here against ViceNet: it registers, connects to the event stream, indexes the GPS locations and sets its prompt values.
- **Its prompt lines are now in the world-awareness prompt.** They're guarded, so they only appear while the script runs: grudges, rumors, reputation, nemeses, promises, moods, voice tone.
  - The PR's snippet wrote them as function calls (`street_rumors()`), which errors in ViceNet's templates once the values exist. Here they're plain values.
- `tools/leonida_living_world` is kept exactly as in the PR.

## 2.1.20

**Companions never fight you, every frame**
- **What happened:** your log has Tamika fighting Otis at 15:56:32, then "you're fighting Jason now" two seconds later. The game's combat AI turned her on you. ViceNet's only guard (2.1.9) was on the orders it gives itself (actions, brawls, fight-alongside); the game turning a companion on you by itself wasn't checked.
- **Now, every frame:**
  - A companion who is in combat with you, or with another companion, has that fight dropped on the spot.
  - They don't react to anything for 2 seconds, so the game's combat AI can't pull them straight back in.
  - After that, the usual check puts them on whoever is really after you, or back to following you.
  - Each time it happens, it's written to the log.

Not tested in the game yet.

## 2.1.19

**Pocket-TTS: no more British accent for everyone new**
- **Why it happened:** your session log (14:47) has about 90 Pocket-TTS lines and not one clone. Everyone spoke with Pocket TTS's own voices, and those are almost all British: they come from UK speech recordings. Friends from BringFriend are new, so they always got one.
- **Now, people who haven't been recorded get a clone of one of ViceNet's bundled voice recordings instead.**
  - These are the 16 American voices made for Vice City people that ship in `voices\bundled`; the Polish one is left out.
  - Each person gets one of their sex, from the three closest to their age, and it stays theirs.
  - Once they've been recorded, they switch to a clone of their own game voice.
  - Pocket TTS's own voices are only used when cloning isn't available.
- **People already locked to a Pocket TTS stock voice** move up to a bundled voice, or to their own recording, on their next line.
- **Why there were no clones:** the Voice Sample Harvester is off in your settings (`harvest_samples: false`), so nobody was being recorded.
  - The Pocket-TTS box now says so and has a button to turn it on.
  - Voice sampling (NPCs you look at say a line to be recorded) now waits for the harvester. Your log has 110 of those requests with nothing recording them.

Not tested in the game yet.

## 2.1.18

**TALK (F) firing when it shouldn't**
- **The cause:** since 2.0.9, ViceNet counted any F press as a TALK press when someone's TALK prompt was up. This was a backup for presses the game's prompt sometimes misses. It counted 350 ms after the press, whether or not you'd let go, whatever the game did with that F, and with no check for the phone. So:
  - F to get into a car next to someone opened the text box.
  - F on the phone did too.
  - Holding F with TALK selected fired it.
- **Now TALK is a tap:**
  - A press that's held past 0.45 s is left to the game and never opens the text box. That covers hold-to interactions, getting in a car and the phone.
  - When the game's own TALK fires while you're still holding the key, ViceNet waits for the release, and drops it if it was a hold.
- **The backup is narrower:**
  - It only counts a quick tap (let go within 0.35 s).
  - Never while the game's phone is out.
  - Never with any car within 6 m, or while you're getting into one: F there is always the game's get-in.
- **ViceNet.exe also ignores TALK while the game's phone is out**, as a second check.

Not tested in the game yet.

## 2.1.17

- **Voices & Cloning, reference recordings:** people with no recording yet are hidden by default. A checkbox shows them again.
  - These rows were never voices: there is one for every person ViceNet knows whose voice hasn't been recorded yet. The "game:" number is the voice ID ViceNet gives each person, which the harvester's recordings are stored under.
  - Nothing to delete there: they disappear by themselves once that person is recorded, or with the people (NPCs page).
- **Pocket-TTS box:** once cloning works, it says where the recordings are listed.
- **Fixed: "Pocket-TTS HTTP 500: ImportError: soundfile is required…".**
  - Your server.log shows Pocket-TTS itself works: cloning is on and dozens of lines were spoken. It failed on a voice that wasn't one of Pocket TTS's own and wasn't a recording; Pocket TTS then tries to read it as an audio file and needs soundfile, which 2.1.14's setup didn't install.
  - Now soundfile is installed, once, the next time the server starts; new setups get it from the start.
  - A voice Pocket TTS doesn't have (an override left from another engine, such as an Inworld or Windows voice name) gets a matched stock voice, or the person's clone, instead of an error.

## 2.1.16

**RageMC's PR #3 (GTA VI 1.0.2.1 catalogs), merged and used**
- **Two-person animations now come from the game's own files.**
  - The old default list used GTA V dictionary names this game doesn't have, so none of them were offered.
  - The new default is the PR's 32-entry catalog, decoded from GTA VI 1.0.2.1's anim.rpf: hug, side hug, arm around, kiss, slap, headbutt, chest bump, flex, pose, stare-down, flip off, handshake, thumbs up, peace sign, heart hands, hang ten, call me, wave, dance, cheer, laugh, flirt, shrug, cry, drink, smoke, greet, calm down, dismiss, agree, disagree, push-up.
  - As before, ViceNet asks the game which dictionaries it has and only offers those.
- **Updating keeps your list.**
  - If your list was the untouched old default, it becomes the catalog.
  - If you changed it, your lines stay and the catalog entries you don't have are added after them.
- **Settings > Two-person animations:**
  - "Add the GTA VI 1.0.2.1 catalog" and "Replace the list with the catalog" buttons.
  - Lines in the catalog file's own format (`name = dict, clip A, clip B, ms, distance, heading`) can be pasted as they are.
- **Not wired in, with the reasons:**
  - The 1,555 official location names have no map positions, so ViceNet can't place them and `locations.txt` stays the position source.
  - The world metadata's animal models are all `a_c_` models, which ViceNet already filters out.
  - The rest of the metadata (anim scenes, poses, conversation types, interior groups) has no ViceNet feature to feed yet.
  - The PR's tools (decoders, mic HUD script, controller push-to-talk) are separate programs and stay in `tools/`.

## 2.1.15

**Voices & Cloning: select many, search, delete in every area**
- **Selecting:**
  - Click a box, then Shift+click another to select everything in between.
  - Every list has Select all shown, Select none and Invert.
  - Each list also has quick picks for typical clean-ups.
  - Esc selects none; the Delete key runs the first delete button.
- **Searching:** a live search on each list, with an "N of M shown" count. Select all only takes what's shown.
- **Game voices tab:** clear the overrides of the selected game voices, and/or give the people with them new voices (their kept and designed voices are forgotten, so they get new ones).
- **Designed voices tab (the voice library):** remove the selected voices from the library, or remove them and delete them from your Inworld / ElevenLabs account. Quick picks: used by nobody, imported, cloned, designed.
- **ElevenLabs / Inworld tabs (reference recordings):**
  - Delete the selected references' recordings, forget their clones, or both.
  - A checkbox also deletes the clones from your account.
  - Quick picks: not cloned, cloned, clone failed, too short to clone, no recordings.
  - The list is no longer cut off at 200.
- **Account voices window:** Shift+click ranges.
- **Piper voices:** tick voice models (Shift+click works) and delete them.
- **NPCs page:** Shift+click ranges in select mode.
- Every delete asks first and says exactly what goes. Deleting from a provider account can't be undone, and the warning says so.

**Timestamps**
- **Game voices:** when someone with that voice was first heard, last heard, and when it was first recorded.
- **Reference recordings:** first and latest recording, each clip's time (hover the clip), and when each clone was made. Clones made before this version have no time; ViceNet didn't keep one.
- **Voice library:** when each voice was made, as a date, not just a time of day.
- **NPCs list:** when you met them, last seen, persistent since, and when they died. The same four are at the top of each person's page, with last talked.
- **Everywhere else on the dashboard,** times from before today now show their date too.

## 2.1.14

**New voice engine: Pocket-TTS (free, local, runs on your CPU)**
- Kyutai's Pocket TTS (MIT licence) is a small voice model that runs on the CPU, so the game keeps the graphics card. Pick it under LLM Roles & Providers > Text-to-speech, or in the setup wizard.
- **Picking it sets everything up for you:**
  - ViceNet downloads uv, its own Python 3.12, the CPU build of PyTorch, Pocket TTS and its model (about 1 GB) into `ViceNet\pockettts`. Nothing else on your PC is touched, and deleting that folder removes it.
  - The box on that page shows each step. If a step fails, the error is shown with a "Try the setup again" button.
  - While it's being set up or loading, NPC lines use a Windows voice, so nobody goes silent.
- **Voices:**
  - Pocket TTS comes with 21 English voices, but Kyutai doesn't say which are men's and which are women's. So ViceNet listens to each one once after the setup and measures its pitch (the same pitch check ViceNet uses for game voice samples). Men then get men's voices and women get women's.
  - Each person keeps the voice they were given.
- **Voice cloning:**
  - With "Clone people from their recordings" on, people with a reference recording (their game voice, or a WAV you added) speak in a clone of it. ViceNet records samples of the rest in the background, as it does for Qwen3-TTS.
  - Kyutai only shares the cloning weights with people who accept its terms on Hugging Face (free). Without that access, Pocket TTS's own voices still work. The box explains the three steps and has a field for your Hugging Face read token, which is stored like your other keys and never shown again.
  - A clone that fails falls back to a stock voice for that line.
- **CPU threads:** 2 by default, changeable in the box. More makes lines faster but can cost frame rate.
- **Not tested here:** I couldn't download PyTorch or the model in my build environment, so this hasn't run end to end. I checked the server against the pocket-tts 4.0.1 package's own code (how models load, the cloning gate, voice states). The first real run is on your PC; if anything fails, `ViceNet\pockettts\install.log` and `server.log` say where.

This is ViceNet's own Pocket-TTS. RageMC's `tools/pocket_tts_sync` (for a separate Pocket-TTS Docker server) is left as it was in the repo.

## 2.1.13

- **Reverted:** "NPC voices come from the speaker in the game" (VISE spatial voices) is on again, as it was before 2.1.12. The lag when companions spoke came from the experimental lip sync, not from this. If 2.1.12 turned the setting off for you, this update turns it back on. Nothing else changed.

## 2.1.12

**Clearing people**
- **NPCs page:** buttons to clear everyone, only persistent people, or only non-persistent people. There's also a select mode (tick people, or "select all shown") to clear just those. Your companions and guards are never cleared.
- **At every game start**, half of the non-persistent people are wiped by default, the least recently seen first. A setting on the NPCs page picks none, half, 75% or all.

**Lag when companions speak**
- The hitch came from VISE's spatial voices. VISE 0.5 plays each line by reading (or decoding) the whole sound file on the game's own script thread when the line starts (verified in VISE's source). That freezes the game for a moment every time someone speaks.
- The setting "NPC voices come from the speaker in the game" is now **off by default**, and this update turns it off once. ViceNet.exe plays the voices again with its own 3D mix (direction, distance, walls). You can turn it back on in Settings, knowing it hitches.

**Subtitles**
- Overhead lines now follow heads every frame instead of 30 times a second, so they stop stuttering at a high frame rate.
- **New setting: "Lines of someone off screen show at the bottom"** (dashboard, and the Talk tab of the in-game ViceNet page). On, as before: a nearby speaker who moves out of frame has their line at the bottom. Off: it isn't shown until they're back on screen.

**Companions remember what you've been doing together**
- Memories used to come up only when they matched what was being said. So small talk by the river brought back nothing about the store robbery an hour earlier. Your saved memories show the robbery is in there: Marisol has "walking into the store", "three stars".
- Now everyone's newest real memories from the last 12 hours are always in the prompt, with a note to talk like they know what kind of work you've been doing. Passing thoughts are left out of this.
- Some stored "memories" were the AI echoing its instructions ("Max 25 words. ## Examples ..."). Those are no longer saved. Old ones stay until you delete them on the Memory page.

**Less nagging about you being quiet**
- Marisol's thoughts this session were about you "standing there silent", "squinting at the water", "time to make him talk".
- Companions, their thoughts and the Game Master are now told that you not talking is normal. Nobody remarks on it or presses you for an answer you let go; an unanswered question is dropped. If you edited the dialogue_user or decision_speaker prompt files yourself, your versions are kept, so this part won't apply there.

None of this has been tested in the game yet.

## 2.1.11

BringFriend did nothing (session 05:30, ViceNet 2.1.10). From the log:

- **"BringFriend: unknown":** every new friend was spawned through ViceHook's spawner, which often makes the person but hands back nothing ("unknown"). So the friend was given up on. Now ViceNet spawns everyone, people and cars, through its own create path, which gets the new person or car back from the game's create task. Since 2.1.5 that path was already spawning your companions with their saved looks, and it worked: this session's three companion respawns came back right away. ViceHook's spawner is only a fallback now. If it's used and answers "unknown", a new person of the right model at the spot is taken as the friend.
- **One failed try blocked every retry for 5 minutes:** the 5-minute wait started before the friend was even called, so after a failure every "bring a friend" came back "once every 5 minutes (skipped)". It now starts only once someone is really coming. A failure shows a notice instead of silence.
- **Kim "brought" Marisol, who was standing right there as your companion:** a name that belongs to someone already with you now brings a new friend instead.
- **The game lagged while NPCs talked (since 2.1.9).** 2.1.9's "the dead and unconscious don't speak" check ran for every 40 ms of a playing line. Each time it made a full copy of the speaker's record, history and memories included, and held the lock the game's world updates also need. Every AI call also copied and sorted every saved person, thousands of them, to find who it was for (since 2.1.5). Both now look up only what they need, with no copies. The weapon re-arm check every 4 s was trimmed the same way.
- **The 3 cars from 2.1.10 have the same root cause:** car spawns also go through the own path now, so the car comes back from the spawn itself.

## 2.1.10

What went wrong with Wanda Washington (session 04:31, ViceNet 2.1.8), from the log and the save:

- **She arrived as "Carly".** Wanda's record isn't keyed by a ViceNet ID ("vn:...") but by "pc:0C895C75": the game's own character id of the dancer she was first met as. ViceNet recognises a spawned ped as a persistent person only for "vn:" keys. So the ped spawned to play her got a random record of its own ("Carly Fletcher") and took her place. 2.1.7 fixed the model-key comparison in that same check, but not this. Now any persistent record counts, "pc:" keys included.
- **Any dancer could be moved into her place.** Because she has a game character id, ViceNet took her for a one-of-a-kind story character. Instead of spawning her, it moved any ped of her model ("moved here instead of spawned"). Now only known story characters are treated that way. Ordinary people the game gave an id (dancers, bank tellers) are spawned like everyone else.
- **A second copy of her.** The first copy was spawned 300 m out and wasn't in the ped list ViceNet gets that far away, so it was taken as "didn't show up" and let go while it still existed. ViceNet now asks the game directly before giving up on a spawned visitor or driver.
- **Three cars.** Her car spawn answered "unknown" (ViceHook gives no car back), and the visit asked for her car again every 12 s, spawning more each time. Now, while one car spawn for a person is in doubt, no other is made for 40 s. If that car turns up, it's hers (and gets her car's looks).
- **Walking into a fence.** A companion who gets no closer to you for 20 s, standing still more than 6 m away after everything else failed (route planner, climbing, retracing your path), is put on your path behind you. Like the other catch-ups, this only happens when catch-up teleports are on.
- **Group and person options showed their result twice** (Teleport All, Dismiss All, Fix Follow, Set Companion...). Each one put up its result as a notice and also as a status line, and since 2.0.77 a status line is a notice card too. 2.1.3's duplicate check didn't catch the pair, because the status line is sent by a different route. Now the result is shown once.
- **Your save:** the ped from that session stays "Carly Fletcher" for the rest of that game. Wanda Washington's own record is fine, and the next time she comes she'll be herself.

## 2.1.9

- **Companions never fight you or each other.** No action, brawl or order can set a companion on you or on another of your companions. Nothing else changes: strangers can still pick a fight with you or with them, and your companions still fight back.
  - **ViceNet.asi:** every fight order (attack, brawl, fight alongside you) is checked there, so it holds whatever asked for it: the AI, a story beat, a plugin. Such an order is ignored and logged. "Fight alongside" is never aimed at you or yours, whoever it's for.
  - **ViceNet.exe:** Brawl and AttackPlayer refuse a companion against you, and Brawl refuses a companion against another companion. The Brawl description tells them so.
- **The meeting reminder is a small notice.** "You're meeting X at Y" used the big yes/no box that covered a third of the screen. It's now a small notification card. To call the plan off, text them.
- **The dead say nothing.** For someone dead in the game or recorded as deceased:
  - no line is queued or played;
  - a line already playing is cut off at once (on ViceNet's own audio path);
  - no AI call of any kind is made for them, so no dialogue, thoughts, texts, memories or voice.
- **The unconscious only groan.** Once someone is down (knocked out, or lying limp), the same rules apply, except for groans. These are a few local lines on rotation ("Ughh...", "Nnngh...", "Hhhnn..."), every 7-14 s while they're down and within earshot. No AI writes them, and each groan's audio is made once per voice and then reused. They stop when the person gets up, dies or is out of earshot.

## 2.1.8

- **Companions go for the right people in a fight.**
  - **Retargeting:** they used to get a target only while they weren't fighting yet. Once fighting anyone (a bystander who bumped them, someone already down), they stayed on that person. Now, every 4 s in a fight, a companion whose target is down, gone, more than 60 m off, or not the one they're fighting is put on whoever is after you. That means whoever is fighting you first, then whoever is fighting your companions, then the person you're shooting at.
  - **Police:** while you're wanted, an armed cop near you counts as after you before the game has them in combat with you (searching, drawing down, closing in). They rank right after the people already fighting you or your companions.
  - **Threat response:** the combat order they're given now uses threat response 16, the value VISE's own NPC library uses (it was 0).
- **ChangeOutfit (new action):** a persistent person or a companion changes into different clothes on purpose. No known command changes only the clothes on a ped who's already standing there. So they're swapped for a fresh copy of themselves at the same spot: the same model, spawned without their saved look so the game picks another one, then the old ped is removed with the game's deferred delete (DELETE_ENTITY_DEFERRED, the way VISE's vise-menu removes its spawns).
  - **What carries over:** their record, memories, car and companionship.
  - **What changes:** the new look is read and kept, so they come back in it. The look is the whole variant: the clothes change, and often the hair too, sometimes the face.
  - **Limits:** once per 10 minutes per person, on foot, not in a fight.

## 2.1.7

- **A known friend who comes over is themselves, not a second person on top.** When Marisol called Wanda Washington (someone she already knew), Wanda was spawned for the visit. When she walked into view she got a new random record, "Isabel", on the same ped. So the next "bring a friend" for Wanda found that same ped, and nobody new came. ViceNet's check that recognises a persistent person when they walk into view compared model keys case-sensitively, and Wanda's was stored in lower case. It now compares them the way the rest of ViceNet does: without case or leading zeros.
  - **Your current save:** Isabel Pena and Wanda Washington stay two separate people. Isabel is the one with you. Wanda arrives as herself the next time she's called.
- **Companions take the way you went.** The route planner toward you often can't find the door you took into a building or the ladder you climbed, and the follow task walks them into walls. When you're behind a wall or door from them, in another interior, or they're stuck, they now walk your own path crumb by crumb. Your path is recorded every 2 m and at every 1.5 m up or down, and each step uses the route planner, so they go through the same doorway and to the same ladder.
  - **Ladders:** there's no confirmed ladder-climb task for plugins in this build. So once they're at the foot (or top) of the ladder and stuck there for 3 s, they're put on the other end, as if they'd climbed it. That only happens if catch-up teleports are on (Settings, Companions: catch-up distance above 0).
  - **Skipping and giving up:** a step they can't get closer to for 4 s is skipped. After three skips in a row they go back to the route planner. They return to following normally when they're within 3.5 m of you with nothing in between, when your path runs out, or after 45 s.

## 2.1.6

- **A new friend keeps the name they were called.** When an NPC or companion brings over a friend you don't know and names them ("I'll call Jen"), the friend's first name is that name. The last name can be anything.
  - **Late arrivals:** a friend who drives over starts about 150 m away and wasn't in the game's snapshot yet when the name was set, so they came in under a random name. Now they're named as soon as their record exists, up to 2 minutes later, and made persistent under that name.
  - **Messy names:** the name is cleaned up first, so "Jen Ortiz", "my friend Jen" and "\"jen\"" all give Jen.
  - **Game names don't win:** a name the game gives their model no longer replaces the name they were called by, including when they're made persistent.
  - **The action tells the AI:** if it says a name for the friend in its line, it puts that same first name in the action.

## 2.1.5

- **Companions' looks are kept again.** With ViceHook.dll loaded, every spawn went through ViceHook's spawner. That spawner takes no outfit key, so each respawned companion came back as the same model in a random outfit: other clothes, hair and face. A person with a saved look is now spawned through ViceNet's own create path, which passes their outfit key, the same as 2.0.67 did. ViceHook is used only when that path can't run. Their saved key was never overwritten, so they come back the way they were first seen.
- **Cars:** a car that turned up late was noted as theirs, but kept the random look the game spawned it in. With ViceHook this is the usual case: it answers without the car, and ViceNet finds the car a moment later. That car now gets their car's parts, tint or police build too.
- **Nobody knows your name without meeting you or hearing of you.** Before, everyone made persistent counted as knowing it. That included a friend someone brought along, a person kept because they know someone you know, and anyone kept from the dashboard.
  - **Who knows it now:** people who heard you say it, heard someone use it, swapped numbers with you, or were kept because of something they did with you (became your friend or partner, followed you, planned a meet, were kept after talking to you). A friend brought along by someone who knows your name has heard of you from them.
  - **Hiding the name:** before, it was hidden only in a stranger's spoken replies. Now it's hidden in every AI call made for that person: thoughts, texts, decisions, memories. They get "the stranger" instead.
- **My Group has new options** (Down on My Group in the text box):
  - **Pace:** each Enter picks the next: your pace, walk, run, sprint.
  - **Formation:** each Enter picks the next: loose, line, column, wedge, circle.
  - **Fix Follow:** for every companion, the same as Manage's Fix Follow. They come out of waiting and car-following, and their follow restarts.
  - The row stays open while you pick. The same settings are on the dashboard (Settings, Companions: formation & pace), and a change in either place shows in the other.
- **Fights: quick lines, no spam.**
  - **Companions:** in a fight (theirs or yours) they don't chat. No small talk, no NPC-to-NPC replies, no comments on what they see. One of them may shout one quick line when it kicks off (at most once in 30 s). When you speak to them, they answer at once with one short line from the quick combat model.
  - **NPCs:** everyone still reacts when their fight starts. After that, at most two more reactions per fight, at least 20 s apart (was 6 s), and only for a real change. People fighting don't also comment on events they see.

## 2.1.4

- **install.bat opened and closed straight away (broken since 2.1.1).** One of its messages, for a folder you name with no VISE in it, had brackets in its text. That message sat inside a bracketed block, so its closing bracket ended the block early. Windows then saw the rest as a syntax error and closed the window before anything ran. It happened every time, even when you passed no folder, because the whole block is read first. The message has no brackets now and isn't inside a block. Nothing else in the installer changed.

## 2.1.3

- **One happening, one notice.** Two parts of ViceNet often announced the same thing in their own words: the action said "Camila is attacking you" and the attack watcher said "UNDER ATTACK: Camila is attacking you." Now a notice whose words mostly match one shown in the last 10 s is dropped. The title, case and punctuation don't matter. Before, only exact repeats were dropped.
- **No notice shows twice from the game side.** The in-game notice script now remembers the newest notice it has shown. It never shows one again, even if ViceNet.asi updates its notice mailbox while the script is reading it.
- **The "wants to throw hands" yes/no card is gone.** A companion who picks a fist fight with someone just starts it, like anyone else. To stop them, tell them in the conversation.
- **A gun you hand someone is really theirs now.** When you give a companion or NPC your gun, it still leaves your inventory, and it now goes into their own game inventory. This uses the game's give-item task (VI_GIVE_ITEM_TO_PED_ASYNC), the same one VISE's menu uses on its Weapons page. If vise-menu with the vise_menu_local_give_item export (your local patch) is loaded, ViceNet hands the give to it. Otherwise ViceNet.asi makes the call itself, with the same script task token its spawning uses, so the patched vise-menu isn't required. Once the gun is confirmed, they get 120 rounds for it.
  - About 6 s after the hand-over, the game is asked whether they have it (HAS_PED_GOT_WEAPON). Only when the game says yes do you get a notice, do they know it's theirs to draw and use, and do the dashboard's weapon fields fill in.
  - If the give can't be made or the game says no, the hand-over stays on ViceNet's ledger as before, and the log says why.
  - **Kept across spawns:** a persistent person or companion keeps the gun. It's saved in given_weapons.json in the save chain. Whenever they show up as a new game ped (spawned again, a new session, a visit), they get it back after 5 s. If they drop it (DropGun) or give it back to you, it's forgotten.
  - **The game's weapon names count:** "Kozlov KZ-59" or "Duke 556" counts as a weapon, not only words like "gun" or "rifle".
  - **ShowWeapon (new action):** they draw their gun for about 8 s, then put it away. It does nothing if they have no gun.
  - **Giving one back:** an NPC handing you a holstered gun draws it first, then drops it at your feet, so you can pick it up for real. Before, only a gun already in their hand dropped.
  - **When there's no task token:** your patched vise-menu falls back to the inventory's weapon transaction. ViceNet's own path doesn't have that fallback. It retries a missing token for about 4 s, then leaves the hand-over on the ledger.

## 2.1.2

- **Crossing into another county, town or district is an event.** Each crossing is an event for the people around you. A companion with you knows where you are, down to the district, town and county.
  - **county_change:** you crossed from one county into another, for example Vice-Dale County into Kelly County.
  - **area_change:** you left one town or city for another: Vice City, Vice Beach, Port Gellhorn, Capri, the Leonida Keys and so on. Leaving Vice City, crossing open country and reaching Port Gellhorn counts as one change: "left Vice City, now in Port Gellhorn".
  - **district_change:** you moved between districts, for example Downtown into Little Cuba, Ocean Beach into Washington Beach, or one key to another.
  - A companion with you says something when you change county or town. That happens at most once in 3 minutes, and not during a police chase.
  - A crossing counts after 15 s, so driving along a border doesn't flicker. Nothing fires at game start, indoors, or while you're dead or arrested.
  - Two settings on the dashboard (Settings, World events), both on by default: area events, and companions speaking up.
- **Where the names come from:** towns and districts come from the place data ViceNet already uses for locations. Where that data names no district in Vice City or Vice Beach, the game's own district points fill it in. Counties come from the county lines in the lore pack (world_knowledge\\counties). The lore pack itself marks these as proposed, not confirmed. Countryside the place data puts in a county uses that county. A town the lore pack doesn't place in a county fires no county event: Key Lento, Southwind, Emerald Springs, Peregrine Bay, Buckskin, Moreau, Yorktown, Buck Creek and Wild Hog Point. You can add them to the county files.

## 2.1.1

- **Losing the cops is an event, and a companion reacts.** The stars dropping to zero without an arrest or death is now the event wanted_lost. A companion with you reacts right away: relief, a laugh, adrenaline, a jab at your driving.
- **Companions know when you're laying low.** You're still wanted but there's been no cop within 90 m and nobody of theirs on you for 12 s: the police are searching the area and you're hiding inside it. That's the event laying_low, once per chase. While it lasts, companions are told so: keep your voice down, watch for patrol cars and helicopters, the stars go away if you stay out of sight.
- **All the car's seats fill first.** Each companion used to pick a seat by their place among all companions. One already sitting in the car pushed the others one seat along, so the rear left stayed empty and someone ended up on the side of the car. Now they fill the free seats in order: front passenger, rear left, rear right, then any others. Only when every seat is taken does anyone stay outside.
- **Builds that keep VISE outside a bin folder (Vodka and other forks).** install.bat now finds VISE (vise_core.dll) in the build folder itself, its bin folder, or a fork folder (vodka\bin, vodka, larp\bin, minixs\bin, jaxe\bin, dilih\bin). It installs into the plugins folder next to VISE (vise.ini's plugins_dir when that's set) and spots the running game from that folder. install-whisper.bat finds either layout too. INSTALL.txt and the README now say where ViceNet goes in plain terms: the plugins folder next to vise_core.dll (in most builds now that's <build folder>\plugins, in others bin\plugins), and their install-by-hand steps copy into that folder. ViceNet itself already worked from any plugins folder.

## 2.1

- **Fixed: your companions didn't show up near you when you started the game.** At startup, bringing them in failed for every one of them ("spawn failed: unknown"). ViceHook's spawner said yes but the person wasn't there yet when ViceNet looked, and nobody tried again.
  - ViceNet.asi now keeps looking for the new person at the spot (within 8 m, was 4 m) every frame for up to 4 s before calling it a failure.
  - Any companion who still couldn't be brought in is tried again: 4 more rounds, 10 s apart.

- **Fixed: a companion riding in a car couldn't bring a friend.** BringFriend was only offered to someone on foot. Elena was in the car with you, so she didn't have it: she said Amber was coming, but nothing happened. Now your companions have it in a car too. The friend drives over and joins you as a companion. Other NPCs still need to be on foot.

- **BringFriend can call someone they already know, or make a new friend.** Companions (and NPCs) are now told the action does both. Name one of their contacts or friends and that person comes over by car, the way a visit does, and joins whoever called them. Brought by your companion, they become your companion too. Any other name, or none, brings a new friend of the kind asked for. Companions are told plainly that this includes friends of theirs you've never met: they name and describe one, and that person really comes. They're also told to use the action rather than just saying someone's coming.

(2.1 also includes what was prepared as 2.0.96:)

- **BringFriend: once every 5 minutes per person.** Someone who just used it isn't offered it again for 5 minutes, and a second call in that time is skipped.
- **They phone the friend.** The one calling (an NPC or a companion) gets their phone out: the stand_cellphone animation for 8 s, on foot only. It's the one the game plays for men and women alike.
- **The friend arrives by car, gets out, and follows whoever called them.**
  - **Outside:** the friend starts out of sight on a road about 150 m off. Their car is brought to them, and they drive over, park in front, get out and walk up. From then on they follow the one who called them. With no car to be had, they walk over.
  - **Inside a building:** they start out of sight 60-75 m off on foot and come over, running while they're far. Then they follow.
  - **A friend you already know who isn't nearby:** they come the way a visit does, by car, and follow the one who called them once they've arrived.

## 2.0.95

- **Fixed: Dana said she was coming, but nothing happened.** Your log showed "phone action VisitPlayer not allowed now". Dana is still down as your companion, but she wasn't anywhere near you, and companions were never allowed VisitPlayer, MeetPlayer, PickUpPlayer or GroupMeet. She wrote "we're pulling up" and the action was thrown away. Now a companion who isn't with you (not in the world, or more than 150 m away) can use those actions, so she comes over.
- **The "overused words" memories are a setting, off by default.** These are the memories ViceNet gave everyone nearby when three or more people used the same word within 30 minutes ("say it your own way"). Dashboard toggle: "Overused words go into everyone's memory" (Notices & phone). With it off, the ones already stored are removed once, the first time someone speaks. The short note about such words in their instructions stays either way.

## 2.0.94

- **My Group is always in the F3 text box while you have a companion.** That's one or more, wherever they are, so Down gives you Teleport All and Dismiss All at any time. A line said to My Group still only reaches the companions near you.
- **BringFriend: the friend follows the person who brought them, not you.** BringFriend is its own action, and any NPC (companions included) can use it in person. The friend walks over and stays with them, following them around (ViceNet_FriendFollowPackage, up to 45 minutes). They no longer become your companion just because the one who brought them did.
  - Only a friend brought by someone who's already your companion joins you as a companion, right away.
  - The same applies to the "bring" option of VisitPlayer, PickUpPlayer and GroupMeet: the friend comes along and sticks with their friend.

## 2.0.93

- **People you talk to turn round to you, the way they do when you point a gun at them.** 2.0.90 only turned their heads, which you could barely see. Now anyone on their feet, walking or standing, turns their body to face you and looks at you as soon as you speak to them. While you keep talking within 10 m, they keep facing you.
  - When the talk is over (20 s without a line), someone who was walking sets off again. Someone who was standing about stays where they are.
  - People sitting, lying, in a scenario (leaning, working) or in a car keep what they're doing and turn their head.
  - Your companions are unchanged.

## 2.0.92

- **Fixed: lag spikes from a visit that kept spawning.** In your 22:34 log, Elena Cruz's visit failed to bring her in about every 11 s with "spawn failed (unknown)", and each try came with a game hitch. ViceHook's spawner reported success but handed back no entity, so ViceNet took it as a failure and tried again: on foot, in her car, as a passer-by, every time. People and cars piled up that never got used.
  - ViceNet.asi now looks for the new person or car of that model at the spawn point when ViceHook returns no entity, and uses that one. For people, anyone who was already standing there doesn't count.
  - A visit that can't bring someone in now waits longer between tries: 10 s, then 20, 40, 80, up to 2 minutes. It still never gives up.
  - Making the group chat itself wasn't the cause: the visit happened to be retrying at the same time.
- **TALK (F) is back to opening the text box, and what it does is now your choice.** 2.0.91 changed what F does without asking; that's undone. A new setting, "TALK prompt (F) does", is on the dashboard next to the TALK prompt switch, and on the game's ViceNet settings page (World tab, "TALK (F) Does"). It has two options:
  - **Open the text box (default):** as before 2.0.91, the text box opens with that person picked.
  - **Pick them for voice chat:** no text box. Your spoken lines (push-to-talk) go to them while they're within talking range and the conversation keeps going (2 minutes without a word ends it). A short tip shows who you're talking to.
  - Every existing setting starts on "Open the text box".

## 2.0.91

- **Fixed: two cars, one inside the other, when someone gets their car.** Your 21:58 log showed the cause. The spawner answered "failed" without a reason while the car had in fact been made. ViceNet then tried another spot, and a basic car after that, so a second car appeared where the first already stood.
  - ViceNet.asi now checks for a car of that model at the spawn point before calling it a failure.
  - ViceNet.exe only tries again elsewhere when the failure says nothing was made (busy, refused, model not loaded). Any other failure stops there, and a car that turns up is noted as theirs, so the next "get your car" uses it.
- **Fixed: a companion in your car kept trying to get out.** Kim had said she'd give you a ride in her car (GiveRide), but her car couldn't be brought. Once she sat in your car, the ride kept telling her to get out and go to her own car every 8 s, and the seat code put her back each time. Now a ride ends as soon as its driver is riding in your car with you, and GiveRide isn't offered while they already are.
- **The text box opens only with its key.** Pressing the game's TALK prompt used to open the text box, and so did a stray press the game reported while someone was answering, which is why it popped up on its own. Now TALK makes that person the one you're talking to, so what you say or type next goes to them, and shows a short tip. Yes/no questions from people ("X wants to throw hands with Y") use the game's choice notice instead of opening the text box. The dashboard toggle "TALK also opens the text box" (off by default) brings the old behaviour back.
- **Fixed: their car spawned indoors.** In a lobby or another interior, with no road answering, the car went "a little way off them", which was inside the building. Now no car is put there. They say their car can only be brought round once you're out on the street, and on a street it's brought to the road as usual.

## 2.0.90

- **Gas stops, repairs and resprays are events.** ViceNet.asi now reads your car's fuel level, engine and body health, and its paint. It reads the car you're in, or the last one while you're within 25 m of it, so getting out at the pump counts. When those numbers go up, people around you (companions first) get an event:
  - **Gas stop:** the tank goes up by 8% or more, e.g. "Jason just stopped for gas and filled up their Rebla GTS (from 23% to 98%)".
  - **Repair:** engine or body health jumps up.
  - **Respray:** the paint changes. With a repair at the same time it's a body-shop fix-up. If the wanted level dropped as it happened, they know the respray shook off the cops.
  - The fuel and paint reads use natives from VISE's research for this build. Each one is used only if the game has it.
  - Dashboard toggle: "Gas stops, repairs and resprays are events". The events are on the event bus as car_refueled, car_repaired and car_resprayed.
- **What everyone is wearing.**
  - People within 15 m of someone see what that person has on: their kept outfit, else their Vision clothing description. This covers "People around", "right next to you" and the list of who's with you, so companions know each other's outfits.
  - **You:** the Vision model reads what you're wearing from a screenshot, with you in the middle of the frame. It reads once per outfit: when the game says your outfit changed and you've stood in it a few seconds, on foot and not fighting. Everyone near you is told. Dashboard toggle: "People know what you're wearing (Vision)".
- **"You can go home" ends a companion.** "Go home", "head out", "you're free to go", "I don't need you anymore", "that's all for today", "catch you later" and the like are now understood as letting them go (StopFollowing). "Let's go home" is still going somewhere together.
- **Strangers stopped opening with "You always walk up to people like that?".** It was one example in the first-meeting instruction, and the model repeated it. The instruction no longer has quotable examples. Each first conversation gets one approach picked at random from ten, described rather than quoted. Commenting on how you came up to them is now ruled out.
- **One car when someone leaves, and the right one.**
  - Two requests for the same person's car at the same moment (being let go and "leaving by car", a visit and a ride) each spawned one. Now the second waits for the first and uses the car it got.
  - A spawn that didn't answer in time used to try another spot, which made a second car. Now it doesn't, and if the late car turns up it's noted as theirs.
  - "Their car, right here" only takes an empty car of their model within 12 m (was 30 m), so a stranger's parked car of the same model isn't taken.
- **Cellerica people know what Cellerica is.** Anyone whose ped model or job ties them to Cellerica (executive, recruit, member, mansion resident, security, bartender, tour guide) is told what the game shows about it: the Cellerica Center, its mansion, its staff and following, and its branded athletic wear. They're told to talk about it like insiders and not to invent official facts. Everyone else knows about it when it comes up (world knowledge). Only what the game's own models, clothing and map show is used, nothing invented.
- **People you talk to carry on with what they were doing.** Walkers used to be stopped and turned to face you, and afterwards they only wandered. Now nobody is stopped: walkers keep walking, people standing about or sitting stay as they are, and everyone turns their head to you while talking. Only StandUp has someone stop, face you and stay with you.

## 2.0.89

- **AI on/off switch.** It's at the very top of the dashboard, under the connection status, on every page, and first on the Talk tab of the game's ViceNet settings page ("AI On"). Off: ViceNet makes no AI calls at all: no talk, texts, Game Master, memories, voices or speech recognition. Your people, chats and settings stay. Things you click on the dashboard (tests, bio generation) still work. A short notice confirms each change in game.
- **F10 no longer opens ViceNet's settings page.** It's off VISE's shared Mods page. It opens only with ViceNet's own key (F5 by default) or Up in the text box.
- **One notice per action.** Many actions put up their own notice and then their result line was shown as a second one. Now the result line only shows when the action didn't announce itself, and the same words twice within 8 s are shown once. This applies to AI actions, the companion menu and the F3 options.
- **Phone animation on F2 is on by default.** Since 2.0.86 it's the right animation (stand_cellphone), so existing settings are switched on once too.
- **Manage companions is off by default.** Existing settings are switched off once. Turn it back on in Settings or on the game's settings page.
- **Companions take their seat instead of walking into the car.** Once you're sitting in the car and a companion gets within about 2.6 m of their door, or 3.4 m of the car on any side, they're put straight into their seat. No door animation, so they can't get stuck walking into the side of the car. Further away, they still walk to their door first.
- **My Group options: Dismiss All and Teleport All.** In the F3 text box, pick My Group and press Down. Dismiss All lets every companion go. Teleport All brings every companion to you: into free seats if you're in a vehicle, otherwise onto your path just behind you. It also ends any Wait Here. My Group now also shows when a companion is out of earshot, so you can bring them back. The F3 options no longer show a second notice either.
- **A teleport doesn't hurt.** When ViceNet teleports someone (a companion into your car or aboard, onto your trail, back to you after a respawn, a visitor put in their car), anything that happens in the next 8 s isn't damage. Knocks, "hit by a car" and knockdowns are kept out of fights, memories and events, and health they lose then is put back (SET_ENTITY_HEALTH, VISE-verified).

## 2.0.88

- **The corner-menu option is now for companions only, and only up close.** It used to show PERSIST (then MANAGE) on everyone you faced. In crowds the game's interaction group was torn down and rebuilt each time you turned to someone new, which caused stutter and lag. Now nobody but your companions gets it, and only when you stand right next to one and face them (2.5 m by default; dashboard: "Manage: how close (m)"). It stays on the same companion instead of jumping between people. **PERSIST is gone.** People still become persistent through conversation, or with "Make persistent" on the dashboard.
- **New companion options.** MANAGE opens two pages of four, since the game's group holds four:
  - **Page 1:** **Fix Follow**, **Fix Combat**, **Wait Here / Follow**, **More**.
    - Fix Follow clears whatever they were stuck in (a side job, waiting, being lost or stuck), puts them back in your group and restarts the follow.
    - Fix Combat resets their fight state. If someone is fighting you, they go for that person. If nobody is, they come back to you.
  - **Page 2:** **Follow in Car**, **Follow on Foot**, **Give Gun**, **Remove Companion**.
    - Give Gun arms them with the game's police-officer loadout through `_GIVE_WEAPON_COLLECTION_TO_PED`, which VISE 0.5 verified for this build. It's the only loadout name known so far, so you can't choose the gun. Not tested in game yet.
- **Fixed: NPCs said it was raining when it wasn't.** ViceNet named the weather from the game's weather *type*, such as "Showers, Thin Clouds", or the type it was changing from. Those types don't mean rain is falling where you are. ViceNet.asi now also reads the game's actual rain level (GET_RAIN_LEVEL) and how far the weather change has got (GET_CURR_WEATHER_STATE), both VISE-verified. A "showers" type with no rain falling is described as dry, and NPCs are told plainly that it's not raining. A shower that's only coming is described as "rain possible later". A weather change only counts once it has held for 20 s, so weather comments follow rain that actually starts or stops.
- **Emote names corrected (thanks to your check against the runtime names).** 17 scenarios were mislabelled:
  - The "Stand Cellphone" #2, (Male) and Gang Vibe entries, the two "Lying Ground Facedown Cellphone" entries and two "Generic (Male)" entries are really pull-up bars, curls, squats, a plank, push-ups and cable crossovers. They are renamed and moved to Workout, so ViceNet no longer picks them when someone should use their phone.
  - The browse, golf, pill-bagging and dps_ lean/sit/stand entries now carry their runtime names.
  - Five unnamed beach-chair scenarios are now named.
  - stand_cellphone (0xA98783F1) is labelled as such.

## 2.0.87

- **ViceNet's settings page in the game has its own key (F5 by default).** Until now it only opened from VISE's shared Mods page (F10 / LB + RB), or with Up in the text box. Press the key to open the page (Talk, Companions, World), and press it again to close it. Change the key on the dashboard (Settings → Keys → "ViceNet menu", and in the setup wizard's key step) or in game (F3 → Settings → "Key: ViceNet menu"). It doesn't work while you're typing. Without VISE's UI kit, the key shows a short notice instead. The page is still listed on the Mods page too. Existing settings get F5 unless you'd already set a key. If F5 clashes with something in your game or another mod, pick another key.

## 2.0.86

Uses VISE 0.5.0's new features (not the phone ones). Needs VISE 0.5.0 for the first two items; on an older VISE they fall back to what 2.0.85 did.

- **Voices come from where the person stands (VISE spatial audio).** Each line an NPC says is now played by VISE's `vise.audio.play_at` at that person's position, and the sound follows them while they talk. The listener is the game camera, so a voice gets quieter with distance and pans as you turn. Shouts carry farther (about 70 m) and whispers less (about 8 m). Normal speech fades out at about 40 m. Phone calls and the narrator still play the old way, as do all voices if VISE's audio isn't available. Dashboard toggle: "NPC voices come from the speaker in the game (VISE 0.5 spatial audio)". Known limit: VISE's sounds keep playing while the game is paused.
- **Meet-ups get their own temporary map blip instead of your GPS waypoint.** When someone sets up a meet with you somewhere else, one person or a group chat's meet-up, a yellow blip goes on the map at the place. It's labelled with who, where and when, using VISE 0.5's free-text blip labels. A card with the details (where, who, when, the plan) shows when it goes up. People meeting at the same place share one blip. The blip disappears by itself when the meet is over: you met, it was cancelled, or it expired. Your waypoint is left alone. If the game or VISE refuses the blip, the waypoint is set as before and the older ViceNet meetup icons come back. Dashboard toggle: "Meet-ups get their own map blip" (next to the waypoint setting).
- **People know what they're wearing.** A persistent NPC whose outfit was kept (2.0.85's fix) is now told in every conversation what they have on, from the kept outfit's description. They're no longer also told their old spawn-time clothing, which could disagree.
- **Fixed: opening the ViceNet phone made the player throw both arms up.** The phone animation fell back to scenario 0x924F0761, which in this build is a pull-up bar (prop_pullupbar_pullup_205cm), not "Stand Cellphone". It now falls back to stand_cellphone (0xA98783F1), and the emote list names 0x924F0761 correctly. Found and tested by you: the player now holds the phone.
- **Looked at, not used:** VISE 0.5's spawn interception (`vise.spawn.*`) filters spawns that go through the game's or VISE's create calls (allow, block, or swap a model). It doesn't make ViceNet's own spawning better, because ViceNet already picks its models. Another mod's model randomizer that uses it could swap a persistent person's model when they're respawned, so look there if someone comes back looking different. `_ADD_CASH` isn't used because no ViceNet action hands you money. `mission_flag()` isn't used yet: pausing people during missions needs testing first.

## 2.0.85

- **Fixed: outfits, car looks, weapon checks and interior lookups never got their answer.** ViceNet.asi answered the OUTFIT, VLOOK, HASWPN and INTERIOR requests, but ViceNet.exe only passed answers through for a fixed list of reply types, and those four weren't on it. So every request timed out after 3 s. Outfit capture then paused itself for 10 minutes with "outfit keys can't be read in this game build right now". Car looks, the weapon check and interior lookups failed silently. Found and tested by you on 2.0.81: with the four added, the log shows "outfit kept" and people's own cars being picked up. A new test checks that every reply type the plugin sends is passed through, so this can't happen again unnoticed.
  - What this brings back, now that the answers arrive: persistent people keep their look across respawns (2.0.67), people's cars are recorded with their real parts and paint, and the dashboard's Outfit and "In the game" car lines fill in (2.0.68).

## 2.0.84

- **Companions get on your boat.** A boat has no door to walk to, and getting aboard from the dock or the water didn't work for them. Once you're aboard a boat, helicopter or plane, your companions are put straight into its free seats, wherever they are. Anyone who doesn't fit stays where they are.
- **People walking over to someone stop next to them.** Since 2.0.75, walking over used the game's route planner, which doesn't stop short of a person, so they walked right into them. Now:
  - From 6 m out they switch to the plain go-to, which stops 2 m away.
  - At 2 m they're stopped and turned to face the person.
  - Someone following a person (the follow package) does the same, and stands by them within 2.5 m.
- **Companions fight everyone hostile to you, not one person the AI picked.** AttackPerson and FightAlongsidePlayer aren't offered to companions any more. Choosing one sent a companion after one particular person, sometimes someone who wasn't a threat. Their fight behaviour (since 2.0.72, wider in 2.0.74) already takes on whoever is fighting you or your companions, whoever you're shooting at, and anyone armed and hostile to you. It picks a new target every 6 s while the fight lasts. Turning "Companions join your fights" off means they don't fight at all, apart from bodyguards.

## 2.0.83

- **Your car against the neighbourhood.** People near you (40 m) who aren't with you now weigh your car against where you are. This holds while you're in it, and for 3 minutes after you get out within 60 m of it:
  - **A supercar or sports car in a poor area** (Key Lento, Little Cuba, Crosstown...): rare and the talk of the block. People are impressed, curious or jealous, and some figure you for a dealer, a baller or a mark.
  - **The same car in a middle-class area:** flashy, and people notice.
  - **A beater or a wreck in a rich area** (Belville, Starfish Island, Washington Beach...): out of place. People look down on it and on whoever drives it.

  Key Lento now counts as a poor area and Belville as a rich one (they were both "middle").
- **Companions stop nagging about your driving.** After you get in, your companions may say something about your speed or a red light once or twice. After that the red-light and speeding reactions stop for the rest of the ride. Your companions are also told they've said their piece and not to bring the speed or the lights up again. Crashes, near misses and the cops still get a reaction. The count starts over each time you get in a car.

## 2.0.82

- **Dashboard translation works for every language.** Your log showed French, Portuguese and Spanish all failing the same way ("the reply wasn't a JSON object"). Two causes:
  - **The Dashboard's own AI log was being translated.** The Dashboard's "Recent API requests" table shows the AI's replies, including the translation replies themselves. Those JSON replies got sent off for translation, and then their translations did too, so the batches grew into huge nested JSON that never finished. Raw data is no longer translated: JSON, model names, file names, lines of AI output, and the requests and errors tables.
  - **Empty replies:** your translation model sometimes used up its whole token budget and returned nothing, which lost the whole batch. Batches are now 12 strings, up to 6 run at once, and a batch with an empty or broken reply is split in two and tried again, down to single strings.

  Every one of the 15 languages goes through the same path. Translations already saved (`i18n\es.json`, `fr.json`, `pt.json`) are kept.

## 2.0.81

- **Hurt people don't text.** Someone too hurt to be on their phone doesn't reply to your texts, doesn't text you first, doesn't post in group chats, and a companion's phone call becomes muttering to themselves. "Too hurt" means downed or dying, more than half their health gone, or badly hurt in a fight in the last few minutes. Someone out of the game's range isn't judged hurt. A text they didn't answer gets answered when you text them again.
- **Companions put in your car stay in it.** A companion who had fallen far behind was put in a free seat. In the same pass, the boarding code still had them down as on foot, so it walked them to "their" door: they opened it and got out, at speed too, which hurt or killed them, and then tried to get back in. Now the pass ends once they're seated, and nobody already sitting in your car is ever sent to a door or told to get in again.

## 2.0.80

- **More GTA in the women (and the gossip).** Women carry sexual undertones in how they talk, by age:
  - 18 to 34: teasing, innuendo, provocative comments, flirting to get what they want.
  - 35 to 49: frank and knowing (a dirty joke, a story about an ex or a wild night).
  - 50 and over: dry and unshockable, with a startlingly frank remark now and then.

  Their seeded traits (flirtatious, sexual) lean that way by the same ages.
  - **Nightlife and party types** (bartenders, dancers, promoters, models, club people, anyone party-loving) treat hookups, sex stories and who's sleeping with or cheating on who as everyday talk. Young men flirt, brag and gossip about it too.
  - **Traits still steer it:** someone chaste and restrained keeps it to the odd remark. Police on duty get the mildest version.
  - **Adults only:** nobody under 18 gets any of it.
  - This goes into each person's profile in dialogue and in Game Master scenes, so it also shapes NPC-to-NPC talk.
- **People who aren't walking stay as they are when you talk to them.** Anyone standing still, sitting or busy turns their head to you and talks from where they are. Before, a "face" turned them round, and with the conversation package off every line did. Only someone walking stops and turns to you, plus people fighting and your companions.
  - **StandUp** is now how someone gets up, drops what they're doing and turns to face you. Anyone who isn't a companion and isn't in a car can choose it. From then on the conversation turns them to face you too.
- **Companions through doors and between rooms.** They use the game's route planner, which goes through doors, from 4 m away in three cases:
  - you're on the other side of a wall or door from them (no line of sight);
  - you're in another interior than they are;
  - you're both inside anywhere.

  Before, they used the follow task, which steers in a straight line at a spot next to you, until 12 m. It walked them into the wall beside the door.

## 2.0.79

- **Fixed: garbled HUD after a contact's picture came up.** Once a number was shared, the phone, subtitles and text box drew as smeared blocks with no backgrounds. In this VISE build, loading a picture (`vise.ui.draw_image`) broke its font texture, so every letter and box drew bits of the portrait. ViceNet no longer loads pictures into the game's frame. Contacts get a round placeholder there; it showed nothing before, because pictures with height 0 drew 0 pixels tall. Portraits still show in the game's own notification cards, which load pictures their own way. ViceNet's fonts now come in a fixed set of sizes, because every new size made VISE rebuild that texture. If the HUD is still garbled from before, restarting the game clears it.
- **No more "?" in the game's frame.** VISE's font has Latin-1 characters only, so "…" (at the end of a cut-off line), curly quotes, dashes and arrows drew as "?". They're replaced with plain equivalents. Accented letters (Spanish, French, Portuguese...) are in Latin-1 and draw fine. Scripts beyond Latin-1 (Russian, Chinese, Japanese, Korean, Hindi, Arabic, Turkish ğ/ş, Vietnamese) still draw as "?" in the game's frame. The dashboard isn't affected.
- **HUD text size:** a little smaller than 2.0.78, which overflowed the phone (the hint line ran past its edge). Fonts now go straight to drawing and measuring, so widths are right from the first frame.

## 2.0.78

- **Meeting up picks up from your texts.** Marisol texted you to come by her office in Ocean Beach about a valuation, and in person she said nothing about it. The conversation in person never saw the texts. Now, when someone you texted with in the last 3 hours is with you (within 30 m), they get those texts (the last 8). When you're meeting because of them, they're told the meeting's place and plan, and that the texts are the reason you're both there. Visits, rides and meetups arranged by text all work this way. What happened in person was already noted in the text thread.
- **Dashboard translation works.** Your log shows every batch failing ("the reply wasn't 36 strings"). Each batch was 40 strings in one JSON array, and a single missing or merged line threw the whole batch away. On top of that, the dashboard then kept that text in English for the rest of the visit. Now:
  - batches are 20 numbered strings, and whatever comes back is kept;
  - up to 4 batches run at once;
  - text that didn't come back is asked for again (3 tries) before it stays English for that visit.
  Translations already saved in `i18n\es.json` are used as they are.
- **The HUD in the game's frame is the right size and crisp again.** Text was a quarter smaller than in the overlay window: the overlay's sizes are the height of the letters, while VISE's font size is the whole line, which is about a third more. Sizes are now converted. "Bold" text was drawn twice a fraction of a pixel apart (that's how the overlay makes it bold), which blurred it; it's now drawn once. Text and boxes are placed on whole pixels.

## 2.0.77

- **ViceNet's HUD is drawn inside the game's frame: screenshots and streams show it.** Subtitles, overhead lines, the F3 text box, the F2 phone and ViceNet's own cards were drawn in a separate window on top of the game. Game capture (OBS, Game Bar) and in-game screenshots don't include other windows. Now the game-start script `scripts\vicenet_apps.luau` draws all of it on VISE's HUD layer, which VISE composites into the game's own frame, from the same draw list. The overlay window stays empty while that works and takes over again if it doesn't (the log says which: "ViceNet's HUD ... drawn inside the game's frame").
  - Pictures (avatars, badges) are copied into `scripts\vicenet_img\`, because VISE only loads files from under `scripts\`. Emoji aren't drawn in the game's frame.
  - Omnisight's screenshots now include ViceNet's HUD too.
- **One place for notices.** Texts used the help box at the top left; toasts, status lines ("listening", "thinking") and big messages each used other parts of the game's HUD. Every notice is now one of the game's notification cards. If those can't be shown, everything goes to the help box instead, and if that isn't available either, to ViceNet's own card. Choices and the interaction prompts beside you stay as they are.
- **NPCs know what car you're in, and whose it is.** Anyone riding with you or within 25 m now knows the make and model and what kind of car it is, so they can react to it:
  - **What kind:** ViceNet's own car list by model (supercar, beater, muscle car...), otherwise the game's vehicle class.
  - **Damage:** whether it's dented or smashed up.
  - **Stolen:** companions know when it's stolen (the game's stolen flag, or a carjack ViceNet saw). They're told it isn't yours and has no insurance or payments of yours on it, so they talk about it as a stolen car (the heat, the cops, ditching it) instead of your insurance going up. Anyone who saw you take it knows too.
  - **Strangers:** someone who doesn't know whose car it is is told not to assume it's yours.
  - There's no "registered to" check plugins can read, so "not stolen" is the closest there is to "your own car".
- **Asking someone for their number works.** GiveContactToPlayer wasn't even offered to the AI until you'd each said three lines and numbers had come up. So when you asked straight out ("let me get your number": Arjun Diaz at 12:42, Brooke Price at 12:52), they could only turn you down out loud. Now asking is enough for it to be offered, and they decide in character: someone you know and get on with gives it, a stranger might not. When they say yes, they're told to pick the action too, so you actually get the number. A contact shows up in the phone's Messages list with an empty chat. The in-game menu's "Get Contact" (fixed in 2.0.76) gives it directly.

## 2.0.76

- **Languages.** One setting, in step 1 of the Setup Wizard and at the top of the Dashboard page. The 15 languages are English, Spanish, Portuguese, French, German, Italian, Russian, Simplified Chinese, Japanese, Korean, Hindi, Arabic, Turkish, Indonesian and Vietnamese.
  - **What NPCs say:** dialogue, reactions, texts and group texts, thoughts, Game Master scenes, narration, diaries and the speech-style pass are written in the chosen language. A line asking for it is added at the end of those AI requests, so the cached part of the prompt before it doesn't change.
  - **The dashboard:** machine-translated by your "meta" AI role. Each piece of text is translated once, the first time it's shown, and kept in `plugins\ViceNet\i18n\<code>.json`. You can edit that file to correct a translation; your corrections are kept. Numbers are taken out before translating, so a changing count or clock needs no new translation. Pages of raw data (Live Feed, AI Requests, Log, Event Bus, Prompts, Memory...) aren't translated, so logs cost nothing to translate. Arabic switches the page to right-to-left.
  - **ViceNet's text in the game:** notices, plus the phone's titles, hints, buttons and notes, use the same translations. A piece of text shows in English until its translation is in, then the screen redraws. Names, contacts and messages aren't touched.
  - **Speech-to-text and voices follow the setting:** the speech-to-text language, Qwen3-TTS's language (its 10 languages, otherwise Auto) and Gemini TTS's language code. In the wizard, local Whisper installs the multilingual model for any language other than English. The English-only model it used before wouldn't understand other languages. That button also passed a wrong model name (`base.en` instead of `ggml-base.en.bin`), which made the download fail; fixed.
  - Limits: how well a voice speaks another language depends on the TTS engine and the voice. Text in the game uses the game's font; non-Latin scripts (Chinese, Japanese, Korean, Hindi, Arabic) may not have glyphs there. That hasn't been checked in the game.
- **NPCs keep the voice they were first heard in** (new setting "Everyone keeps the voice they were first heard in", on). Being made persistent moved their record to a new key, which dropped their voice match and design, and their new bio then got them another voice. Now the first voice someone speaks with (per TTS engine) stays theirs, including when they become persistent. If that voice stops working, for example because it was deleted from your account, a new one is picked. A voice you set yourself always wins.
  - New setting "New voice when someone becomes persistent" (off): on, their voice is picked again from their new bio when they become persistent.
- **Companions drop the fight when you get in a car.** You in a car, or them in one, ends their fight at once, at any distance, and they come along. Nobody sitting in a car (yours or theirs) reacts to the threats around them, because the game's combat AI would have them climb out to fight. Their own reactions come back 3 s after you're both out. FightAlongsidePlayer isn't offered to anyone in a car, and not to a companion while you're in one.
- **"Get Contact" from the in-game menu works.** The menu's Get Contact went straight to the action with the AI's checks ("no real conversation yet, or nobody brought up numbers"), so it was always skipped. Your 12:19 and 12:21 attempts with Isaiah Coleman show this. Picking it from the menu now gives you the number, before or after they're persistent, and they show up in your phone contacts. The same goes for the other options in that menu. When the AI chooses the action itself, it still has the checks.

## 2.0.75

- **Companions on foot go around things more often.** Before, they followed you on the follow task the whole time. That task steers straight at their spot next to you, so they could stay pressed against a wall, a fence or a car. The game's route planner only took over after they had stood still for 2 s. Now:
  - **More than 12 m from you:** the route planner takes them the whole way, around buildings, fences and cars and up and down stairs. Within 8 m they switch back to the follow task.
  - **Stuck detection:** they also count as stuck when they haven't got a metre closer in 3 s. This catches someone sliding along a fence, who was still moving and so wasn't detected before. Being stuck first tries a climb or vault, then the route planner.
- **Other people walking somewhere use the route planner too:** walking over to someone (approach), the follow package, and walking to a place on foot (goto). They fall back to the old tasks if the game doesn't offer the route planner.
- **Companions who fall far behind are brought to you** (new setting "Companions who fall behind are brought to you beyond (m)": 75 by default, 30 at least, 0 = never). Since 2.0.55 there was no catch-up at all, so a stuck or lost companion stayed stuck. Now a companion further away than that distance is brought to you:
  - **You're in a car:** into a free seat of your car.
  - **You're on foot:** onto a spot of the path you just walked or drove, 14 to 45 m behind you (ground you were on, so not inside a wall). They walk up from there.
  It doesn't happen while they're fighting, while they're sitting in a car of their own (they get out first), or while you're down. It happens at most every 10 s per companion.

## 2.0.74

- **Companions catch up with you after you're busted or wasted.** Once the game has put you back at the police station or hospital and you're standing there (alive, not being arrested, in the same spot for 4 s), every follower and bodyguard is brought to you. It uses the same routine as loading into the game: placed nearby, then they walk up and carry on following or guarding. Companions who died stay dead. Nothing happens if the game didn't move you at least 100 m.
- **Companions join fights in more situations.** Your 11:04 session showed the gap. You were the one attacking, and the people you attacked fled instead of fighting you. The fight-join only looked for people fighting you, so it found nobody. Your companions now also go for:
  - people fighting one of your companions;
  - people who hurt you and are still fighting;
  - the person you're shooting at (you aiming at them while firing);
  - danger nearby: someone armed, hostile to you by the game's own relationship (dislike or hate), and fighting or shooting.
  People fighting you directly still come first.
- **Companions stay in the fight.** In the same session Christine (your bodyguard) cowered and then quit following mid-fight. While "Companions join your fights" is on, a companion in a fight now:
  - can't pick Cower, Flee, HandsUp or StopFollowing;
  - is told in the prompt that they're on your side and don't walk out on you mid-fight.
  If you run one of those actions yourself from the dashboard, it still works.
- **Giving yourself a contact from the dashboard works.** Running GiveContactToPlayer (or ShareNumber) from the Actions page went through the same checks as the AI's choice ("no real conversation yet"), so it was skipped. Your log shows that at 11:05:38 with Christine Carter. Running it from the dashboard now gives the number, and the person shows up in your phone contacts. The AI's own use still has the checks.

## 2.0.73

- **Your companions can't call the police on you.** Followers and bodyguards can no longer use CallPolice. A cop who is your companion can no longer use RaiseWantedLevel either. The block is in the action code itself, so it holds even if your actions folder still has older rules. If someone starts a call and becomes your companion before it goes through (6–30 s), they hang up and you get no star.
  - What this doesn't cover: the game's own witness system (a passer-by who sees a crime and reports it) is the game's AI, not a ViceNet action. ViceNet has no verified native in this build to switch that off for one person, so it isn't changed.

## 2.0.72

This release also contains 2.0.71 (below), which was never released on its own.

- **Companions come with you when you leave a fight.** Before, a companion who was fighting was skipped by the follow and car code, so when you ran or drove off they stayed and fought on where it started. Now, once you're no longer in a fight yourself and you're 40 m away (or 12 m away in a car), they drop the fight and come to you. For 12 s they ignore the threats around them, otherwise the game's combat AI pulls them straight back in. Then they react normally again.
- **No emotes in a fight.** A companion asked to "crouch" mid-shootout got a squat-rack workout scenario and stayed in it. No emote or scenario starts while that person is fighting, shooting or fleeing, while you are shooting, or while you're wanted and running.
- **All companions join your fights** (new setting "Companions join your fights", on by default). Before, only bodyguards fought; plain followers stood around. Now every companion on foot within 60 m takes on the nearest person who is fighting you, and picks a new target every 6 s while the fight lasts. Off: only bodyguards fight, as before.
- **Getting into your car: no more driver's-door carjack.** The first companion used to head for the driver's door while you were still getting in, pull you out and shuffle across. Now nobody gets in until you're sitting in the car. Each companion first walks to the door of their own seat (front passenger: the right side), and that is the door the game then uses.
- **You stay in the passenger seat if you lose the struggle for the wheel** (new setting "Stay in the seat if you lose the fight for the wheel", on by default). Riding as the passenger of one of ViceNet's people and pressing E starts the game's struggle for the wheel; losing it used to throw you out. Now you're put straight back in the seat you had. This only applies right after an E press in that car (within 20 s). It does not apply when you get out with F, when a crash throws you out, when the driver has left the wheel, when someone has taken your seat or when the car is more than 10 m away. It happens at most 3 times in 10 s.
  - Limit: the E and F keys are read from the keyboard. With a controller the struggle isn't detected, so the game's own outcome stands.

## 2.0.71

- **Prompt caching works.** In a 100-minute session only about 4% of the dialogue input came from cache (1% for Gemma, 7% for DeepSeek). Dialogue is about 60% of all input tokens. Two causes, both fixed:
  - **The models took turns on every line.** The dialogue role's two models alternated call by call, so neither saw the same character twice in a row. Now each character keeps one model of the list, picked from their name, so their prompt and history stay in that model's cache. The cast is still spread over the models. The setting is "One model per character" (on), under Settings > Framework.
  - **The shared rules weren't shared.** The rules that are the same for everyone (roleplay, how GTA people sound, the response format, tone, emotes, actions) came after text about the character, and two of them contained the character's name. So the identical start of the prompt was about 830 characters, too short for any provider to cache. Now these rules come first and never name the character: about 1,900 tokens, byte for byte the same for every NPC. Then comes "Who you are". Memories and quick bios are laid out the same way: instructions and answer format first, the person after.
  - **Edited prompts** keep their old layout. If you edited submodules/guidelines, the dialogue prompt now uses submodules/rules and submodules/voice instead, so copy your changes there.
- **Qwen3-TTS, an optional local voice engine that clones voices on your GPU.** It clones every person from their own reference recording, the same references Inworld and ElevenLabs use. There's no account, no cost per line and no voice limit (Inworld's plan stops at 100 custom voices, which your logs show you've hit).
  - **Install:** LLM Roles & Providers > Text-to-speech > Qwen3-TTS > Install. ViceNet downloads uv, which brings its own Python 3.12, then PyTorch built for your NVIDIA GPU and Qwen3-TTS, all into the ViceNet folder (several GB). The model (0.6B or 1.7B Base) downloads from Hugging Face on the first start.
  - **Running it:** a small local server (127.0.0.1) starts while Qwen3-TTS is the voice engine and stops with ViceNet.
  - **References:** each person's reference is up to 12 s of their recordings. Its transcript, which gives the best clone, is written once by your speech-to-text (the local Whisper). Without one, the speaker embedding alone is used.
  - **No reference yet:** someone without a reference speaks with a Windows voice until ViceNet has recorded a sample of theirs.
  - **Settings:** 0.6B (light) or 1.7B (better, more video memory), and the language. It needs an NVIDIA GPU and shares video memory with the game. It hasn't been tried in game yet.

## 2.0.70

- **Installs on any VIctory-based build (larp, Ignition or another), not only larp.** ViceNet itself never depended on larp, but install.bat did: it looked for larp.exe. Now:
  - **Finding the folder:** install.bat finds your build folder by VISE, i.e. the folder whose bin holds vise_core.dll. It looks next to where you extracted the zip, at the game if it's running (any program whose folder has VISE in it), in Desktop, Downloads, Documents and Games (and OneDrive), then at the top of each drive. Otherwise, drag the folder onto the window or paste its path. The build folder or its bin folder both work.
  - **"Close the game first"** now works whatever your build calls its game: any program running from the build's bin folder.
  - **Installing by hand:** INSTALL.txt and the README have an "install by hand" section. Copy the zip's bin onto your build's bin, or paste one Command Prompt or PowerShell line with your two folders filled in.
  - **The dashboard's checklist** and the voice recorder's messages no longer say "larp".

## 2.0.69

- **Companions get to you over and around things.** The follow task only steers toward a spot beside you. It doesn't take ladders or stairs to another level, and it can get stuck against a wall or a fence. Now:
  - **You're on another level** (more than 2.2 m up or down, e.g. you climbed a ladder or went up stairs): the game's route planner takes them to you. That's the navigation mesh, with its stairs, ladders and climb-overs.
  - **Stuck against something** (not moving for 2 s while more than 4 m from you): first they try to climb or vault what's in front of them, using the game's climb task. If nothing there can be climbed, nothing happens, and the route planner takes them around it.
  - **Back with you** (close, on the same level): the follow task again.
- **Crouching and cover.** When you're crouched or in cover and not moving, companions come in close to a spot beside you and crouch there. When you stand up or move on, they get up and follow.
  - **"In cover"** starts when you go into cover and lasts while you stay near that spot, including sliding along it and aiming from it.
  - **In a fight**, the game's own combat AI takes cover for them, as before.
  - **Not possible:** they can't sneak-walk with you (no native for crouched walking), and they can't attach to the wall the way you do (the put-into-cover native's arguments aren't known for this build). So they crouch beside you instead.

## 2.0.68

- **Bringing a friend: VisitPlayer, PickUpPlayer and GroupMeet.** All three take "bring":
  - **Someone you know, by name.** They come along unless they're already your companion, have any package on them, are on their way somewhere, or are dead. Then nobody comes, and the activity feed says why.
  - **Anyone else** ("one of my girlfriends", or a name nobody knows): a new person, as before.
  - **How they arrive:** on a visit or a meet-up, they walk in with whoever brought them. On a pick-up, they ride in the back seat, so the front stays yours.
  - **They become your companion** the moment the one who brought them does, the same way.
  - **GroupMeet:** the friend is brought by whoever sets the meet-up up.
- **What's in an outfit.** The outfit key is only hashes, so the game holds no words like "white dress". The words come from the Vision model:
  - **From an earlier description:** if a person's vision description already lists their clothes, that's used.
  - **From a close-up:** otherwise, once they're on screen within 25 m, the Vision model describes just their garments and colours. One person every 30 s at most.
  - **On the dashboard:** the person's Identity card has an Outfit row under Ped type, with the description and the kept key.
- **What's on their car.** Read from the car in the game: the one they were driving when you met them, and their car about 14 s after it's spawned. The car row on the dashboard shows:
  - the paint colour, with a swatch;
  - the visible parts, by slot name (livery, rims, spoiler...), out of the 141 known names;
  - the tint;
  - when it was read.
  
  How they describe the car uses that real colour.
- **Companions get around obstacles.** The follow task steers toward a spot beside you and could stay pressed against a wall, fence, car or corner. Now, when a companion more than 4 m from you hasn't moved for 2.5 s, the game's route planner takes them to you around the obstacle, then the follow task picks up again.
- **Companions spend time with you:**
  - **No more pushing.** They no longer press their own errands, food, drinks or the next place on you, least of all right after you got somewhere.
  - **What they talk about:** what's around (observations), questions for you, stories from their life (funny ones too).
  - **Your plans lead.** When you mention a plan, they go with it and add to it.
  - **Agency lenses:** "Aspiration" (their own agenda) is now "Stories". A new "Observation" lens notices things around you. "Activity" only adds to a plan you brought up.
- **Companions on their own.** Now and then, in a lull, a companion takes a short call on their phone, with the game's phone scenario and only their side heard. That happens while you're standing still, once every 6 minutes at most. Or they mutter something to themselves.

## 2.0.67

- **People come back looking the same.** A respawned person used to be the same model in a random outfit: different clothes, hair and face. Now:
  - **Their look is saved.** ViceNet.asi reads the outfit key the game made them from (12 bytes) while they're alive near you. That happens for anyone ViceNet keeps: persistent people, companions, anyone you've talked to.
  - **It's used when they spawn.** The key goes back into the game's create call, so they return in the same clothes, hair, beard and tattoos. Glasses and hats may still differ.
  - **The first look is kept.** It's never replaced by a later one.
  - **Safety checks.** The memory read follows the layout from your tests, with the record's address checked against the game's own code first. A key is only used when it passes the game's check (bytes 4-7 match the model's outfit table). Otherwise they spawn as before.
  - **Not covered:** the rare spawns through VISE's own create native or ViceHook still get a random outfit.
- **Their own car is the car they were driving.** When someone near you (within 60 m) is driving their own car in the first 3 minutes after you meet them, that car becomes theirs:
  - **What's kept:** the model, the part in every slot (from the 504 slots in the game's part groups), the tint, and its real colour and condition for the description.
  - **When it's brought again:** the same parts are fitted on the new car once it has streamed (four passes, only where a slot differs).
  - **The body colour isn't copied** onto a respawned car: there's no game function for it that ViceNet can verify in this build. The game's colour scheme for that model is random.
  - **What isn't adopted:** a car taken later, cars driven for a ViceNet action, and work vehicles (industrial, service, commercial, military, boats, aircraft). A police car is only adopted for an officer.
- **Police cars, the real way.** In GTA VI a police car is a road car with the game's police build on it, not a separate model. So the 2.0.66 search by name could find nothing. An officer's car is now:
  - **The model:** the Lowline, Stanier G2 or 2019 Buffalo.
  - **The look:** the game's factory police preset, then each of its police parts that the car allows (livery, light bar and so on).
  - **The source:** the game's 1.0.2.1 vehicle catalogue.
  - **An officer met driving their patrol car** keeps that exact car.

## 2.0.66

- **Fighters react to the fight, not the conversation.** When someone gets hit (by you, someone else or a car) or starts fighting (punching, shooting, the game's combat task), a fight state starts for them, tracked from that trigger:
  - **No dialogue model while it lasts.** Their conversation lines, NPC-to-NPC replies and scenes are dropped. A line someone else was still writing is replaced by the fight reaction.
  - **What you say mid-fight** gets a short reaction from the Combat model, about the fight.
  - **They react right away** when it starts, and again when it changes: hit again, a new opponent, badly hurt (under 40% of their health), a gun out. At most once every 6 s each, and in a big fight one new reaction every 1.5 s.
  - **The end.** It's over for them after 8 s with no fighting, hits or running. Their next lines know it for 5 minutes: who started it and how often they were hit.
  - **Companions** are tracked too, but keep talking as before, so you can still give them orders in a fight.
  - **Setting:** Settings > Game Master > "Fighters react to the fight, not the conversation" (on).
- **New action: LeaveInOwnCar.** Someone on foot, not fighting and not your companion leaves for a place in their own car: brought to the road next to them, they get in at the wheel and drive there, park and walk in. Anyone they name in "with" (up to 3 people around, not your companions) rides along and walks in with them, for when a group talks about heading somewhere.
- **Police officers' own cars are police cars:**
  - **Which cars.** The Stanier G2, Montagne and Lowline police cars, found by their names in the game's own vehicle list, so they're the game's real police cars, not guessed model names. The police helicopter, boats, quad, off-road car, Riot truck and motorbike are left out.
  - **Officers you already know** switch to a police car the next time their car is brought.
  - **If the list can't be read** in your build, officers keep ordinary cars, and the log says so.

## 2.0.65

- **The ViceNet phone inside the game phone, reworked:**
  - **Only inside your real phone.** VISE gives a plugin no way to open the game's phone, and ViceNet was drawing a phone of its own at the right of the screen anyway. Now it's drawn inside the game phone only while your game phone is actually open: open your phone in the game, then press F2. With the game phone closed, F2 is ViceNet's own phone window as before.
  - **Less clutter.** ViceNet draws the screen itself now. The shell's "VISE OS / 5G" bar and its second footer are gone. The header has the title with the time on the right (once), and the contact's number and level under it in a chat.
  - **Instructions in full.** The key hints at the bottom wrap onto up to three lines instead of being cut off, and they mention /l.
  - **More text on screen.** Bubbles are wider (86% of the screen) with tighter padding and spacing.
  - **Crisp text.** The phone uses a real font at your screen's own pixel size: Windows' Segoe UI Semibold, copied from your Fonts folder into scripts\vicenet_fonts once, so nothing is shipped. Before, VISE's small default font was scaled up.
  - **No lag.** Text widths and line wrapping are worked out once and remembered. Before, every word of every message was measured again on every frame, which is what made scrolling and typing lag.
- **Crisp subtitles, F3 text box and F2 phone window.** ViceNet.exe now tells Windows it's DPI aware (per monitor). On a display scaled above 100%, Windows had been drawing ViceNet's overlay at a lower resolution and stretching it, which made the letters blurry and pixelated.
- **Putting a destination in your GPS works:**
  - **Districts and areas resolve.** "Palomino Highlands" isn't in the place list, so the request found nothing and failed silently. Now the game's own district points are searched too (the nearest one to you).
  - **The game's own waypoint function.** ViceNet now sets the waypoint the way picking a point on the map does: Waypoint_Set, with addresses from VIper's layout for build 1.0.2.1, checked byte for byte first. The old native is only a fallback.
  - **Failures say why.** Each way ChangeDestination can fail now shows in the activity feed: you didn't ask, no such place, or the game didn't take it.

## 2.0.64

- **No more "X can't keep right now" notices.** ViceNet refusing something for a person in a story scene, mission or scenario now only goes to the dashboard's activity log, never to the screen.
- **No more fake "Shared their number" cards.** That card came up for everyone who was made persistent (friends of friends, followers, people who know someone you know). It now only shows for someone who really gave you their number.
- **E at a companion's car, the carjack from the passenger seat:** E puts you in the passenger seat, but the same E press, or E still held, reached the game once you were sitting there. In a car, E means "take the wheel". E is now kept from the game for 2 s after it seats you, and for as long as you keep holding it. After that, E works as normal again (getting out).
- **F3 text box: one Enter.** With something typed, Enter sends it and closes the text box wherever you are in it, including when you've just picked someone with Left/Right/Down. With nothing typed, Enter closes the box, or runs the chosen option when the options row is open.
- **Phone:**
  - The time (day and clock) is now the first line of the Messages page.
  - A game action done because of a text (ApproachPlayer, HijackNearestCar...) now shows with its details in the green line under the text, like the phone actions do.
  - **/l shares your location.** Type `/l` and a space in a text, and it's filled in with where you are, compactly: building or landmark, street & crossing, district (e.g. "📍 Y Hotel, Ocean Dr & 5th St, Ocean Beach"). A `/l` still in the text when you send it is filled in then.
  - **Orders by text.** A companion who's in the game can be told by text to do any action they could do in person (jack the car next to them, come to you, get in a car), however far away they are. They do it right away and text back briefly. In a fight, texting a companion who's right beside you gets a text back and the action, not an answer out loud.
- **New rank above close friend: confidant** (with you only). At familiarity 40 and liking 75 (both adjustable under Persistent NPCs & relationships), someone becomes your confidant. They trust you absolutely, are open to anything you ask or suggest, go along with what you want and want to please you, and love you in the way their own personality and traits love someone. It counts everywhere close friend does: persistence, dating, intel, talkativeness, nicknames.
- **Omnisight only looks at the game.** It copies the screen, so with Discord or anything else in front of the game it was sending your desktop to the vision model. It now only takes a picture when the game window is in front.
- A refusal from the vision model ("I cannot fulfill this request...") is no longer saved as someone's appearance.

## 2.0.63

- **Companions text like companions.** When one of your companions texts you, writes in a group chat, or gets picked for an unprompted text, the AI is now told:
  - That they're your companion right now (bodyguard or following you).
  - Where they are compared with you, from the game, however far away they are: in the same car, right beside you, driving after you in their own car, waiting where you told them, or simply how far off they are (in m and ft).
  - Your other companions right now, and how far each is from you, or that they're your only one.
  - What's happened around you in the last 20 minutes: the notable events, newest first.
  - To make the text fit all that, and not to text as if they hadn't seen you in ages. Texting from right beside you is for something private, a joke, or something they wouldn't say out loud.

## 2.0.62

- **ViceNet's on-screen text now shows in your screenshots.** The overhead lines, the F3 text box and the F2 phone were hidden from every screenshot (Print Screen, Game Bar, OBS). ViceNet's overlay window had been marked "leave out of captures" so it wouldn't end up in Omnisight's pictures. That mark is gone. Omnisight now hides the overlay only for the instant it copies the screen (about 0.1 s every few minutes).
- **No more game subtitles.** The "Native" subtitle mode (the game's own subtitle line) is gone. Every line is ViceNet's own subtitle again: above the head when close and on screen, at the bottom otherwise. Native is switched to Overhead on update and is no longer offered on the dashboard or in the game's settings page. The game's help-text notices are not subtitles and are unchanged.
- **E at a companion's car puts you straight in the passenger seat.** There's no walk to the door any more, which was where the game could turn the get-in into a carjack. If the game does take you in through the driver's door, you're put straight into the passenger seat as well. For 8 s after you sit down, ending up behind the wheel puts you back in the passenger seat with them at the wheel.
- **The phone is far less demanding:**
  - Unprompted texts are at most one every 45 minutes (was 15), and none at all while someone's text to you from the last 3 hours is still unanswered.
  - Group chats start something on their own at most every 45 minutes (was 8). When one does, the others take it up among themselves in a short back-and-forth of up to three replies.
  - If you haven't written in the group lately, nobody asks you anything, @-mentions you or wonders where you are. An @mention of someone in the group still gets an answer.
  - On update, both timers are raised to 45 minutes if they were set lower. You can still change them in Settings.

## 2.0.61

- **Phone numbers only through the two actions, and only when it makes sense.** Before, GiveContactToPlayer and ShareNumber were offered to nearly everyone, including people attacking you, and only one check stood in the way when the action ran.
  - **GiveContactToPlayer** is now only offered after a real conversation: 3 or more lines each way in the last 30 minutes, with numbers or plans brought up. It's never offered to someone fighting, someone against you (aiming at you, hostile to you, on a hostile visit), or someone who attacked you in the last 2 hours.
  - **ShareNumber** (someone else's number) is only offered when you've asked for a number in the last 5 minutes, and never by someone fighting or against you.
  - Both are checked again when the action runs, because the AI can name an action it wasn't offered. A blocked attempt shows "skipped" in the activity feed.
  - The action files on the Actions page get the new rules unless you edited them.
- **Numbers said out loud are cut.** A line that spells out a phone number (like 305-555-0142) without the matching action now has the number removed. That covers one-on-one talk and NPC-to-NPC scenes. A number said out loud never reached your phone anyway; now nobody pretends to give you one.

## 2.0.60

- **All driving ViceNet gives is now the calm driving a dismissed companion drives off with.** That's the game's normal everyday style (786603): it stops for cars, people and red lights, keeps to its lane and never drives on the wrong side.
  - **Following you in their car:** this used the chase style (round traffic, through lights, wrong way allowed) at up to 70 m/s with full aggression. Now it's the normal style at 20 m/s (about 45 mph), so they can fall behind at lights.
  - **Driving to a place** (visits, pick-ups, rides, errands, going home): 15 m/s (about 34 mph). The "fast" hurry style is gone; "fast" is only a little quicker now (18 m/s), in the same normal style.
  - Driving skill is still set to full (cleaner steering). Aggression is no longer set by ViceNet, so new drivers keep the game's default. Someone who was given full aggression earlier in this game session keeps it until the game restarts.
- **"Stuck" means stuck.** A companion following you in their car is only judged stuck (back up, then go again) after 30 s without moving 3 m, not 4 s. They wait at red lights now, and that isn't being stuck.

## 2.0.59

- **Companions walk with you more naturally.** They used to hold a spot fixed to your facing (back right, for the first one), so every time you turned they walked round to it again.
  - **When you stop, they stop.** If you stand still for a moment and they're within 5.5 m, they stop where they are and turn to face you. They don't circle round to a spot behind you while you turn on the spot. They set off again when you walk on, or if they end up more than 7 m away.
  - **Each keeps to the side they're on.** With the Loose formation (now the first two at your shoulders, a little behind, then a step further back), Line and Wedge, each companion keeps the side of you they're already on. With two or more, they take the spots in the order they stand from left to right, so nobody crosses in front of or behind you. Spots change at most every 3 s.
  - **Checked more often.** Companions walking with you are now checked every 0.4 s instead of every 2 s. The follow task is only given again when it ended, is about to run out, their spot changed or your pace did.
- **E at a companion's car: the passenger seat again.** To the game, getting into a car whose driver isn't in your ped group is a carjack, so it went for the driver's seat. E puts the driver in your group. But since 2.0.55, companions who aren't sharing a car with you are taken back out of your group, and that happened 1.5 s after E, before you'd even reached the door. Now the driver stays in your group for 12 s after E, then for as long as you're getting in, then while you ride together. If the game still takes you in through the driver's door, the seat swap (you to the passenger seat, them back at the wheel, no animation) works as before.
- **VisitPlayer by car works like a companion leaving you:**
  - The visitor is spawned on foot at the side of a road, 260-400 m from you and out of sight.
  - Their own car is brought to the road next to them, and they walk over and get in.
  - They drive to where you were when the visit was set up and park at the curb there. If you've moved on more than 250 m by the time they get there, they head for where you are then.
  - The old "spawned already at the wheel" is only used when that can't be done (no car on record, no road found).
  - While they're on the way, a map icon moves with them, named "<name> (on the way)", in the same look as your companions' icons. Someone coming to hurt you gets no icon.


## 2.0.58

- **Companions following in their car keep driving after a crash.** Two causes, both fixed:
  - **The "busy" state never covered the full 3 km.** Following in their own car tells ViceNet.asi "busy, free within 3 km", but anything over 1 km was thrown out and replaced with the 100 m default. So as soon as a companion was more than 100 m behind, they were an ordinary follower again. With you in your car, that meant getting out and running to sit in yours. In your 17:01 session Marisol crashed, got out twice, then got into your Vectre as a passenger. Distances up to 5 km are kept now.
  - **The game's own reactions.** A crash, a horn or someone yelling are events the game reacts to by getting the driver out to look, argue or run. Events are now kept blocked every half second while they drive after you. Before, only the bodyguard script did that, and 2.0.57's plain follow script let them through. A plain follower reacts to the world normally again once they stop driving after you.
- **Their car is harder to wreck** while they follow you: the engine doesn't wear down, the tyres don't burst and parts don't come off. A car the game counts as wrecked is one a driver gets out of. This uses the game's own vehicle functions, from the native list, not checked in game yet.
- If they still end up out of the car, they get straight back in and carry on, as before.

## 2.0.57

- **Choose the companion script:** Settings > Game Master > "Companion script in game" has two options:
  - **Bodyguard** (the default, as since 2.0.16): your relationship group, fights to the end, steps into your fights, ignores what goes on around them.
  - **Plain follow** (no bodyguard script, as before 2.0.16): follows you and rides along, keeps their own relationship group and reactions, and has no bodyguard combat settings. They won't jump into your fights on their own.
- Both use the same walking and car-following code.
- The setting covers FollowPlayer, BecomeCompanion, visitors who join you, and companions brought back at game start.
- Changing it switches the companions you have right now within a few seconds. Switching to plain follow undoes the bodyguard settings: their own relationship group comes back, normal reactions and fleeing return, and your side can hurt them again.
- Someone held at gunpoint (ForcedToFollow) always gets the plain script.

## 2.0.56

- **Companions walk after you again, with no teleporting (the real cause):** since 2.0.19, ViceNet gave its follow task "no time limit" (-1). VIper's notes on that task say -1 ends it at once in this build. So the task never took and the companion never walked on ViceNet's task at all. It was given again every 2 s whenever you were more than 6 m away, and each time it ended at once she jumped over: the "teleports every 10 m". Until 2.0.55 the game's ped group did the walking; 2.0.55 took them out of it, so they stopped walking altogether. Now the task runs for 60 s and is given again only when it's needed: it ended, it's about to run out, the formation or your pace changed, or they've fallen behind and should run or sprint. If the game still has a companion in your ped group after ViceNet takes them out, a line goes into VISE's own log (vise.log), not your session log.
- **Companions know how much money you have.** ViceNet reads it from the game's own wallet functions every 5 seconds: wallet cash, bank account, safehouse stash and the total (addresses from VIper's layout for build 1.0.2.1). Each function is checked byte for byte before it's called and only read, never written. On another build it stays off and companions are told nothing about your money. Followers and bodyguards get it as background ("Jason has $1,240 cash on them and $35,000 in the bank") and don't bring it up unless it matters.
- **Companions know if your car is stolen.** This comes from the game's own stolen flag on the car you're in (IS_VEHICLE_STOLEN), plus a carjack ViceNet saw (you got behind the wheel right after someone got out of it). If the car isn't stolen and you're driving, they take it as yours. The game has no "registered to" check a plugin can read, so "not stolen" is as close to "registered" as it gets. Your companions get this when they're riding with you, within 40 m, or following you in their own car. The "got out of their car" event now says "it's a stolen car" when the game marks it stolen, instead of assuming it's yours. A companion riding in your car is no longer told outright that it's your car.
- Both are on by default and can be turned off in Settings > Game Master ("Companions know how much money you have", "Companions know if your car is stolen").

## 2.0.55

- **No more companion teleports (the cause):** the game's own ped-group AI was still doing it. A companion in your group who fell behind on foot was popped next to you, and one following you in her own car was pulled out of it, or popped next to you with the car left far behind, the moment you got out of yours (Marisol, 16:08-16:11: out of her car "on her own" three times, then into yours). Companions are now out of your ped group whenever you aren't sharing a car with them or getting into theirs: they're moved into ViceNet's own group, which has no leader and does nothing. ViceNet's own follow and drive tasks keep them with you. They're still in your group while riding with you or when you get into their car, so that's still a ride and not a carjack.
- **Bodyguards still have your back:** outside your group they lost the game's "defend the leader" reflex. Now, when you're in a fight and a bodyguard within 60 m isn't fighting yet, it takes on whoever is hostile around you (tried again every 8 s).
- **No catch-up teleports:**
  - A companion's car is never moved to you any more (the 500 ft "moved, car and all" is gone).
  - A companion on foot who is 100 m+ behind is no longer moved up behind you. Instead they run once they're more than 25 m behind, and sprint past 60 m.
- **Following you in their car, you on foot:**
  - When you get out, they get the new destination (you) on the next check, within half a second.
  - They pull up and stop within 50 m of you.
  - They drive on again once you're more than 60 m away.

## 2.0.54
- **Emotes really play now.** The searches worked, but the emote rarely showed. The emote check saw people "standing still" (Luis, 15:43). Three things got in the way:
  - Something else gave the NPC a new task within a second or two: the conversation package (turning them to face someone, or holding them still), the end of that package (a reset and a wander), and the companions' follow task. Now a started emote is left alone for its whole length: only the head turns. A companion's follow waits for it while you're within 12 m and not in a car.
  - Lean, sit and bar emotes were played "in place", and they don't start without the wall or seat they're made for. Now the game's nearest real spot for them (within 6 m) is used. If there's none, the best standing emote from the same search plays instead.
  - The emote check took "they're standing there" as a wrong name and relabelled emotes to "Stand Idle" / "Stand Still", so the catalogue got worse. Those relabels are undone at start, and an idle sighting no longer relabels anything.
- **Decisions on any provider:** the Decisions role can now use any chat provider (NVIDIA, Groq, OpenAI, LM Studio, Ollama, Custom...). The decision is asked as a short chat that answers with the option key. There's also a new **Custom Decisions API (local)** provider for your own server that speaks the Decisions API (POST {base}/decisions). Set a model the provider has: the default `typesafe/jev-1.13` only exists on OpenRouter's Decisions API.
- **World Knowledge -> "Which entries apply?" works:** the NPC list read a field the API doesn't return (`id` instead of `UUID`), so every option was empty and the button did nothing. With nobody nearby, it now says so.

## 2.0.53
- **The car-follow loop, the real cause:** asking a companion who was driving you to follow you in their car instead (FollowInCar) never ended the ride. When the ride later ended on its own ("you walked off"), its cleanup removed the BusyPackage that keeps a car-following companion at the wheel. The normal on-foot follow then pulled them out of their car and into yours (Marisol, 15:40:33 -> 15:40:59), and car-follow only sent the package again after a minute.
  - FollowInCar now ends any ride.
  - A ride ending no longer touches someone who's following in their car.
  - Car-follow puts the package back the moment it's missing.
- **GoOver ends when you get into a car**, at any distance: the companion follows you again. You must have been on foot at some point since they went over, so being in a car when they set off doesn't end it.
- **Last names stay.** A person who has a last name keeps it: neither a new quick bio nor the persistence naming re-assigns it (Marisol went Alvarez -> Carmen Vega -> Whitaker -> Ruiz). The respawn race that wrote a new quick bio over a persistent person (name AND job: "Marisol Ruiz, pharmacy technician") is closed. Anyone it already hit gets their name and job back from their full bio at the next start (Marisol Whitaker, electrician).
- **Gunshots nearby:** one gunfire event per 150 m patch per 45 s, however many people shoot (it was one per shooter, so a shootout spammed). Everyone within 150 m hears it, not only those who see the shooter, and it's in their "just happened" context. The shooter has to be among the people the game reports around you.
- **Less "mira" and "coño":** Spanish interjections (mira, coño, oye, ay, asere, mijo, mija) are allowed at most once per line, and none if the speaker used one in any of their last five lines. The dialect pass is told to never add them.
- **Omnisight every 3 minutes** by default; a setting of 45 s (the old default) moves to 180. Change it on Settings -> Memory, bios, vision.
- **Phone numbers only after a real conversation:** GiveContactToPlayer needs at least 3 lines from each side in the last 30 minutes, with numbers or plans coming up (asked for a number, offered one, making plans to meet). It's checked when the action runs, so the AI can't get round it.
- **Companions talk less when nothing's happening:** when nothing has happened around you in the last 90 s, at most one unprompted companion line every 4 minutes (Settings -> Game Master), and the Game Master is told that silence is normal. Anything happening (gunfire, a crash, someone new, you talking) lets them talk as usual.
- **Dynamic bios (new, off by default)** - NPCs page or Settings. Off: a bio or quick bio, once written, stays. On: each companion's bio is rewritten once per in-game day from their previous bio, memories and thoughts; name, birthday, home and looks stay.
- **Carried weapons (new plugin, on):** each person's weapon on their ViceNet record. About 70% of middle-class and wealthier people carry a pistol or revolver (sometimes a pocketknife), and about 20% of everyone else (mostly knives); both shares are settings. The weapon goes in their ViceNet inventory, and their prompt says they have it, so they know what they can do in a fight.
  - When someone becomes a companion, their game inventory is read (HAS_PED_GOT_WEAPON, against the game's own weapon list), and what the game says they carry wins.
  - **Not possible:** putting a weapon INTO someone's game inventory. No give-weapon native is known in this game build. So someone whose game inventory lacks the weapon on record is told they don't have it on them today, rather than threatening to shoot when the game would have them punch.

## 2.0.52
- **Companions following in their own car no longer jump out to ride with you.** This was a conflict between two features:
  - **What 2.0.48 did:** to stop passenger seats turning into carjacks, standing next to a companion's car put them in your ped group.
  - **What went wrong:** the game's group AI makes group members come to the leader's car. So once you drove off, a companion following in her own car got out, ran over and sat in yours. FollowInCar then sent her back to her car, and it happened again the next time you were far away (Marisol, 15:06-15:12: "got out of their car on their own" over and over).
  - **Now:** only pressing E (or actually getting in) puts the driver in your group. A companion busy following in their car, or on another job, is kept out of your group unless you're in the same car or getting into theirs.
- **Imported voices are used.** The match had a scoring problem: none of your 65 imported Inworld voices was ever picked (0 of 6,774 voice assignments).
  - **Accent:** "General American" / "American (en_US)" counted as a different accent from someone with no particular accent.
  - **Style words:** the match leaned on shared words between the voice's description (how it sounds: warm, raspy) and the person's speech style (how they talk: slang, swearing), which rarely meet.
  - **Now:** an imported voice is matched on sex, age and accent. Accents are read the same way on both sides, and two Latin American accents count as close. Among imported voices that fit about equally well, each person gets one picked by their own key, so they're spread around and stay stable.
  - **Who switches:** people who were only borrowing someone else's designed voice switch to a better-fitting imported one. People you know keep the voice you know them by.
  - **Limit:** all of your imported voices are 22-32 years old, so older NPCs still get designed voices.
- **GoOver: never in a car.** It's refused when run (not only left off the list), because the AI can name an action that wasn't offered. It doesn't run for anyone in a vehicle, following you in their car, on a ride, waiting or fighting. "The crashed car" or "that truck" now walks them to the car (a wrecked or burning one first) instead of the nearest person.

## 2.0.51
- **NVIDIA NIM provider:** `https://integrate.api.nvidia.com/v1` (OpenAI-compatible chat completions). Get a free key (nvapi-...) at build.nvidia.com/settings, paste it on API Keys, and pick NVIDIA NIM for any role (or in the setup wizard). NVIDIA's hosted API is a free trial with rate limits. A key test with no role on NVIDIA yet uses its budget model.
- **Recommended models per provider** (LLM Roles & Providers): budget, high-end and low-end picks for OpenRouter, NVIDIA, OpenAI, Groq, DeepSeek, NanoGPT, Ollama, and for OpenAI, ElevenLabs, Inworld and Gemini voices. Each pick uses the exact model name its API takes (checked against each provider's model list on Dec 11, 2026), and budget is what ViceNet already uses. "Use" sets that provider's roles (or voice model) in one click. LM Studio, KoboldCpp, llama.cpp and Custom run whatever model you load, so they have no list.
- **Fixed model names that no longer work:**
  - DeepSeek retired `deepseek-chat` and `deepseek-reasoner` on Jul 24, 2026. Roles that used them now use `deepseek-flash`, their successor (the wizard too), and DeepSeek's thinking mode is turned off so NPCs answer quickly.
  - Inworld discontinued TTS-1 and 1-Max on Jun 15, 2026 and retires 1.5 Mini on Dec 15, 2026. A saved Inworld model of `inworld-tts-1` or `inworld-tts-1.5-mini` moves to `inworld-tts-2-flash`; `inworld-tts-1-max` moves to `inworld-tts-2`. The model list on the Text-to-speech settings now offers only current models.
- **OpenAI's GPT-5 / GPT-6 models work:** OpenAI's newer models reject `max_tokens` and custom temperatures. ViceNet now sends `max_completion_tokens` (with room for reasoning) and the lowest reasoning effort the model takes ("none" for GPT-6 and GPT-5.1+), so NPCs reply quickly.
- **AI Requests: 4,000 calls kept, shown 1,000 at a time.** "Load 1,000 more" adds the next older 1,000. While older ones are loaded, the list doesn't refresh itself, so it doesn't jump. The Speed & cost summary is based on the newest 1,000. "Include 1,000 more" widens it, up to all 4,000. Gemini TTS now has a price box for cost estimates.
- **Heads-up (not changeable here):** OpenAI shuts down `gpt-4o-mini` on Jan 14, 2027 and all three of its speech models (`gpt-4o-mini-tts`, `tts-1`, `tts-1-hd`) on Jan 6, 2027.

## 2.0.50
- **Following in their car: always a set destination, on a timer.** A companion following you in their own car now always drives to a set point: where you are on foot, or 10 m behind your car when you drive. That point is updated every 5 s while they're within 100 m of you, every 10 s within 300 m, and every 20 s further off. The escort task (sitting on your tail) and the follow task are no longer used. All three times are on Settings → Companions: formation & pace. Crash recovery (back up, go again), the 500 ft catch-up and parking when you're on foot are unchanged.
- **New action GoOver:** walk or run over to someone or something around you, up to 200 m away:
  - a person from "People around", which now lists IDs (P1, P2...), or by name or description ("the hurt girl", "the cop": hurt, down or dead people first when the words say so);
  - a thing from "Things you can do here" (L1...);
  - a car from "Cars around" (C1...).

  A moving person is followed. When they get there it's an event for them: a memory ("You went over to X (lying on the ground) to check on her. You're there now."), a short-lived event, and the chance to say something. They don't have to say anything: the AI can answer [QUIET] and nothing is said.
- **Companions can GoOver too.** They leave the follow loop and stay where they went until you're 200 m from them, then follow you again on their own. That's not the wait package: getting in your car doesn't end it, but a fight does. It lasts at most 30 minutes. The reach and the return distance are on Settings → Companions: formation & pace.

## 2.0.49
- **"Get out, we're here" now gets them out:** FollowOnFoot only got a companion out of the car when you were already on foot, so saying it while you were still inside did nothing; and a ride in their car kept going and could keep them at the wheel. Now FollowOnFoot ends following in their car, any ride, waiting in the car and the busy package, and gets them out (told again for up to 20 s once you're out, in case the game's group follow sat them back in). The line also triggers it directly - "get out", "hop out", "we're here", "out of the car", "let's walk", "on foot", "walk with me" (not "don't get out", "get out of here") - for companions in the car with you, or in their own car within 60 m. The line still goes to them for their answer. The action's prompt says to pick it whenever you tell them to get out. Turning FollowOnFoot off on the Actions page turns the phrase trigger off too.
- **E only next to a companion's or NPC's car:** ViceNet no longer touches F next to a car one of its people drives. F goes to the game as normal (the talk key: it opens the text box). E is what seats you in the passenger seat. The guard that puts you back in the passenger seat if the game takes you in through the driver's door is unchanged.
- **People you've met who turn up by chance come from 100 m+ out, in their car:** the Director's cameos (someone from around here), its run-ins (a friend near their home or work) and "comes by to see someone they know" never spawn closer than 100 m to you. Outdoors they arrive in their own car (out of the traffic or on a road at least 100 m off), park on the street about 30 m from you, get out, and go about their day. Indoors they come on foot from 100 m+. Someone already out there is never moved: if they're driving, they're sent over; if they're on foot far off, they get into their own car where they are.
- **Gemini TTS (Google):** a new voice engine (LLM Roles & Providers → Text-to-speech, the setup wizard, and the in-game menu). All of its settings are on the new **Gemini** tab of Voices & Cloning:
  - API key (from aistudio.google.com/apikey).
  - Model (gemini-3.8-flash-tts by default; Flash Lite and the older preview models are listed).
  - Language.
  - A base speaking style.
  - The 30 prebuilt voices, split men/women, each with a ▶ test button.
  - "Save and use Gemini for NPC voices".

  Each line's tone (angry, scared, drunk...) is sent as the delivery style. Older models that don't take the newer request shape get the older one automatically. A voice you design in Google AI Studio (`voice_...`) can be set for a game voice on the Game voices tab. **Not possible:** cloning NPCs' game voices with Gemini. Google's voice replication needs a consent recording from the person whose voice it is.

## 2.0.48
- **Passenger seats with companions:** to the game, getting into a car driven by someone who isn't in your ped group is a carjack (they bail out, or you're put back out), while riding with a member of your group is a passenger ride. 2.0.35 took companions out of your group past 45 m, and 2.0.47 held back putting them back in - so walking up to a companion's car often meant getting into a stranger's car. Your 03:05-03:06 log shows it: in as the passenger, out again ~5 s later, three times, and Marisol bailing out of her own car once. Now the companion at the wheel of the car you're walking up to (within 7 m) is put in your group at once, whatever the 4-minute limit says, and so is any companion sharing a car with you.

## 2.0.47
- **Companions on foot moved at most once every 4 minutes:** every way ViceNet moves someone straight to a spot (the 100 m catch-up, a visit or recall bringing them up, a meet-up placing them) now goes through one check: your companions are moved at most once every 4 minutes, whatever asks. Each move and each held-back move is in the session log ("moved to you" / "not moved").
- **The game's own group pop:** your 02:56 session has no ViceNet move of a companion at all, so the pops you saw came from the game: (re)joining your ped group puts a member in its formation spot, and since 2.0.35 companions left the group past 45 m and were re-added as soon as they came back (or every 2 s, where the game can't be asked who's a member). Now a companion is re-added only within 20 m of you and at most once every 4 minutes; meanwhile ViceNet's own follow task keeps them with you.

## 2.0.46
- **Getting into your companion's car threw them out of it:** your 02:39-02:41 log shows it each time - you get in as the passenger, and 3 s later Wanda is put out of her own car ("got out of their car on their own"), again and again. The cause was the FollowInCar check added in 2.0.34: "you and they are in the same car" was read as "they're in YOUR car", so it told her to get out and go to her own car - which was the car she was in. Now, at the wheel of their own car with you aboard, they stay put and drive you; only someone sitting in a car that isn't theirs (or not at the wheel) is sent to their own.
- **People leave by car:** someone leaving - got out of your car, stopped following you, done waiting to give you a ride - drives off toward where their day has them right now (their schedule's place for this hour, else home). The car they're at the wheel of, else their own car standing right there (the one they just got out of - no second car spawned up the road any more), else theirs brought to the road. Not on foot.

## 2.0.45
- **Car catch-up at your distances:** a companion following you in their own car who is more than 500 ft (152 m) behind is moved, in their car, onto a road 100-200 ft (30-61 m) from you, facing you, and keeps following. Checked every 10 s, done at most once every 2 minutes; never in a fight or while you're wanted; FollowInCar only. It also works now while they're still in the game's picture of what's around you (2.0.43 only looked once they'd dropped out of it, past ~300 m).

## 2.0.44
- **Typing E or F in the text box made you go for a car:** the passenger hop-in read the E/F keys even while you were typing a message (and right after sending). Letters typed in the text box are letters again: nothing near a car reacts to them.
- **Getting into your companion's car went for the driver's seat:** 2.0.42 let the game handle E/F whenever any other car was nearer than theirs - by even a little (a parked car beside theirs) - and the game then went for the driver's door. Now only a car clearly nearer (by more than 2 m, like your own parked right next to you) takes the key away from the hop-in; otherwise you're sent to their passenger seat, and if the game still takes you through the driver's door you're swapped back at once (2.0.41).
- **"Where should I meet you?" - "I'm at Joe's":** a VisitPlayer from a text that names a known place (after you asked where, or with "I'm at / meet me at / come to ...") is now a MeetPlayer at that place, not them coming to where you are.
- **A visitor who became your companion kept getting in and out of your car:** your 02:14 log shows Wanda getting into your car as a passenger and out again every 25-30 s. Her visit was still running and kept telling her to get out of "her car" and walk up to you. A visitor who's become your companion now ends the visit then and there; as your companion following you on foot, she just sits in your car while you drive.
- **"someone (far)" next to My Group** in the people strip is gone (it was My Group itself, listed a second time).
- (Distances: the far catch-up in 2.0.43 is in metres - over 2000 m behind, set down 500-1000 m from you; the game works in metres.)

## 2.0.43
- **Far-behind catch-up, FollowInCar only:** a companion following you in their car who has fallen more than 2 km behind is moved - in their car - onto a road 500-1000 m from you (a road node, else a road you've driven this session), facing you, and keeps following. Checked at most once every 2 minutes; never during a fight or while you're wanted; never for anyone on foot, waiting, or not following in their car. Between 250 m and 2 km they're just kept on their drive order. Their follow leash is now 3 km so they aren't dropped from the follow on the way.

## 2.0.42
- **F at your own car went for your companion's car:** the passenger hop-in took over E/F whenever any car one of ViceNet's people drives was within 7 m - even with your own car right next to you and closer. It kept the key from the game and sent you to their passenger seat, every press. Now when another car is closer to you than theirs, it stays out of it and F is the game's as normal.
- **Companions aren't part of meet-ups:** MeetPlayer, PlanMeetup, VisitPlayer, PickUpPlayer and group meet-ups (GroupMeet) aren't offered to your companions (they're already with you), and a group meet-up leaves any companion out.
- **No LocalInteraction for a companion in a car** (or following you in theirs).

## 2.0.41
- **Getting in as the passenger, for real:** pressing E/F at a car one of ViceNet's people is driving still sometimes took you in through the driver's door and pulled them out (a controller button, a blocked passenger door, the game's own path). Now it's put right whatever the cause: for 8 s after you start getting into such a car, if you end up behind the wheel or they end up out of it, you're moved straight into a free passenger seat and they're put straight back behind the wheel (no animation). Logged as "hop-in: ... put back". (2.0.40's "don't jack" flag is gone: it didn't help.)
- **Companions following in their car - why it went strange:** your 01:37 log shows Milagros, following you in her car, getting a meet-up planned by text and driving off to the meeting place, while the follow loop kept trying to bring her back - two jobs fighting over one driver. Your companion now never drives off to a meet-up, their usual day or an errand while they're with you (only with you in their car do they drive somewhere - they're taking you). Someone who picked you up and then follows you because you got into another car now gets the full FollowInCar (behind your car, back in after a crash, unstuck), not the one-off follow.
- **Smoother following:** 2.0.39 gave a fresh drive order every 2.5 s to anyone not right behind you; each one makes the game's driver brake and re-plan (the crawling and wobbling, worst after a knock). Now only when they switch between "behind you" and "route to you", when the spot behind you has moved 40 m+ from where they're heading, or every 10 s; the 15 s reminder no longer restarts a chase that's running. After backing up, getting back in or a fight, they get a fresh order.
- **Waiting companions stay on your map:** someone told to wait (WaitHere, WaitInCar) kept no marker. They keep it now, named "(waiting)".
- **Your own lines on screen:** they went to the game's subtitle queue, where the game's own lines (the voice sampling, the person answering) pushed them out at once. Your lines are now always drawn by ViceNet at the bottom of the screen.

## 2.0.40
- **Pick-ups and visits arrive again.** From your 01:07 and 01:16 sessions:
  - **The root cause:** the game's road lookup was switched off for the whole session every time since 2.0.34. You text someone, the phone pauses the game, the spawn asks for roads while nothing in the game is answering, six timeouts later ViceNet gave up on roads. (2.0.34 also counted "no road there" as a failure.) Without roads Milagros was dropped 110 m "behind you" wherever that was - on a highway above you once, which is why she drove 700 m away to find an exit. Now the lookup waits for the game to run again, timeouts while it's paused don't count, and "no road there" is an answer, not a failure.
  - **She sat 58-73 m away for minutes:** you were off the road, and she'd driven as close as the road gets and stopped there, never "18 m from you", so the ride never counted her as arrived. Now within 120 m and no closer for 15 s counts as arrived: she parks, becomes your companion (her marker is on your map) and you get a notice saying where she's waiting.
  - **She dropped out of ViceNet's picture** while driving over: the list of ViceNet's own people dropped a random entry when full. It now drops the one furthest from you, and a ride driver is put back on it every 20 s.
  - **No "I'm right in front of you" texts from far away** during a visit either (rides had it in 2.0.37): they're told how far off they really are.
- **"Now" means now:** someone driving over to you (a pick-up, a visit, a car brought to you) drives in a hurry - up to 30 m/s, round traffic, through lights, shortcuts and lane changes, a top driver (no wrong way). With you aboard they still drive calmly. With the road lookup fixed they start on a road 60-180 m from you, out of sight.
- **Getting back into a companion's car kicked them out:** with the passenger door blocked the game took you in through the driver's door and pulled them out from behind the wheel. Your get-in now carries the game's "don't jack anyone" flag.
- **A ride from someone sitting in your car:** they used your car as theirs. Now someone who's only a passenger in a car that isn't theirs gets out and goes to their own car first.

## 2.0.39
- **Followers in a car route to behind you (they turn round now):** the escort task the game offers only steers relative to your car - it never plans a route - so from the other side of a divided road, a parallel lane or facing the wrong way they'd drive alongside and never get behind you. Now ViceNet.asi re-judges every follower in a car twice a second: right behind you (within 45 m, not ahead of you, facing roughly your way) they keep the escort's "behind" spot; anywhere else they get a real route through the road network (U-turns and wrong way allowed) to a point 10 m behind your car, refreshed every 2.5 s as you move, and switch to the escort once they're on your tail. Same for FollowInCar companions and for a ride driver who follows you after you got into your own car. Lane changes around obstructions added to the chase driving style.

## 2.0.38
- **FollowInCar after they get out and back in:** your log shows Sutton crashed (00:50:36), got out on his own two seconds later (the game's own reaction to a crash; nothing ViceNet told him), and got back in. Getting back in went through the old "get in and follow" path, which then started a law-abiding escort at 30 - that's the crawling. Now every way into the car ends in the same "right behind you" chase driving as FollowInCar, events that aren't about driving are blocked while they follow (fewer "get out and look at the crash"), and a companion who gets out on their own is sent straight back in (no 30 s wait), with no "stuck" check from where they were before.
- **Your player kept pulling NPCs out of their cars:** the "hop in as a passenger, don't jack" fix re-sent you to the passenger seat every frame while you were getting in - restarting your get-in again and again. It now corrects once per attempt, and only when the game actually reports you heading for the driver's seat. Cars driven by your companions and ViceNet's people still put you in a passenger seat.
- **Whoever picks you up is your companion:** when they pull up (or when you get straight into their car) they get the companion package, and stay at the wheel for the ride (they aren't pulled out to walk after you); when the ride's over they're your companion as usual. Making someone a companion no longer clears a driver's tasks.
- **Friends near you stay near, not in your face:** the "ran into you by chance" story now only happens when you're within 300 m of that person's home or work. They're put out of sight nearby going about their day (a phone call, talking to someone) and don't walk up or talk at you; the Game Master and the Agency leave them be for 4 minutes unless you walk up to them.

## 2.0.37
- **PickUpPlayer: the car actually shows up.** In your log the car and driver were spawned (on a road you'd driven, since the road-node lookup was off again), but the game paused the same second (you were texting) and the "put the driver at the wheel" command didn't take. The driver was left standing beside the car, and the ride sent them "to you" on foot from a few hundred metres away. Now a spawned driver is seated and checked (up to 4 tries, waiting out a pause), and a ride whose driver isn't in their car sends them to the car first, never on foot to you. A driver who drops out of the game's picture for 20 s is checked: still there, sent on; gone, brought in again in their car. The ride log now says how far off they are every 30 s.
- **No more "I'm right here" from far away:** a driver on their way (in person and by text) is told how far off they really are and not to say they've arrived until they pull up.

## 2.0.36
- **FollowInCar: right behind your car.** While you drive, a companion following in their car now uses the game's escort task in its "behind" position: their goal is the spot right behind your car, matching your speed, driving the aggressive chase style (up to 70) with top driver ability. (The old escort crawled because it drove law-abiding at 30.) You on foot: they drive to you as before.
- **Crashes:** a companion who gets no more than 3 m in 4 s while you're driving away (or 60+ m off) backs up for a moment and is sent after you again, every 6 s for as long as it lasts (different reverse lengths each time). No moving their car.

## 2.0.35
- **Companions stop teleporting:** the game's own ped-group AI pops a group member who's left far behind next to (or into the car of) the leader, and the "don't teleport" flag evidently doesn't hold in this build (ViceNet also re-added people to the group every 2 s, which can reset it). Now a companion is only in your ped group while within 45 m; further off they're taken out of it and ViceNet's own follow and drive tasks bring them back on foot or by car. Getting into a car no longer has a time limit either (when it ran out, the game warped them into the seat). The 2.0.34 "move their stuck car behind you" is gone: a stuck driver only gets fresh drive orders. The one catch-up you asked for stays: following you on foot, not waiting, more than 100 m behind for 8 s (never during a fight).
- **A car always spawns:** the game's road-node lookup stopped answering in your last session (after a few misses it was switched off for the whole session), and 2.0.34's roads-only rule then meant no car at all. Now: a road node when it answers (it's retried a minute after it stops); else a spot where cars have actually driven this session (yours and the traffic's, remembered); else a little way off them. FollowInCar logs why when a car can't be had.
- **Visits come by car:** a visitor always drives up unless you're inside a building. Someone of theirs already out in the world on foot more than 120 m off gets their car brought to where they are and drives over (no moving them). Within 120 m (or already driving, or you're inside) they come as they are.

## 2.0.34
- **No duplicate visitors/companions (the "Sunny Valdez" bug):** when a companion who'd gone off on an errand came back as a visit, ViceNet spawned a new copy while the original was still in the game, and the visit's respawn kept making more (one in a car, one on foot, a same-look stranger with another name). Now the person who's already out there is always used: still driving over, they keep driving to you; on foot far away, that same ped is brought up out of sight behind you. A second copy is never made while the first exists.
- **FollowInCar works while you're in your car:** it took "in any car" (riding in yours) as done. Now it checks it's *their own* car (by model): riding with you, they get out at your next stop and go to their own car; in someone else's car, likewise. The car-follow busy package is applied right away so the follow loop doesn't put them back in yours.
- **Companions stuck driving to you:** no progress for 8 s gets a fresh drive task; still stuck after 30 s, over 150 m away and out of your sight, their car is moved onto a road out of view behind you and they drive the rest (not during a fight).
- **Shootouts:** nobody is brought back to you while you or they are fighting, you're wanted, or in the 45 s after; a bodyguard chasing shooters stays in the fight. "{Name} is fighting by your side" is shown once (not for a companion already fighting, and at most every 3 minutes per person).
- **Combat lines:** companions keep their usual AI model in a fight (the combat model was repeating itself), and in a fight a line that repeats one of theirs is simply not said. Reactions get the same repeat check.
- **Unconscious people only groan:** ragdolled for more than 2.5 s, or knocked down (the game's downed state is now read for anyone ragdolled or within 30 m), they're left out of chatter and the game master.
- **Cars only on roads:** an NPC's own car (FollowInCar, UseOwnCar, visits) appears only on a road node 8-80 m from them, never right beside them or off-road; with no road nearby it isn't spawned.
- **Cash on them:** the game's ped money can't be read safely in this build, so everyone showed $0. Each person now carries a stable, believable amount for their wealth (model and job), plus anything Bucked to or from them.
- **Drunkness starts realistic:** most people are sober, but some are already tipsy or drunk when you meet them, more likely late at night and for party types, bartenders and tourists; rarely in the morning.
- **Transport talk fits:** people with a car drive everywhere (no Uber/bus talk); only people without a car and with little money talk about buses, walking or bumming rides.
- **Options row under the text box:** only the selected option is pink; the others have the normal dark background.

## 2.0.33
- **No more companions popping next to you:** a visitor who became your companion kept being "unstuck" by the visit's stuck check (no closer for 90 s while following at a few metres) and was placed behind you over and over. That check now only applies to visitors who aren't your companions yet and are over 100 m off. The only catch-up for companions: following on foot (not waiting, not in a car, you on foot too) and more than 100 m behind for 8 s; then they're brought up behind you out of sight.
- **Companions always react to a death:** when someone dies near your companions (one of them, or anyone), every companion there keeps a strong memory of it (grief when it was one of you), and one of them reacts out loud right away; two deaths a moment apart make one reaction.
- **Friends are open to more:** friends and close friends start from goodwill when it comes to romance (better odds), and if they're not there yet they don't shut it down: they're warm about it, may flirt back, and hint at what it would take (more time, a real date, being sure you're serious). Others say "not now" rather than never.
- **Voice import reads the names:** the Meta model reads each voice's name and lists the human first names in it (also run together, "femaleuniquedelphine") and whether each is a man's or a woman's name; that decides the sex when the name has no female/male word, over the pitch. Voices already in your library are corrected from their names when you import or describe again.
- **FollowInCar drives like it's following you:** full aggression, top driving skill, a driving style that doesn't stop for traffic or lights and takes the shortest way, and the cruise speed pinned high (70 m/s behind your car).
- **Getting out at your destination works:** your map pin is remembered while you drive (the game takes it away when you arrive, so 2.0.32 found nothing when you got out). Get out within 200 m of it and they park and follow you on foot as soon as they're within 200 m of it too.
- **"My Group" in the text box:** with two or more companions around, it's next to Auto. Everything you say to it is heard by all of them; the one you name (or the closest) answers and another adds their own take.

## 2.0.32
- **Meet-ups stick together:** once you're within 100 m of someone at the meeting place, they and everyone else of the same meet-up (a group meet: everyone who set off for it) become your companions (the companion package and the map icon). VisitPlayer works the same: a visitor on foot within 100 m becomes your companion and the follow brings them the rest of the way, and the others who came for the same meet-up join.
- **FollowInCar drives properly:** a skilled, quick driver right behind you (TASK_VEHICLE_FOLLOW, rushed driving style) instead of the law-abiding escort that crawled; on foot, they drive after you and stop near you. When you get out of your car within 200 m of your map pin and they're within 200 m of it too, they park, get out and follow you on foot.
- **New action WaitInCar:** a companion gets back into the last car they were in (their own at the wheel, yours as a passenger) and waits there until ComeAlong.
- **Options in the text box:** with someone picked (Left/Right), Down shows a row of options under the text box (the box moves up a little): Set/Remove Companion, Persist, Follow In Car / Follow On Foot, Wait In Car / Come Along, Get/Remove Contact - whatever applies to them. Left/Right choose (blue), the others are pink, Enter does it, Up hides the row.
- **The old overlay menu is gone** (instructions, the dashboard address, subtitles and the other toggles): the settings page in the game (Up in the text box, or F10 / LB + RB) and the dashboard replace it.
- **Action lines under texts show in full**, wrapped, with what was set: "VisitPlayer: ... (time: 9 PM, by: car)" (they were cut at 30 letters), in ViceNet's phone and in the phone app.
- **Voice catalogue goes by the name first:** the words female/male (woman, man...), a first name (Maven, Delphine: women; Marcus: a man) and a locale code (en_us: American, en_gb: British, es_mx: Mexican Spanish...) decide sex and accent over the pitch, and descriptive words in the name (young, eager, deep, raspy...) go into the style. The AI that writes the descriptions is told the same.
- **ViceNet's voices are named the same way:** ViceNet_female_young_raspy_vn0006_en_us (sex, a few words, who, locale). Clones made before keep their old names and are still found.

## 2.0.31
- **Wording:** "{name} is no longer your companion" (and "is now your companion").
- **New companion actions:** **FollowInCar** (they get in their own car, brought nearby if needed, and follow you: they escort your car when you drive, and drive up and stop near you when you're on foot; in a fight the game's combat AI takes over and they pick it up again after); **FollowOnFoot** (out of the car, back to following on foot); **HijackCarForPlayer** (they take the car you're looking at, pulling out whoever drives it, and bring it to you); **ForcedToFollow** (held at gunpoint: the plain follower package from before 2.0.16, so they follow without being on your side; they know they're forced, and StopFollowing lets them go). All on the dashboard's Actions page.
- **Visitors come in their own car**, driving up and getting out, unless you're inside a building (then on foot). A car spawn is tried twice before they walk; a respawned visitor comes by car too.
- **No more double cars / wrong car:** the car and the driver are spawned at the same time (about half the wait); a car whose driver didn't come is kept as theirs and reused, never spawned a second time; UseOwnCar and later car visits find the car they came in even when the game's nearby-cars list leaves it out.
- **A visitor driving up was brought in again on foot** (one missed snapshot counted as "gone"): now only after 40 s unseen. ViceNet.asi's list of its own people grew from 48 to 160, so a busy night (Vice Hearts, keep-alives) no longer pushes visitors and drivers out of it. That also fixes **getting into a ViceNet person's car stealing it again**; drivers of ViceNet's people near you are re-marked every 20 s.
- **Waiting in the car for you:** they stop when you get into another car (they follow you), when you walk more than 100 m away (a companion follows you in their car, anyone else drives off), or when a new VisitPlayer comes in (they drive over).
- **Visitors keep the companion package and their map icon:** a talk scene took the game's follow task away and, when it ended, they were dropped as companions. Companions now talk without that package, and a companion the game lost is told to follow again instead of being dismissed.
- **Voices stopping after a while:** ViceNet thought the game was paused or in the background (the focus check, one late snapshot) and put every AI call on hold for minutes. Now the game counts as playing whenever its timer runs; state changes are logged.
- **Bios:** quick bios were failing every time ("not JSON": the model sent a list where text was expected) and were asked for again and again; they're read leniently now. At most 10 bios start in any 5 minutes (Settings, "Bios per 5 minutes at most"); the person you talk to always gets theirs at once.
- **Voice cloning limits:** progressive pacing (35 s between requests for the first 5 in an hour, then 2 min, then 10 min), back-off on rate limits that doubles each time (up to 30 min), and when the plan's voice cap is reached, cloning stops for the session (said once) instead of retrying every 10 seconds. A voice that failed is retried after 10 min, then 30 min, then 2 hours.
- **Friends act like friends:** a friend or close friend (as the phone shows) is open and warm with you in their own way, takes what you say in good faith and goes along with most of what you ask (talk and texts).
- **No fixations:** a word someone keeps coming back to in their recent lines and texts ("levels") is named to them as off-limits this time; "signature phrases" that are really topics (health, their body, routines) are taken out of speech styles; health conditions and habits in a profile are background only. No extra AI calls.
- **Companions:** a check-in every 35 s (was 45) with a better chance, 25 s after your last line (was 45); they talk to you and to each other most, and now and then to someone close by. They don't react to you getting a gun out (unless you point it at them).

## 2.0.30
- **Visitors always come now.** The real reason visits were called off: the game's list of people near you holds only the nearest few, so in a crowd (a bar, a club) someone ViceNet spawned 30 m away was never in it; ViceNet thought they had never appeared ("the spawned driver didn't show up", "the game never put them in the world near you") and called the visit off with a "can't make it" text. ViceNet.asi now always reports the people it spawned or keeps, wherever the crowd is. On top of that a visit is never called off any more: if they still don't appear, they're brought in again (closer each time, out of sight behind you); if they get stuck on the way for 90 s, they're moved out of sight behind you to walk the rest; if nobody can be spawned yet, ViceNet keeps trying; if the game isn't connected or is paused, the visit waits and starts when it's back; a planned visit whose time passed while you weren't playing still comes. Only their death ends a visit. NPCs can no longer call off a meeting they agreed to (the CancelMeeting action is gone); you still can.
- **Up in the F3 text box opens ViceNet's settings page** (the game-styled page from VISE's UI kit). Tab still opens ViceNet's own menu (people, phone, Game Master, the rest of the settings).
- **Text messages use the game's help text again** ("Name: message"), as before 2.0.29; every other notice keeps the game's cards.
- Persist / Manage: when VISE refuses the interaction group, VISE's log (vise.log) now says why, and ViceNet's session log says it happened.

## 2.0.29
- **Persist / Manage in the corner menu now actually shows.** Two things stopped it: (1) ViceNet.asi told ViceNet.exe that the game UI bridge was ready only once, at game start, before ViceNet.exe had connected, so ViceNet.exe never knew it could use it (now repeated every 10 s); (2) the bridge script called vise.uptime_ms, which VISE doesn't have, so the first menu or choice it showed stopped the script. Both fixed. Game notices with answers were hit by the same two bugs.
- The options now come up at the distance the game's own corner menu uses (up to about 6.5 m, turned towards the person), not only within the TALK prompt's 2.6 m. They stay on the same person while you're still roughly with them, so they don't jump around in a crowd.
- **The in-game settings page and the phone app script** (vicenet_apps.luau) stopped on its first tick for the same vise.uptime_ms reason; fixed. The phone app also needs VISE's overlay drawing: `enable_overlay = true` in VISE's vise.ini (it's off in yours). Without it F2 stays ViceNet's own phone overlay; the dashboard status says which.

## 2.0.28
- **The ViceNet phone inside the game phone** (VISE 0.4's phone app shell, scripts\lib\phone_app.luau). F2 now draws the ViceNet phone in the game phone's screen: Messages (unread counts, "typing...", archived chats), a conversation (bubbles, time stamps, meeting notes, the typing dots, the text bar), group settings, Add contact by number and the @ mention list. It's the same phone as before, worked the same way with the same keys (Enter, Backspace, Delete twice to remove, Tab for group settings, Up/Down to scroll, /name to rename a group); only where it's drawn changed. Dashboard: Settings → In-game apps → "F2 phone inside the game phone" (on by default); also on the in-game settings page. Without VISE 0.4's phone_app library, or with VISE's overlay drawing off, F2 is ViceNet's own phone overlay as before.
- **ViceNet's settings in the game** (VISE 0.4's UI kit, scripts\lib\ui_kit.luau): ViceNet is on the kit's shared Mods page (F10, or LB + RB), as a Settings page in the game's own look with three tabs: Talk (subtitles, where lines show, nearby radius, inner thoughts, Game Master, spoken narration, voice volume), Companions (formation, spacing, pace, Persist / Manage, map icon) and World (meetup icons, visitors from traffic, sneaking, TALK prompt, phone in the game phone, face lip sync). A change there is saved exactly like one on the dashboard, and the page always opens with the current values. Everything else stays on the dashboard.
- **VISE's create natives as a spawn fallback:** when ViceNet's own spawn path can't run (no script program on VISE's tick to make the task from), persistent NPCs and their cars are created with VISE::_CREATE_PED / VISE::_CREATE_VEHICLE instead, and ViceNet finds the new one at the spot (a ped of that model that wasn't there before; the car of that model) and treats it exactly as before. ViceNet's own path stays first because it hands back the exact entity.
- Dashboard: Settings → In-game apps shows whether the settings page and the phone app are available in your VISE.
- **Needs VISE 0.4.0 or newer** for the two in-game apps. The VISE inside your current Ignition install doesn't have ui_kit.luau or phone_app.luau in scripts\lib yet, so until it's updated nothing changes in game (the dashboard status says so). VISE marks the phone home-screen icon (phone.app_add) as untested in game and has no way to tell a mod the icon was tapped, so ViceNet doesn't add one: F2 opens the phone app.

## 2.0.27
- **Persist / Manage moved to the game's corner menu** (bottom right, where GREET, TAUNT and LOCALS show for the person you face), as the game's own interaction group (vise.gameui.group). The extra world prompt next to TALK is gone; TALK works as before. Facing someone shows "Persist" (or "Manage" once they're persistent); Persist makes them persistent with a game notice; Manage swaps the corner menu for Set/Remove Companion, Wait Here/Follow (companions), Get/Remove Contact. After a pick, nothing more shows for that person until you face them again; turning away closes the options.

## 2.0.26
- **Per-person options in the game's interaction menu.** Beside TALK on the person you face there's now a second option: **PERSIST** while they aren't persistent (picking it makes them persistent right away, with a game notice "{full name} is being made persistent"), and **MANAGE** once they are. MANAGE opens the game's own interaction group (vise.gameui.group) with only what applies to them right now: Set Companion or Remove Companion; Wait Here or Follow (companions only); Get Contact or Remove Contact. Each does exactly what the matching NPC action does. Settings → The game's own UI → "PERSIST / MANAGE beside TALK" switches it off. Needs VISE's game UI bridge for MANAGE (vicenet_ui.luau, as for notices).

## 2.0.25
- **Every ped model's job, fixed.** All 437 service, 111 police and 62 gang models (and the ambient and story models whose names say what they do) now map to the job they're made for, in a table built from the model names (companion/pedjobs_data.txt, tests/gen_pedjobs.py): s_f_y_aa_dancernine1ninecuban_00 is an exotic dancer (stripper) at the Nine 1 Nine club, s_m_x_aa_constructionworker_00 a construction worker, s_m_x_vd_policebike_00 a bicycle patrol police officer, and so on. The model's job always wins: over the old random pick, over a bio or quick bio that said otherwise (fixed on load for everyone already saved), and the AI is told it's fixed. Their usual day follows: a job at a named place (Nine 1 Nine, Burger Shot, The Vault...) works at that place; schedules that don't fit are rewritten. Crime (gangs, mafia, cartel) isn't treated as a workplace job any more, and cops, Coast Guard, Navy and firefighters are never sorted as office workers. Models whose names don't say a job (generic locals, mission extras) keep a guessed job that fits their look and money.
- **Companion map icons fixed:** companions brought back after a restart had no icon. Their icons are now the same kind of map icon as meetups, kept on the companion several times a second; ViceHook.log says whether each one was made.
- **Lines above heads, reliably:** a line from anyone close by stays ViceNet's own and shows above their head whenever they're on screen (decided every frame, not once when the line starts); only people further away use the game's subtitles.
- **Stutter checks:** a ViceNet frame over 40 ms is now logged with what took the time (it was 120 ms). The VIper bus is looked for 4 times a minute once there clearly isn't one. Measured: script ticks per second are the same as 2.0.20, and no VIper mods are loaded in your game, so the VIper support wasn't doing anything there.

## 2.0.24
- **Lip sync on the face is now optional and off by default** (switched off on update too). Turn it on in the dashboard: Settings → "Voices: tone and faces" → "Lip sync on the face (experimental, off by default)".

## 2.0.23
- **Lines above heads again:** with the game's own subtitles on (the default since 2.0.20), every line went to the bottom of the screen. An NPC close by and on screen gets their line above their head again; the game's subtitles are for everyone else.
- **Asterisks show in the text box:** what you type is drawn exactly as typed (the *roleplay* styling, which hides the asterisks, is only for NPC lines).
- **No error spam:** an error notice (AI provider errors, speech-to-text, anything that failed) shows once; the same error is muted for 10 minutes (numbers, models and ids don't make it a "different" error). When the connection is down, every network error counts as one: one notice, then quiet for 10 minutes.

## 2.0.22
- **Companions get a map icon** that moves with each of them (a location icon in the ally colour, not a waypoint: no route), named after them in plain text through the game's own blip naming (any length; the old borrowed-label trick only as a fallback). Icon and colour are on Settings → Map icons.
- **Every planned meetup gets a map icon** at the meeting place: individual and group meetups (a group is one icon with everyone's names), named with who, when, where and what it's for ("Meetup: Carmen, Rosa · Saturday at 9:00 PM · Pink Flamingo · drinks before the party"). It goes away by itself one game hour after the meetup's time (or when the plan is called off or expires): the icons are rebuilt from the plans every few seconds, so nothing has to remember to delete them. Up to 10 at once.
- **Lip sync on the face rig (experimental, on by default):** while an NPC speaks with their AI voice, their jaw opens and closes with the loudness of the line, on the game's own skeleton (FB_Jaw, with the lips, chin and tongue under it following), on top of whatever animation the face is playing. Built from the face-rig layout VIper documents for this game build; every game function it uses is byte-checked first, and any fault switches it off for the rest of the session instead of crashing. Settings → Voices: tone and faces → "Lip sync on the face". Dashboard shows whether it's on.

## 2.0.21
- **Voice import listens to the voices.** Before a voice from your Inworld / ElevenLabs account is catalogued, it says one short test line; ViceNet measures its pitch (man under ~155 Hz, woman over ~175 Hz), pitch movement and roughness, and a new **Listening** AI role (Gemini on OpenRouter by default: a model that takes audio) hears the clip and says its age, accent and character. Sex and age come from the sound, not the name (names like csv_anjavoice say nothing). The review step shows what was measured and heard; "Listen to each voice first" can be unticked.
- **Text box fix:** it no longer opens again right after you send a line. An E or F typed in the message (or the Enter that sent it) was being read as a press on the TALK prompt.
- **Native subtitles fix:** 2.0.20's settings check turned the new "native" subtitle mode back to overhead on every start. Fixed; set to native again on update.
- **VIper mods next to ViceNet:** ViceNet reads the VIper bus (the shared block every VIper mod in the game uses) and sees which VIper mods are running (dashboard row "VIper mods"). It only reads it.
- **Kidnap & Ransom support** (plugin, on by default, does nothing unless that mod runs): grabbing someone at gunpoint, shoving them in the car, the ransom call, a double-cross at the drop, letting them go, and the backseat ambush are narrated to the captive (and the driver) so they react in character; people nearby see it's a kidnapping. Read from the mod's own hotkeys (5 / 6, settable) and what's visible in the world: the mod posts no events of its own.
- **Crime Syndicate support** (plugin, on by default, does nothing unless that mod runs): reads the mod's saved state (Rep, safe, roster, jobs, Ops Log): new recruits, losses, jail, finished jobs and Ops Log lines become events; soldiers with you are named by their codename and know the crew. New actions: SyndicateCallBackup and SyndicateSendBackupHome (a crew member presses the mod's I / U for you), JoinSyndicate (O twice; the mod picks the best prospect within 12 m itself, ViceNet checks who joined and says so).
- **Two-person animations:** PairedAnimWithPlayer and PairedAnimWithPerson (hug, handshake, high five, kiss, hand over, slap, headbutt), lined up face to face and started together through the game's scripted-animation command (as the Paired Anim Player mod does it). Only pairs whose animation dictionaries the game has are offered; the list is editable in Settings.
- **Visitors drive out of the traffic:** a visitor's car takes the place of an ordinary traffic car you can't see (same spot, heading and speed) instead of appearing on an empty road; works for each car of a group meet-up too. Settings toggle.
- Crash this session: the host GPU device was removed again (larp 0x887A0005), not ViceNet.

## 2.0.20
- **Native game HUD instead of custom UI.** Notifications now use the game's own help text (top-left) and its titled message box for big notices; subtitles use the game's own subtitle line (new default subtitle mode "native", set on update). The textbox and the ViceNet phone stay custom. Every HUD function is byte-checked against the game build at startup; if anything doesn't match, ViceNet falls back to the old overlay automatically. Dashboard shows "Game UI (native)" status.
- **Weapons:** handing your gun to an NPC now really removes it from your inventory. New NPC actions: FireWarningShots (shoots into the air) and DropYourGun (drops the gun in their hands).
- **Own cars** now spawn painted in the colour on the NPC's car record.
- Not possible yet (honest): outfit "recognition" from drawables only gives raw hashes, not clothing names; real lip sync/facial rig needs direct per-frame skeleton writes and is a separate, larger job (existing facial animations still play). ViceNet runs as a VISE/LARP plugin, so it works under LARP-based launchers; VIctory/Darner-only setups would need a VIper-format shim.

## 2.0.19

- **Calls checked against VIper's argument notes:** every game function ViceNet calls that VIper documents was compared with its argument layout. One was wrong: turning someone to face you passed six arguments where the game takes five (ViceHook's header had it wrong); fixed. Following now uses the follow-at-an-offset task VIper documents (TASK_FOLLOW_OFFSET), with the old one as a fallback.
- **Formations and pace for your companions:** everyone following you keeps a formation: loose, line (abreast), column (single file behind), wedge (a V behind you) or circle (around you), at a spacing you choose, at your pace (they walk when you walk, run when you run, sprint when you sprint) or a fixed walk / run / sprint. Set it in Settings → Companions, type `/formation wedge 2.5` or `/pace walk` in the text box, or just tell them ("line up behind me", "spread out", "keep up", "slow down"): new SetFormation and SetPace actions. Companions know how they're walking with you. Changing it re-forms the group right away.
- **Story state from the game:** Jason's and Lucia's Criminal Profile (Psycho / Violent / Hardened / Professional) and how their relationship stands (Running on Empty ... Hot Together, or broken), read every 5 s with read-only script commands VIper documents. Strangers read your demeanour from your criminal profile (a Psycho makes people nervous, a Professional reads as money and control); people who know you also know how you and your partner are doing. Shown on the Dashboard ("Story").
- **More game events** (the ones VIper raises that ViceNet didn't): you pulling out or putting away a weapon, switching between Jason and Lucia, reaching your GPS destination. VIper's events work the way ViceNet's do (comparing what the game reports from one moment to the next), so there's nothing more reliable to take from it there; these fill the gaps.

## 2.0.18

Game functions checked against VIper's notes (github.com/viper-community/viper documents the argument layout of ~200 of the game's script commands). ViceNet calls them through VISE's own native call by hash, so it keeps working on any VISE-based launcher; no VIper needed. Only the hashes and argument layouts were used (no VIper code).
- **Knocked out vs dead:** the game's own death state (alive / downed / dying / dead) is read for anyone hurt. A downed person is no longer counted as dead (no death event, no "deceased" for a persistent NPC); it's a "knocked out cold" event, and they only groan until they're up.
- **Handing you a gun for real:** when an NPC gives you their gun, they drop it at your feet (the game's own weapon drop), so you can pick it up. The other way round (you arming an NPC) still isn't possible: no native puts a weapon into an NPC's loadout.
- **Car condition:** flat tyres and doors left open on your car are read once a second; people riding with you notice ("the car has a flat tyre", "the trunk is open while you're moving").
- Looked at and left out: VIper's subtitles, help prompts, menus, giving weapons and outfit editing go through game memory addresses for one exact game build (not script commands), so they'd break on other launchers/builds; reading interior names and clothing needs name lists the game doesn't provide.

## 2.0.17

- **Dashboard AI calls while paused, for real:** every non-GET request to the dashboard's own API (everything but the mod API, /api/v1) now counts as you clicking, whatever headers the browser sends (2.0.15 relied on the Referer/Origin header). Unit-tested: a dashboard POST gets its AI call with the game closed.
- **Job and usual day agree:** the work places offered for someone's usual day fit their job (construction: job sites and industrial yards; cooks and bartenders: food places; retail: shops; hotel staff: hotels; nurses: clinics; office jobs: businesses...). If you found them working, where they stood is their workplace and comes first. A work place the model picks that doesn't fit the job is swapped for one that does, and usual days written before this that don't fit (the construction worker at the travel agency) are written again.
- **Speed & cost on the AI Calls page:** for the last 15 min / hour / 4 hours / today: calls, failures, average / median / slowest-5% latency, tokens in (cached) / out, TTS characters and cost, per job and per provider + model, plus cost per hour of play. Chat costs are what the provider reported; TTS costs are estimated from the characters and the price per million characters you enter there. Each call in the list shows its cost; slow ones are coloured.
- **Account voices on the Inworld / ElevenLabs tabs too:** the "Inworld voices… / ElevenLabs voices…" window (2.0.15) is now also at the top of the tabs with Bulk clone, not only on Designed.
- **The dashboard always shows the running version:** next to the ViceNet logo, and the page is never cached by the browser (a new ViceNet.exe always serves its new dashboard).

## 2.0.16

- **Everyone following you is a bodyguard:** FollowPlayer (and anyone who joins you after a visit, an errand or a session restore) gets the bodyguard package: has your back in a fight, follows, rides along. The plain follow package isn't used for the player any more.
- **No more re-asking:** every person keeps what you've told them about yourself ("I'm a banker", "I do offshore banking for the government", where you're from, single...) in your words, and the questions they've already asked you. Both are in their prompt while they talk or text with you ("you KNOW this; never ask again") and in the Agency prompt. Kept on their record across sessions.
- **Agency calmed way down (it was firing a topic every ~30 s):** each lens asks every 8 real minutes (was 2), waits 15 after a topic lands (was 3), at least 3 minutes between any two cues (was 25 s), forcing 0.1 (was 0.5). New: one person brings something up at most every 8 real minutes, and only in a lull (nobody's said anything to them for 75 s); never a question they already have the answer to, never a plan right after another plan. Your saved Agency pacing settings are reset to the new defaults once.
- **Companion chatter waits for a quiet moment:** the Game Master's companion check-ins skip while you've talked in the last 45 s, and no longer nudge toward "what's next".
- **Timing:** all of these (Agency, chatter, cooldowns) run on real time; meetings, plans and other scheduled things run on the game clock.
- **Contacts stop whining about being ignored:** texts never complain about being ignored, left on read or not hearing back, and a text that needs no answer can get none (NO REPLY). Vice Hearts: affection only starts dropping after 8 real hours of play without contact (was 2).
- **Their own car or not:** anyone in a vehicle knows whether it's theirs (the car ViceNet spawned/tagged for them, or the same make and model as theirs), the player's, or someone else's (and what theirs is).

## 2.0.15

- **Dashboard buttons work while the game is paused or closed:** anything you click on the dashboard (Design Bio with AI, regenerate, voice cataloguing, bulk clone...) runs its AI calls right away; only the game's own background calls wait for you to play.
- **Account voices, done properly (a window, step by step):** Voices → Designed → "Inworld voices…" / "ElevenLabs voices…" opens a window. 1) It reads every voice in your account and shows which ViceNet doesn't know yet (filters: not in ViceNet / already in / made by me / everything, search, samples to play). 2) The AI writes a description and a speech style for the ones you tick (how that voice talks: that's what NPCs are matched on), in batches, with a progress bar. 3) You review and edit sex, age, accent, speech style and description, untick any. 4) They're imported into the voice library. Deleting voices from your account is in the same window. 
- **Bulk clone in a window too:** which game voices are ready, cloned or still recording; then cloning one by one with progress and each voice's result, with the provider's whole error and the usual causes. Failed voices are retried when you ask.
- **Errors are shown in full:** error popups wrap, stay up longer and close on click; clone errors in the voice tables show the whole message.
- **Followers stay with you:** someone following you only picks things to do near you and in the same building (never the bins out back). While they're off doing it: if you're not within 6 m when they get there, or you walk off (12 m), or you go inside without them, they come back to following you.
- **Getting out at the destination:** a follower riding with you who gets out (LeaveVehicle) is let go of for a few minutes instead of being put straight back in your car, and walks into the place the GPS was set to. Companions now only ever get into a free passenger seat (never one someone is in), so nobody gets dragged out of the car.
- **Overlay flicker with the game's phone out:** fixed (the phone slowed ViceNet's updates enough that it briefly thought the game was paused, hiding and showing the overlay). The overlay also waits half a second before hiding.
- **Pause menu / map:** ViceNet.asi now sends only a tiny update every 2.5 s while the game is paused, and Omnisight never grabs the screen while paused, on the map or with the phone out (a screen grab makes Windows read the frame back from the GPU).
- **Less sanitized NPCs:** everyone has their own specific kind of crazy (a fixation, a habit in how they talk, a thing that sets them off), built from large lists and checked so people almost never share one; gang members, addicts and street people get darker ones. The dialogue rules now ask for crude, funny, petty people who swear a lot and throw insults around casually (friends roast each other hardest), and ban greeting-card wisdom, praying, "God's plan" and Bible lines unless someone is actually religious. Starting traits are less polite (patience, propriety and respect lower; humour, judgment and confrontation higher). Women's delivery is no longer "warm and sweet" by default.
- **Less moaning about aches:** the "you're hurt" note now only applies to someone ViceNet actually saw get hurt (or who's near death); plenty of people spawn below full health and they were all complaining about being sore.

## 2.0.14

- **Friends stop texting the same openers:** every contact's line for the Game Master now lists the conversations that person already started (their earlier opening texts), and they must bring up something new. A new text that's still too close to an earlier opener (same content words) is thrown out and asked for again once; if it repeats again, nobody texts that time.
- **Traits fit the ped type:** gang members (g_ models, gang and criminal groups) are kept short-fused, aggressive, confrontational, vengeful, distrustful and impatient; addicts (tweakers, junkies) twitchy, erratic and quick to snap; vagrants (`a_f_x_aa_vagrant_...`, homeless groups) rough, suspicious, quick to anger and usually using. Whatever the trait writer says, their values stay inside those bounds (with some spread). Bios and the quick bio are told it too, and a stranger walking up to them is met in kind (suspicion, a hustle, a "the fuck you want?") instead of a friendly chat. Traits you set by hand on the dashboard are left alone.
- **Text box:** Left/Right pick who you're talking to straight away (no Down first); Up opens the menu.
- **The game's phone and the map are fast again (should be):** ViceNet's overlay window is now only on screen while there's something to show. An empty full-screen overlay kept Windows compositing every game frame, which slows heavy UI like the phone and the map transition. While the pause menu/map or the game's phone is up, ViceNet.asi steps back to a slow snapshot only: no head or speaker positions, no TALK prompt, no menu polling, no lip-sync lines. The "ViceNet Messages" hint shows once a session instead of each time the phone comes out.

## 2.0.13

- **Voice import, finished:** Voices → Designed → "Voices in your account" now loads your whole account by itself, page by page (both Inworld and ElevenLabs page their lists; before, only the first page was read). Each voice shows its kind (Inworld system / instant clone / designed / pro clone; ElevenLabs premade / cloned / generated), sex, age group, accent, language, a playable sample where the provider gives one, and whether it's in the library, with a filter and "only my voices". Import runs in the background with a progress window (reading pages, then adding, a bar and counts) and ends with the list of what came in, what was already there and what was skipped and why (non-English voices). Three ways in: my voices (cloned/designed), selected, or everything including stock. Imported voices show in The voice library table (with their sample and a "remove from library" button that leaves the account alone). Sex and age now come from the provider's own fields first. Every import and delete is written to ViceNet.log.
- **Posture and place shape who people are:** the first time someone is seen, ViceNet notes what they're doing and where. Twerking or dancing (`lite stand joh makeitrain far`), partying, drinking with others, or being in a bar or club (Bar Jack of Hearts) makes them very social: their seeded traits, the trait-writing prompt and a floor afterwards keep them friendly, talkative and extroverted; the quick bio hears it too. People who work somewhere social (bartenders, servers, dancers, bar/club jobs on their usual day) are used to chatting with strangers. They chime in more, and dancing right now makes anyone chattier.
- **Game-named characters keep their names:** story, cutscene and unique characters (cs_, csb_, ig_, u_ ... models) get a name check first: `cs_jada_watts` is Jada Watts from the start, everywhere, and no model renames them. Generic models (`ig_bartender_01`, `cs_cop_02`) still get a generated name.
- **Ages fit the game's group:** models with no age letter (`a_f_x_...`) now take the age band from the population group: OLDER_POP is 50-80 (it was coming out 21), TOURIST_MID_OLD 40-75, TOURIST_YOUNG 18-30, OLD_MONEY 40-80. Existing people are moved into the band.
- **New plugin: Drunkness** (on by default; Plugin Hub). Each NPC who has said a line has a drunkness 0-100. Actions IncreaseDrunkness (they drank), DecreaseDrunkness (water, food, coffee, time), ClearDrunkness, SetDrunkness. The drunker, the more talkative, louder, funnier and sloppier they are, with slurred words in their lines (so the voice slurs too); they also chime in more. They sober up over time (setting). ViceNet_DrunkPackage tags the drunk ones. People ViceNet doesn't keep lose it when they leave the area. Their walk can't stagger: GTA VI's movement-clipset natives aren't known.
- **Plugin metadata API:** plugins and mods define their own per-NPC fields (`POST /api/fw/meta/define`), read and write them (`GET/POST /api/fw/npc/meta`), with min lines spoken, clear-on-leave and ranges; `get_meta()` in templates; a "Plugin data" table on each NPC's page to set them by hand. A talking NPC missing a field gets its default. docs/API.md has it.
- **Who reacts:** the people the speaker is with go to the top of the list and usually react (sometimes even to a line said to you); people on another floor (more than a few stairs up or down, steeper than a ramp) go last and rarely join in. Being out with friends is no excuse to brush off someone new.
- **At work = with nobody:** someone standing at their own workplace when their usual day is written is working, not "with" the customers around them; staff only count as with someone the game groups them with or who shares their car. The NPC page's "with" names are links to each person's page, with their IDs.
- **Unique characters are moved, not duplicated:** when VisitPlayer, a meeting, a recall or a story visit needs a story/unique character who's somewhere in the loaded world, that one copy is moved out of view near you instead of a second one being spawned; a character tied up in a mission can't come.

## 2.0.12

- **Passengers know where you're driving:** while you drive with someone riding along, ViceNet reads your map waypoint every 3 s. Whenever it's set, moved or cleared, it's named locally (the nearest named place and its district, else the street) and everyone in the car has it in mind for the whole drive: where to, how far, roughly how long ("heading to Podium Sports (Tequesta): about 1.4 miles away, roughly 3 min"). No GPS set: they may ask once, then just ride along. A place an NPC put on your GPS keeps the name they used. New `player_destination` event.
- **People out near you aren't coming at you:**
  - The ambient run-in (someone persistent in their usual part of town) no longer walks up to whoever is next to you. They walk to a spot off to the side, about 15 m away, and then either talk to themselves about something in their life, take a phone call about a problem, show up with a friend and talk with them, or (if someone they know is around and not right next to you) go over to that person. Then they wander on. Walk up to them and it's a chance run-in.
  - Someone coming by to see a person near you no longer runs the full "visit the player" routine (spawned behind you, walking past you, shouting across). They come from the far side of the person they're seeing, walk over, and the two talk.
- **Crashes:** the last eight game crashes (including the gunfight and the police chase) are all the same thing in the crash log: `host GPU failure: device removed (0x887A0005)` - the graphics driver dropped the GPU under the game's renderer. That includes the 01:28 crash that 2.0.10 blamed on the gun hand-off. No ViceNet code is in any of those reports. As a precaution, ViceNet's overlay now redraws at most 30 times a second instead of 60 (each redraw makes Windows re-blend it over the game on the GPU).

## 2.0.11

- **Leonida world knowledge, the full pipeline:** your world_knowledge pack (global lore, regions and counties, the entity registry of brands, businesses, institutions, car makers, public figures, crews and jobs, plus the live-world-state files) is built into ViceNet.exe: 133 records.
  - **Retrieval happens locally, per NPC, per line.** Nothing is sent wholesale. Access comes first: private records (the story characters' backgrounds) never reach ordinary NPCs, gang records only reach gang members, and unverified names only count when someone says them. Then each record is scored on whether it was just named (counted whole-word, and capitalised for names that are also everyday words like Western or Patriot), the NPC's job, and where they are. That score is weighted by familiarity: locals know their area well, the same county less, the rest of Leonida only vaguely ("Only vaguely, from what you've heard:"). At most two records come from any one source.
  - **The whole prompt's knowledge is cut to a budget:** 1,600 characters and 12 entries by default, both on the Settings and World Knowledge pages. Typical small talk carries a couple of local facts; naming a brand or the cops brings those in.
  - **Live world state (time, weather, events) still comes from the game.** The pack's dynamic/ files (news, rumours...) are read when filled, rumours are marked as such, and expiry follows the game clock.
  - **Texts get world knowledge too**, but only what the texts bring up (they're somewhere else).
  - **Bios** draw on the jobs typical of the region they're met in.
  - **The pack's awareness rules** (what you know and don't, local names, no invented officials or gangs, your own life and limits) are in the cached part of every dialogue prompt.
  - **Developer-only material never reaches NPCs:** the real-world car analogues, status notes, "verify" remarks and game-meta text are left out.
  - **Your own edited copy wins:** put the pack folder at `plugins\ViceNet\world_knowledge\` and press Reload on the World Knowledge page. That page's tester now shows exactly what one NPC would get for a given line.
- **Gun hand-off:** confirmed there's no native available here that gives a ped a weapon. Left as the ledger-only hand-off from 2.0.10.

## 2.0.10

- **Crash fix (giving an NPC your gun):** the hand-off pulled the gun object out of your character's hands while you held it, and the game crashed about 10 s later. It no longer touches your loadout at all. There's also no native available to plugins that puts a gun into an NPC's hands, so the hand-off is now honestly a ViceNet-ledger one: they "have" it (and remember they can't draw it), you keep yours in the game.
- **Making friends is a real pathway now:**
  - Talking used to move how much someone likes you by half a point a line, however it went. Now every line an NPC says back to you carries how your line landed with them (-3..+3, never spoken), and that moves their affinity for real.
  - Each person has a way they like to be talked to, from their traits: what wins them over (banter, being asked how they are, a nice car, manners, flirting back...) and what puts them off (cheesy lines, nosy questions, crude talk...). They don't say it; they show it and leave hints.
  - Everyone is open to a conversation in their own way: a shy one gives short answers but doesn't shut a friendly stranger down; a guarded one makes you work for it.
  - Right after an introduction they end with one question or remark that hints at who they are ("You always walk up to strangers like that?", "Is that your car?").
  - Warmed up enough, they may offer their number themselves; asked too early, they deflect in their own way.
- **Cars people get in and out of:** events now say which car (make, model, kind) the player or an NPC got into or out of. Getting out of the driver's seat with no sign it was taken from anyone (nobody got out of that driver's seat just before, nobody was pulled out) means people assume it's that person's car; getting behind the wheel right after someone else got out of it reads as "doesn't look like theirs". (Colour isn't reported to plugins, so it isn't described.)
- **"Put it in the GPS" sets your GPS:** riding in your car, an NPC can no longer use DriveToLocation (they'd try to drive there themselves); ChangeDestination - which puts the place on your map while you keep driving - is described for exactly "put it in the GPS / put the destination in / give me directions".
- **Text timestamps:** every text is stamped in game time: "just now", "12 min ago", "3 hours ago" within 12 hours, "Today, 9:41 AM", the weekday and time within a week ("Saturday, 9:41 PM"), the full date before that. On the in-game phone (above each run of messages) and the dashboard.
- **Nobody left frozen after getting out of your car:** someone who isn't following you gets on with their day once they're done talking - their usual spot for this hour, else they wander off.
- **Fuel:** not possible - there's no native here that reads a vehicle's fuel level, so NPCs can't know it.

## 2.0.9

- **Drivers know when they keep crashing:** every new hit a driver's car takes is counted. Two in the last 90 s goes in their prompt; the third makes them say something about it (new `npc_keeps_crashing` event), and they remember it.
- **"Close enough", the way people judge it:** 100 ft from a place is there; 200 ft is close and counts once the car's been crawling a few seconds; 300 ft is good enough when traffic is bad (lots of cars around and barely moving). Drivers also have how far they are, in feet, in their prompt.
- **Park, then walk in:** a place's point is often inside the building, so drivers aimed straight at it and drove up onto it. They now aim for the road in front of the place, pull over and brake to a stop (new `park` action) by the distances above, get out and walk the rest. Applies to rides, DriveToLocation, and NPCs travelling in their own car. On a ride, an NPC passenger gets out and walks in; the driver does too when it was their own destination, and otherwise waits parked.
- **Talking takes one press:** the TALK prompt is re-armed the moment it's used (the game could leave a used one "done", so the next press did nothing), it no longer drops and re-registers on every small turn or when a name arrives, and an F press the game misses while the prompt is up still counts after 350 ms.
- **Hostile people don't fight on your side:** FightAlongsidePlayer is never offered to someone fighting you, whom the game has hating/disliking you, whom ViceNet has as an enemy, or who's on a visit to hurt you (new `is_hostile_to_player` decorator).
- **Bringing a friend after arriving works:** the friend kept the name they were called by ("Lainy" was being renamed by the persist step, so the NPC kept waiting for someone who'd already shown up), a friend coming from elsewhere is no longer given up on the first second they're out of range, and when they get there it's said: the host introduces them and they say hi (new `friend_arrived` event).
- **"Let's go do something" is rare now:** the Agency activity lens asks only 30% of the times it's due, at most once every 20 minutes (both on the Agency settings page), never as a forced filler line, and not while an earlier suggestion is still open, a ride or visit is in progress, a plan's coming up in the next two hours, or you're wanted or fighting. Only one Agency ask runs at a time now (several used to land within seconds of each other).

## 2.0.8

- **A real car-control menu for passengers, not just a station skip:** holding the hotkey that opens the game's own radio wheel (it only opens for the driver - no native here can force the real one open for anyone else) now opens ViceNet's own small menu instead: pick a radio station directly (it jumps straight there, worked out as a number of forward skips, since there's still no native to tune to one by name), or windows up/down, or lights on/off. Up/Down to choose, Enter to apply, Esc to back out. The dedicated next-station control still does a quick single skip, tap-style, same as before.
- **NPCs stop pitching a new plan mid-trip:** the background "something's on their mind" system (Agency) was suggesting a fresh activity on its own clock, with no idea the player might already be mid-ride to somewhere. It now skips the "suggest something to do" lens entirely while a ride's in progress, and everyone in the car (not just the driver, who already got this) is told they're already committed to the current trip, so conversation stays with it instead of jumping to something else. Normal chatting, bringing up what's on their mind, and phone-based plans are untouched - this only stops a new activity getting pitched over the top of one already underway.

## 2.0.7

- **Passenger radio control, for real this time:** the typed `/radio` command is gone. Instead, the plugin now reads the game's own radio control (whatever key, mouse button or pad button it's bound to - the same one the driver uses) directly, every tick, while you're in any seat other than the driver's, and skips to the next station on your behalf. The game itself only answers that control for the driver; this reads it independently so pressing or holding it as a passenger does something. Still only a "next station" skip (no native exists to jump to one by name), same limit as before - but now it's the actual hotkey instead of a typed workaround.

## 2.0.6

- **Dead or unconscious NPCs don't talk:** someone down and barely conscious only groans (no dialogue) until they're back up.
- **Picked up / put down, and guns pointed:** new events for the player picking an NPC up and setting them back down, and for a gun (player's or another NPC's) pointed at someone — they react to it.
- **"Hot" words get dissuaded:** a distinctive word 3+ people have used in the last 30 minutes is stored as a real memory for everyone nearby ("people keep saying this, say it your own way"), not just a standing prompt note, so it's recalled and fades the normal way.
- **Meetings can be planned for a named day, not just a time:** "Saturday at 9", "next Tuesday evening" now work for individual meets, group meets, visits and rides, not just "in 2 hours" or "tomorrow at noon".
- **A "no" is a no:** if an NPC's reply (by text or in person) is actually turning a meet-up/visit/ride/group-meet down, the action no longer fires anyway. Prompts also now tell the model explicitly not to attach the ACTION line when declining.
- **Passenger seat: who's really driving:** crash and accident reactions, and the world-state text, now correctly name whichever of you (player or NPC) is actually behind the wheel, instead of always blaming the player. A duplicate "a car just crashed nearby" event for your own crash is suppressed.
- **Car controls work as a passenger too:** `/windows down`, `/windows up`, `/lights on`, `/lights off`, and `/radio` (skip to the next station — there's no native to tune to one by name, so that's the limit) work from the text box no matter which seat you're in.
- **NPCs know their own health:** low health now comes with specific hurt body parts and a dislike of running, fed into every line nearby, not just a one-off note.
- **Greeted, not randomly chatted at, on return:** an NPC who walked off or finished an action that took them out of range now greets you (or responds normally about what they just did) instead of opening with an unrelated topic.
- **Less fixation on one topic:** an NPC repeating the same word/interest across their last several lines is now told to drop it (separate from, and in addition to, the existing no-repeats guardrails).
- **Character Generation LLM actually used:** quick bios, schedules, traits and persona names now route through the Character Generation role exclusively (falling back to Meta only if Character Generation has no provider configured), instead of defaulting to Meta.
- **Dashboard: import / mass-delete voices:** a new card on the Voices page lists every voice already in your Inworld or ElevenLabs account, lets you import the ones ViceNet doesn't know about yet (so they can be assigned to NPCs), and lets you bulk-delete voices from the provider itself.
- **NPCs showing up in a car for visits, more reliably:** the road-node lookup this depends on can go unavailable for a whole session (an unhooked or faulted native); when that happens, car visits now fall back to spawning the car along a straight line out of sight instead of giving up and walking the NPC in on foot. Also stops burning a 3-second wait per attempt once that lookup is confirmed dead for the session.
- **Pulled out of the car vs. got out:** a new `player_pulled_out` event fires when you're yanked out, distinct from a normal exit.
- **Aware of your wanted level:** NPCs near you now carry an ongoing note of your current wanted stars (cops may show up, risky to be seen with you), not just a one-off reaction at the moment you're busted or wasted.

## 2.0.5

- **Persistent NPCs can die for good ("Persist after death", on by default; Settings, and per NPC on their page):** when the game reports a persistent NPC dead (not despawned):
  - they're marked deceased: highlighted in red on the dashboard (NPC list, a "Deceased" filter, a banner on their page with how and when);
  - the new `npc_death` event goes out on ViceNet's event bus (vn_id, name, cause, by_player, place) for triggers and mods;
  - the narrator always says it (direct narration), and the people around react out loud;
  - they and everyone who knew them get a memory of it;
  - nobody brings them back: no respawns, recalls, visits, rides or texts;
  - their chat moves to **Archived chats** on the phone (in game: a row at the bottom of Messages; on the dashboard's Phone page). Texts to them aren't delivered.
  With it off, a death is handled like a despawn, as before.
- **Bodyguards are wanted with you:** they no longer get the "no law role" flag, and they join your partner's relationship group (Lucia's / Jason's, learned when the partner is with you; yours until then). When you're wanted, the police treat them like your partner.
- **Passenger seat, take 3:** the car next to you is now found from ViceNet's own drivers (the game's "closest vehicle" lookup can skip cars with someone in them, so E/F still went to the game and you jacked the driver).

## 2.0.4

- **Dismissed means dismissed:** stopping a follower now undoes everything that could keep them on your tail, even when ViceNet had lost track of them as a companion: your ped group, a pending get-in-the-car-and-follow, a car escort behind you, their ride. Someone in a car drives off; on foot they wander off. An errand that ends later no longer puts a dismissed follower back on your tail.
- **Hit by a car, they say something, every time:** when someone you know (a follower, a companion, anyone ViceNet knows) gets hit, they always react out loud, in pain and shock (and at you, if you were driving). The narrator still describes it when narration is on.
- **Accident scenes get a reaction:** when someone gets hit, a car or bike crashes, a car rolls over or catches fire near you, the people who saw it react out loud: your companions first, then whoever is closest. The first one always speaks, a second one half the time, and they remember what they saw.

## 2.0.3

- **You can get out again:** the key that gets you out of a ViceNet driver's car was being caught by the "hop in, don't carjack" handling and put you straight back in. It now leaves you alone while you're in a car, while the exit key is still held, and for 2.5 s after you get out.
- **No more floating NPCs and cars:** someone (or a car) spawned away from you could hang in the air because the ground there wasn't loaded yet. Spawns now load the world's collision around themselves and drop, and cars are set on their wheels once the ground is there.
- **Riding in their car, they know where they're going:**
  - When you get in as their passenger and you've marked a place on the map, they drive you there.
  - Otherwise they ask where you want to go; if you don't say (or mark it) within about 25 s, they go where their day takes them (their usual spot for this hour, else home) and tell you where that is.
  - New `SetRideDestination` action: the driver sets or changes where the two of you are going (what you asked for, or where they're headed) and drives there; your map waypoint follows.
  - Their prompt says who they're driving and where, so they always know.
  - Get out on the way and the ride ends: they stop and say something.

## 2.0.2

- **No more carjacking your friends:** E or F (tapped or held) next to a car one of ViceNet's people is driving now never reaches the game: ViceNet seats you in a free passenger seat itself, and keeps steering you there for as long as you hold the key. Strangers' cars work as before.
- **Seats:** new `SwitchSeat` (another passenger seat, or a given one) and `TakeDriverSeat` (slide over to the wheel when nobody's driving) actions. `LeaveVehicle` (get out of the car) says so more clearly, and stops first when driving.
- **Following you by car:** `FollowPlayerInCar` gets their own car first (spawned if it isn't nearby) and drives it, so one ask is enough.
- **Waiting in their car, and you take another one:** they stop waiting, assume you're going where the map says and follow you there.
- **Friends come along as companions:** when a friend (or someone who knows and likes you) follows you, they get the companion/bodyguard package instead of the plain follow package.
- **NPCs know what they're doing:** their prompt lists their current packages more plainly and the actions they took in the last 45 minutes (with details), so they don't repeat them or forget them.
- **Their car is on record:** a car spawned for an NPC (or tagged as theirs) is stored on their persistent record, so they go back to that car.
- **Visits:**
  - Coming after you: VisitPlayer has `"intent": "hostile"` (only for someone who really has it in for you), and the Intel Director has a new story (off by default): an enemy comes looking for you. They start further off (150-260 m by car, 65 m on foot), send no texts, and attack when they reach you.
  - Off-road: when you're far from any road, their car is parked by the nearest road and they walk the rest of the way from closer by. Near a road, they drive up and park next to you, as before.

## 2.0.1

- **README rewritten in SkyrimNet's layout:** what ViceNet is, a five-step install (download from GitHub Releases, run `install.bat`, start your game in your usual launcher, open http://localhost:8080 and follow the Setup Wizard, press F3), choosing an AI (OpenRouter, your own cloud account, or local), highlights, then the full reference. New contributing and support section. INSTALL.txt has the same short steps.

## 2.0.0

- **Pick who you're talking to, under the text box:** everyone near you is listed by name under the text box. Press Down to select the row, then Left/Right to pick someone (highlighted teal). Your message goes to them, even after they walk away (they answer from up to the snapshot range; out of range, you're told they're too far to hear you). "Auto" lets ViceNet decide again. The pick stays until you change it.
- **The version shows in game:** on the phone's status bar and above the text box (and in the F3 menu header, as before).
- From now on every change request gets its own version number.

## 1.31.0

- **Roleplay stays roleplay:** asterisks are checked and fixed before anything is shown or sent to the voice engine (doubled `**`, empty pairs and a stray last `*` are cleaned up). A `*beat*` that wraps onto the next line is closed and reopened on each line, so the colours can't flip any more (pink italics = roleplay, white = spoken).
- **Less roleplay:** beats only when they add something. Most lines have none, and two lines in a row with beats drop the next one.
- **Tone isn't spoken:** a tone word that leaked into a line ("Dry *checks phone*…") is removed. The tone still drives the delivery (Inworld markup, ElevenLabs settings).
- **Dismissing followers works:** StopFollowing, removing a follow or bodyguard package on the dashboard, or dismissing them now really stops them. The conversation package no longer walks them after you, and packages aren't re-added for someone who was dismissed.
- **Their own car:** a new `UseOwnCar` action. If their car can't be had, they say why in their own words instead of grabbing any car (or a bike on the beach).
- **Visits by car:** several starting points are tried, and the car and driver must really appear in the game. A visitor who never shows up is spawned again on foot, out of sight. If the visit still fails, they text you that they can't make it and remember they're not there. No more "I'm here, waiting" with nobody there.
- **NPC-to-NPC meetups:** when two NPCs agree to meet each other, it's their plan (`PlanMeetup`), not a meeting with you. MeetPlayer, VisitPlayer and PickUpPlayer aren't offered when a line is said to another NPC. If you come within the meetup radius of the place in the hours after the time, both are there from their persistent profiles, one walking with the other. Radius and window are in Settings; the list is at `GET /api/meetups`.
- **Chance run-ins:** a persistent NPC who knows you and is out living their day knows they didn't come to see you. They greet you like a run-in ("Oh hey! Didn't expect to see you here. What's up?").
- **Agency doesn't assume:** proposals are questions; nobody acts as if you agreed. Every topic raised is buried: no companion raises it (or a reworded version) again. The buried list is kept per save chain.
- **Intel Director doesn't repeat itself:** gossip about the same event, the same phone call and the same visit happen once. Chance encounters treat last time as settled background.
- **Live Feed → AI call:** click a spoken line or text in the Live Feed to see the AI call that wrote it: the request, the reply, tokens (prompt, completion, cached), cost and latency.
- **Phone:**
  - Remove a contact or delete a group chat: Delete twice on the in-game phone, or the buttons on the dashboard's Phone page (`DELETE /api/v1/phone/contacts/{id}`, `GET`/`DELETE /api/v1/phone/groups`).
  - The status bar shows the day of the week from the game ("Wed 18:45"), and NPCs see it in their phone context.
- **Calling the police takes time:** CallPolice now says they're calling, and the report (your star) comes in 6-30 seconds later. It doesn't come if they're killed first or you're already wanted. A `police_called` event is fired when it goes through.
- **No nagging about the car:** a driver waiting for you to get in reminds you at the Game Master's follower pace (at least every 45 s), not every 10 s, and not while you're walking up.
- **Less repetition (guardrails):**
  - Their own last 25 lines are checked (was 12) with a lower bar. A distinctive four-word phrase from one of their last 10 lines counts as a repeat, so the line is rewritten or dropped.
  - An opener they used in their last 4 lines ("Look,", "Man,", "Yo,") is dropped.
  - Each dialogue call gets their last few lines with an instruction to say something new: no reused openings, phrases, jokes, questions or topics.
- **Group chats come up in person:** NPCs know what was just said in their group chats (the last 45 minutes) and can bring it up when you talk, or talk about it with another member of the group. A member who's with you when a text comes in sometimes reacts out loud ("did you see what Dani just sent?").
- **Hop in, don't carjack:** pressing the enter key at the car of someone ViceNet is driving (a follower, a ride, a visitor, any persistent NPC) puts you in a free passenger seat instead of pulling them out. Strangers' cars work as before.
- **Long lines over heads page through:** an overhead subtitle longer than three lines shows the next part as it's spoken.
- **Lip sync:** the talking facial clip (`PLAY_FACIAL_ANIM`) now fills in whenever the game's own silent line isn't moving the mouth, and it's retried once its animation dictionary loads. Still experimental.
- **Voice design limits (Inworld):** designs are spaced 65 s apart, a 429 waits as long as Inworld says, and when the account's custom-voice limit is reached the closest existing voice is used. One notice instead of a stream of errors.
- **Plugins:** all plugins are marked experimental. Sever and Intel actions show their real eligibility and have the parameters they need (DemandPayment `deadline_min`, partial ForgiveDebt `amount`; BorrowFromPlayer only after you've sent them money). Vice Hearts: far fewer couples, fewer engagements and marriages (none for the young), and varied ways they met.
- **Docs:** the README covers installation, how ViceNet works and exactly what leaves your computer. New [docs/ACTIONS.md](docs/ACTIONS.md), [docs/TRIGGERS.md](docs/TRIGGERS.md) (generated from the code) and [docs/API.md](docs/API.md). ViceNet is now MIT-licensed ([LICENSE](LICENSE)).

## 1.30.0

- **Roleplay in asterisks:** `*looks Jason up and down*` in a line is acted, not said. NPCs use short beats in most lines to show how they feel and what they do.
  - Shown in italics, light pink, in game (subtitles, overhead lines, the phone) and on the dashboard (Live Feed, conversations, phone threads, NPC history). A line that's only a beat has the speaker's name in pink too.
  - Never voiced: a beat-only line has no audio. Beat-only lines can still carry actions.
  - The player's own *beats* (typed or texted) are understood as things they do.
- **Never heard but not seen:** whoever talks is made visible (the game sometimes left a spawned or respawned ped hidden), and ViceNet's own people near you are kept visible.
- **Late for a meeting:** when you've been at the meeting point for over a minute and they aren't there, they drive over (spawned out of sight, park, walk up) and then follow you. Nobody is placed or spawned at the meeting point in front of you any more.
- **Plans for later remember what they're for:** when a plan is made, the conversation is boiled down to the plan ("a day or two in the Keys") and, for a ride, the destination. It's kept on the plan and in their memory, and used when the pickup or visit starts.
- **LocalInteraction:**
  - Something done is done: the person remembers it, it shows as done in their list for 25 minutes, and they can't do it again.
  - At a counter with staff (or someone working there) they walk up and order out loud from that person, who answers.
  - Nobody disappears where people are around: open-air places with staff and customers count as places you can walk into.
  - Followers who step away know you're waiting and that it's fine: no guilt or tension about it. The Agency lenses know too.

## 1.29.0

- **Pick up where you left off:** when the game is started again, the people who were following you or guarding you come back. They're brought back out of sight next to you, walk up and keep following or guarding. A follower becomes a persistent character after two minutes of following, so they can be restored. A persistent follower the game drops during play (despawned, not dead) is brought back too, once every 3 minutes at most.
- **Visits while you're driving:** if you're going faster than 10 mph, the visitor comes in their own car and drives after you, shouting out of the window to get you to pull over. Once you slow down, they pull up next to you, get out and walk up.
- **VisitPlayer `by`:** a new optional parameter (phone action, API). With `"car"` they're spawned in their car out of sight, drive to a spot at the curb near you, park, get out and walk up; with `"foot"` they walk. Someone already within 250 m isn't spawned again: they come as they are. Visitors in a car now park at the curb instead of using the "any means" task.
- **Where they came from:** visitors know where their usual day had them when they set off ("coming from work at Vice Bank"). Everyone's schedule block also says where they were before the current part of their day.

## 1.28.1

- **Bring a friend over by name ("go get Jen"):** BringFriend now takes the friend's name.
  - Jen is around (anyone with that first name within 70 m): the NPC walks over, tells her you want to meet her, and they come back together. Jen then joins the conversation with you (the talk package).
  - Jen is someone they know who isn't here: she comes over.
  - Otherwise a friend by that name walks in.
- **Out of sight:** friends who are spawned appear behind the camera, 25-30 m off, and walk in. Nobody pops into existence in front of you. FetchPerson's target also joins the conversation when they arrive.

## 1.28.0

- **Universal Translator** is off by default and has its own page (AI > Universal Translator). It has an on/off switch, Game Master scenes, the model, your own additional instructions (added to every translation), and a "Try it" box.
- **Traits in the dialogue call:** each NPC's strongest traits (and how talkative they are) now go into the dynamic part of every dialogue and reaction call, not only the cached character block.
- **Meta calls:** quick bios, traits, schedules, names and public profiles get the room they need (up to 3000 tokens). The meta role's 100-token limit cut their JSON off, so they came back as nothing and were asked for again every 1.5 seconds. A failed quick bio now waits 2, 4, then 6 minutes before another try and stops after three. A quick bio already written meanwhile isn't asked for again.
- **Chance encounters** (Intel Director):
  - The NPC knows they ran into you by chance (nothing planned), when they last saw you, what they remember of last time, and your last text. No more "come take a picture of me" out of the blue.
  - Who shows up depends on how long it's been: never someone you saw in the last 15 minutes, and never the same person twice in a row.
- **No aggression up close:** ViceNet's own people (persistent NPCs it brought back, visitors) are calmed within 4.5 m like ambient people. Before, they were skipped and could take you standing close as a provocation.
- **LocalInteraction:**
  - Someone only disappears "inside" when the game has no interior there (a facade). A real walk-in interior is walked into and used.
  - Every other interaction lasts 60-90 seconds with the fitting animation, then they go back to what they were doing (a follower follows again).
- **Voices:** the room and street colouring (echo, slapback, band-limiting) fades out as the speaker comes closer. From 10 m in to 1.5 m the voice goes from fully coloured to clear.

## 1.27.0

- **Own cars spawn now.** Car model keys were stored wrongly (the hex of the key's text), so no NPC's own car could ever be spawned. Keys are now taken from the game's vehicle list, and existing records are repaired on start. Game Assets has a **Vehicles** tab (327 vehicles: model, name, class, model key, tier, whose car), and the NPC page shows each car's model and key. Paint colour can't be set: this build exposes no colour native, so the game picks one.
- **Chairs:** ViceNet's TALK prompt took the game's one interaction slot. It no longer shows on seated people or when someone within 3 m is using a seat or scenario.
- **Conversation package:** seated, lying or still people are never made to stand up. Within 4 m only the head turns.
- **LocalInteraction:** the person lets go of the conversation and goes. Shops: they go inside (out of the world for the visit, 45-90 s) instead of touching the door and walking off.
- "Okay sure, lead the way" (or any yes to "come with me / let's go inside") starts following.
- **Who you're talking to:** the person riding with you, or who just got out of your car with you, answers. Before, a random bystander could answer.
- Nobody answers their own lines.
- **Sounds:** music captions ("(upbeat music)"), lyrics and radio sound are kept out of the written-down game lines, the log and the feed.
- **Phone:**
  - **GroupMeet:** one action sets up a group's meet-up for everyone who's in (members array, time, the player or a place), and only once the chat has settled it.
  - MeetPlayer and VisitPlayer wait until the when (and where) are agreed.
  - Duplicate actions and duplicate messages right after each other are skipped.
  - **GiveDirections** (private or group, only while you're driving) puts the place on your map.
  - Groups talk on their own now and then (Settings). Group messages only notify you when they @mention you.
  - Renaming a group: `/name New name` in the thread, or Tab.
  - The @ list is drawn in front of the messages.
  - Unprompted texts rotate their subject (their day, plans, memories with you, gossip, favours...), chosen with their traits; the news is rare.
- Spawning never makes a second copy of someone who's already around (same record, or same first name and look). A friend someone brings never shares a first name with anyone there.
- **Talkative trait** sets line length and how often they ask questions back.
- "Sweet" no longer means pet names: sweetheart, honey and the like are capped like the other fillers.
- **New events:** player_entered_vehicle and player_left_vehicle (seat), and entered_vehicle and left_vehicle for NPCs (seat driver/passenger, player_vehicle).

## 1.26.1

- Universal Translator role: `google/gemini-3-flash-preview` instead of `google/gemini-2.5-flash` (existing configs are switched too, unless you chose another model).

## 1.26.0

- **Companion packages:** following, bodyguarding, waiting, stepping out of the car, a local detour and being busy with something else are now packages (they show on NPC Packages and can be removed there). The actions only apply or remove them.
- **Follower leash:** a follower or bodyguard busy with another action (a car they got into, a seat, an errand) is free within 100 m (Settings: follower_leash_m). They're no longer pulled back to your side or dragged out of a car. They rejoin when it's over or when you're further away than the leash.
- **Own cars:** when someone's own car can't be spawned, ViceNet tries more spots, a spot right beside them and then a basic model. If all of that fails, they walk. They never take the closest car, and the game's "closest car" can no longer be your car or one with a driver.
- **Social Media trait** (Social-Media-Obsessed / Offline): most people are neutral or negative.
- **Thoughts, memories and diaries** are written in plain standard English. Speech style is only for what people say out loud; traits are the lens.
- The NPC page shows memories, thoughts and conversation history as lists, each with its own scrollbar.
- Emojis show in phone messages (Segoe UI Emoji, drawn in the text colour).
- **Paused or alt-tabbed game:** background AI calls stop at once instead of queuing, and nothing bursts out on resume. Only the reply to your own line waits.
- The Game Master's "nobody nearby to start a conversation" notice no longer shows.

## 1.25.0

- **Traits:** 54 opposing traits on a -100 to +100 scale (the 50 from the trait sheet plus Patient/Impatient, Proper/Crude, Sexual/Chaste and Perverted/Decent; Extroverted/Introverted was already on the sheet). They're written with the quick bio, or on their own for people met before 1.25. They shape how a person talks, what they say, their thoughts, their memories and their diary. The NPC page has a new **Traits** tab with draggable sliders that save as you drag, plus Write/Rewrite with AI.
- **Follower check-ins:** every 45 s (configurable), each follower rolls a chance to speak (50% by default, adjustable in Settings). Talkative, extroverted people speak up more often and reserved, introverted ones less. When nobody's roll passes, there's no AI call.
- **Car radio:** people riding in your car talk louder while the radio is on (125% by default, Settings).
- **Speech:** fillers and pet names (literally, high-key, lowkey, bro, bruh, babe...) are rare. A line has none if the speaker used one in either of their last two lines, and never more than one. "Bro" is only removed where it's a form of address. NPC-to-NPC scenes follow the same limits. The location-based speech styles are toned down, especially Miami's. Women's delivery is warm and sweet (designed voices too), and men sound their age.
- **Demeanour:** most people are calm, friendly and decent, city locals especially; hard cases are the exception and come from their traits. Friends of your friends are extremely nice to you.
- **Nicknames:** friends call each other by first names, short forms or nicknames. The new GiveNickname action gives someone (or you) a nickname, and both sides keep a memory of why.
- **StepOutOfCar** (new action): someone in your car gets out and waits beside it, still with you. They get back in when you drive off, get out, or ask them back in (GetInPlayerVehicle).
- **Friend spawns:** a friend brought along with BringFriend is made a persistent character right away; they used to vanish shortly after showing up.
- **Phone fix:** Enter on "+ New group" or "+ Add contact by number" opened the text box. Both pages now stay in the phone.

## 1.24.0

- First-time Setup Wizard (language models, voices, keybinds); skip it or rerun it any time from the Setup Wizard page.
- Keybinds are recorded: click a key button and press any key or combination (Ctrl / Shift / Alt + key).
- Settings: every description is written out under its setting, rows are shaded and divided, and a search box filters all settings.
- Subtitles: Off and NPC-lines-only modes.
- NanoGPT as an LLM provider.
- ViceNet's designed Inworld voices ship with it (voices\bundled); on another Inworld account they are cloned again from their samples on first use.
- New README for GitHub; the old notes moved here.

## 1.23.0

- Notices never use the game's hint box (it covered the bottom half of the screen): they're cards like the phone's notifications, with icons per kind (text, money, place, car, people, alert, clock, info). Without VISE's Game UI bridge ViceNet draws its own feed card.
- Awareness: what each person is doing (their emote / scenario, a dog on a leash), cars that pull up, park or drive off and who gets in or out, everything that just happened within sight (last 2 minutes), indoors / in a car (the weather outside is known but doesn't touch them: no complaining about heat or rain). Followers turn to face the NPC they talk to. Direct narration makes up to two more people nearby react. Animals never talk.
- LLM roles: Universal Translator (google/gemini-2.5-flash; the speech-style pass) and Diary Generation (qwen/qwen3-235b-a22b-2507) are used now. NPCs write diaries like SkyrimNet (NPC page > Memories & Thoughts); a diary entry refreshes their public profile.
- Speech: how people talk comes from their speech style only (no invented slang); signature fillers (literally, babe, high-key...) at most once a line and not two lines in a row; a line that repeats what they said or what was just said around them is rewritten or dropped. New/old money knowledge no longer makes people talk about their money.
- Actions: Brawl (fists, stops at half health, the winner is narrated and remembered; a follower asks first in the text box), PerformActivity (drink, sunscreen, selfie, smoke... the best game animation by group and name), BringFriend (a friend of the kind asked for spawns and tags along: sex first, then age group, then style; also "bring one of your girlfriends" on VisitPlayer), ChangeDestination (riding with you, after you ask), ShareNumber, LocalInteraction endTime (the follower says how long, leaves, and comes back or texts and visits). BecomeBodyguard is BecomeCompanion. Followers can quit. Better emote search (phone means a phone animation). Every action YAML has an event string.
- Phone: group chats (name, add/remove members, @ mentions with a picker, members react to each other, the phone comes out in person), add a contact by number (digits only; "Save failed" if nobody has it). Every NPC has a phone number with a Leonida area code from where they live (visitors: out-of-state or foreign codes); friends out together and a friend someone brought know each other's numbers.
- Plans: coming over replaces a meeting elsewhere; the arrival line follows the newest texts.
- Followers: check-ins every 45 s by default (10-300, Settings), a named blip on the map for each follower and bodyguard.
- Intel Director: persistent NPCs turn up around their home, work or usual spots and have scenes with people there. API: /api/v1/persistent-places, /api/v1/persistent-near.
- Voices: designed voices get a sample (their preview line) when they have none.
- Dashboard: NPCs page with your character (bio, items, Design Bio with AI) on top, search and filters, portraits for persistent people; one NPC page with tabs (Meta Data, Voices, Character Bios, Memories & Thoughts, Actions), read-only bio with Edit (7-line editors) and Design Bio with AI; Persistent NPCs, Characters & Bios and Player & Items are merged into it. Pages no longer refresh under a selection, open at the top, and have one Back button only when there's a page above them. Live Feed names and Memory rows open the NPC page. World Knowledge is a title list that expands. Long model lists fold away.

## 1.22.0

- The game's own UI. Notices now use GTA VI's real UI instead of ViceNet's overlay: the hint box (VISE::_SHOW_HINT, called by ViceNet.asi) for instructions, and the HUD notices (tip, toast, banner, big, card, choice) through VISE's Game UI bridge (vise.gameui). VISE gives that bridge only to its Luau plugin, so ViceNet.asi writes `scripts\vicenet_ui.luau` at every start; it reads ViceNet's messages each tick and answers choices back. Needs VISE 0.3.2+ with a `scripts` folder next to `plugins`. Without the bridge everything falls back to the hint box. Kept as they were: the text box, the F2 phone, subtitles and overhead lines.
  Uses: status (listening, transcribing) = tip; money, gifts, waypoints = toast; attacked, breakups, caught cheating = big; "is here" = banner; texts and contacts = card; reminders and proposals = choice.
- The bottom-right name tag (black box) is gone; the phone-out pill is a hint now.
- Followers on a local interaction (sit, buy, use something nearby) really walk off to do it and only rejoin after 2 minutes (follower_detour_s), sooner if a fight starts, you get in a car or you get 90 m away. They leave your ped group meanwhile so the group AI doesn't pull them back.
- How people talk follows their money and job (manner.go): a corporate lawyer is educated and concise, complains about a case, eats somewhere good and keeps her money quiet; a cook swears and talks about the shift; a retiree about his knees. Women talk about work less than men but act like their job made them. No more "babe" for everyone, and social media and followers only for the people who'd care. The old "women talk about looks and gossip" rule is gone from the prompts.
- Groups: everyone nearby is listed with who they're with, and the player's followers and bodyguards as the player's crew.
- Phone and in-person: meeting up, a visit or a ride with a contact goes into the text thread as a grey note, what was said in person since the last text goes into the texting prompt, and when you part the encounter is summed up into the thread and their memory. The next text follows from what happened instead of trying to reschedule it.
- Later times: "at 9", "in two hours", "tomorrow at noon" in MeetPlayer, VisitPlayer or PickUpPlayer (the action's time, else what was texted) plans it for that game time instead of now. 30 game minutes before, a reminder in the game's HUD (OK / Call it off).
- Vice Hearts (plugin, after M.A.R.A.S.): romance, dating, engagement, marriage, breakups and divorce with anyone and between NPCs; affection with moods and a daily cap; dates out together; neglect; an estranged partner leaves after 3 game days; proposals from NPCs are a choice in the game's HUD; exclusive or open relationships; secret affairs that get caught when your partner sees you with someone else, confessed or exposed; divorce settlements (a Sever debt when Sever is on); couples the game spawned together become couples; background matchmaking; couple scenes. Everything an NPC knows about relationships goes into their prompt from their own perspective. No houses, children or buffs: GTA VI has nothing for those.

## 1.21.1

- The NPC page shows the voice that is really used (designed, cloned, matched or stock); a person whose own voice is still being designed borrows the closest designed voice instead of a stock one.

## 1.21.0

- Rides. GiveRide (in person) and PickUpPlayer (texted: "come get me"): the NPC gets their own car (the one in their record, or a basic one for people met before cars were assigned), drives to you if they're away (someone not in the world is spawned at the wheel out of sight), pulls up and waits in the driver's seat; every 10 s they say something to hurry you up. Once you're in: the destination you named, else the map waypoint (set it after getting in: they ask and wait; moving it on the way re-routes). They drive there with TASK_VEHICLE_DRIVE_TO_COORD (stopping at the wheel) and say when you've arrived. A texted pickup knows the conversation (a crash: they check on you).
- GiveRideToPerson: the same for an NPC passenger, with a destination given; the passenger is sent to the car and both drive off once they're in; the passenger gets out on arrival.
- GetInCar: get in a car as a passenger (yourself or someone with you); prompts list the cars around with IDs.
- VisitPlayer: on arrival they say something that follows from the text conversation, then follow you. The call-out on approach is a directed line too (it didn't always come).
- First names: three times as many, by background (Black, white, Latino, Caribbean/Haitian, Asian), picked from the district and the game's group; the old last-name list works as first names too.
- Game threat reactions (experimental, off by default): IS_PED_RESPONDING_TO_THREAT from ViceHook's native database, for people within 25 m: each new reaction is an event others react to.
- GET /api/v1/rides.

## 1.20.0

- NPCs travel in their own cars: anything that sends someone more than 250 m (GoToLocation, DriveToLocation, meetings, Intel meetings, their usual day, a visit by someone already around) spawns their own car (the model, colour and plate in their record) on the closest road next to them; they walk over, get in and drive. The car stays theirs for the session and is reused. Closer than 250 m they walk. If the car can't be spawned they take the closest car, as before. Visits by someone not in the world still start with them at the wheel of their own car out of sight.

## 1.19.0

- Spawning works under VISE: ViceNet.asi carries ViceHook's spawner (github.com/0x000NULL/vicehook, src/spawn.cpp, MIT; credited in the source), run on VISE's tick: the game's async create natives with the calling script program's task token, the task pinned until done, the entity read out. Peds and vehicles. Every step is guarded; a failure answers "spawn failed: <why>". Persistent NPCs are spawned for real first (a same-look passer-by only if that fails); visits spawn the NPC in their own car on a road out of sight, at the wheel, else on foot behind you.
- ViceHook next to VISE (opt-in, Settings: "Load ViceHook next to VISE"): put ViceHook.dll in plugins\ViceNet\vicehook\. ViceNet.asi loads it and spawns through ViceHook's own spawnPed/spawnVehicle in a ViceHook script fiber. ViceNet's own work stays on VISE.
- LocalInteraction: the list now starts with what the people around are doing ("do what the guy by the wall is doing: leaning, smoking") and LocalInteraction does it for real (the game's activity in place, or the free spot next to theirs). The Intel Director has people join in on their own.
- Voices: people without a quick bio/bio get a speech style from where they are, their group and ped model, so they get a designed voice (or a close one from the library) instead of a stock one. The voice library (Voices > Designed voices) keeps every Inworld/ElevenLabs voice made, designed or cloned, with its speech pattern and audio (a preview WAV of each design, the sample WAVs of each clone); clones are shared by speech pattern too. Design descriptions are plain ASCII (no em-dashes, asterisks).
- Schedules: people met before 1.18 and persistent NPCs get their usual day (and public block) written in the background; "Write their usual day now" on the character pages.
- Volume: NPC voices 30% louder by default (your setting x1.3 once); sliders for NPC voice and narrator volume on Settings > Game audio.
- Followers and bodyguards: WaitHere (stay put until called) and ComeAlong actions.

## 1.18.0

- Elevators/doors: the TALK prompt took the game's one interaction slot. It now shows only when you're turned to someone within 2.6 m and nearly still, and if you press E while it's up and it doesn't fire (the game used the press: an elevator, a door, a counter), it steps aside for 20 s.
- Names: people start with a first name ("TALK - ROSA"). The Meta role's quick-bio call (all the game's metadata) picks a fitting first name, the last name and sometimes a middle name (about 3 in 10, Hispanic people far more often; the roll is ViceNet's, not the model's). After they've said 2 lines their full name shows everywhere. Persistent NPCs show their full name; story characters keep the game's.
- Public profile: quick bios and bios have a "public" block (the mood on their face, what they're into, tone, how old they look, how they talk, a description from the ped type). The people close by are listed with it in every NPC's prompt, plus their name and job for those who know them; the person you talk to gets "What you can tell about ...". Game Master scenes too.
- Schedule: quick bios and bios have a usual day: [{startTime, category (work|relax|errands|home), locationName, locationCoords}] from real places near where they were met; home is their residential address (quick-bio NPCs get one now), work fits the job, ped type and hours; weekdays/weekends. NPCs see their day and where they'd usually be now. Intel Director "people go about their day": someone heads to where their schedule says they should be.
- Out of their area: away from home, work and their usual spots (1.5 km; visitors 2.5 km) NPCs talk like it.
- "Today is Tuesday, March 4, 2026 (a weekday)" in every dialogue prompt (it was in the time line already).
- Vanilla lines over heads: on by default; the kind of line shows right away and its real words replace it once written down.
- Inworld: voices are designed ahead of time for people near you (closest first), a line waits up to 7 s for a voice being designed, hourly cap 60. Bridge lines (a game line in the NPC's game voice before the AI reply) are off by default now: that was the voice that didn't match.

## 1.17.0

- Inner thoughts: every line comes with a private THOUGHT (same AI call): the honest basis for what's said. Strangers get the guarded version out loud. The last 15 per person are kept (setting), indexed in memory, shown back to them in the next prompt, on the Live Feed and the character pages. Game Master scenes and witness reactions have thoughts too.
- Speech style as a translator: each line is re-said through the speaker's speech style by a fast model (Meta role if set), Game Master scenes in one call; the style is also the last thing in the dialogue prompt.
- Shout / whisper / mutter / phone: shouting ends with "!", the name shows in orange, reaches 40 m (setting); everyone in range remembers it and the closest react (strangers too, not necessarily to the shouter). Whispers are only for who they're said to (dim, small, quiet and thin). People on their own mutter to themselves; others know it and may remark on it. Intel can have someone take a phone call (their side only).
- Who hears what: people in a car with the windows up or in another building don't react to chatter from outside; real game events (crashes, shots, importance 3+) still get through. Reactions to someone's line go closest-first, and how well they know the speaker decides whether they answer at all. Witness reactions can carry an action.
- Talkativeness: social places (bars, restaurants, beaches, shops...) far more, indoors more, banks/offices/government quiet; staff at work talk more and start conversations with you; guards and wardens little. Game Master scenes come more often in chatty places.
- Followers and bodyguards: check-in every 12 s (was 30), the Game Master and the Agency lenses lean to talking (Agency: every 2 min, forcing 0.5, friends included). Max recent speech 10 per window.
- Weather: changes get comments, more and from more people when it gets worse or starts raining.
- Intel Director: stories that aren't about you: an argument nearby (optionally a fist fight), someone takes a phone call, a persistent NPC comes to see someone near you, someone runs an errand to a shop; a carjacking (off by default). Director every 4 min, chance 0.65.
- Actions: FindSeat (nearest chair/bench within 30 m), GoToNearestCar, HijackNearestCar. New decorators: empty_car_nearby, driven_car_nearby, is_at_work.
- Posture: leaning is not sitting: what someone is doing comes from the game's scenario name, in their own prompt and in how others see them.
- Voice effects: occlusion (another interior = wall/door, closed car windows, the player in a car, no line of sight), outdoor street slapback, a boxy cabin when you ride together, shouts louder and pushed, whispers quiet and thin.

## 1.16.3

- Crash fix: the game died ~45 s in after IS_PED_STOPPED faulted (a fresh install has no list of switched-off natives). That native and the others that crashed before (GETTING_INTO / JUMPING_OUT, _GET_SCRIPT_HASH_KEY_64, GET_AMBIENT_VOICE_NAME_HASH) are now never called by the plugin itself, whatever config.json says; the two new 1.16.2 ped-task checks (active in scenario, lying down) are dropped too. "Standing still" now comes from the ped's speed.
- Any native VISE catches faulting is written to lastnative.bin and stays off on every later start (the game can still die from a caught fault).
- Heads turn to who they talk to (TASK_LOOK_AT_ENTITY by name, or the head IK target), also for seated and busy people. Setting: Voices → "Heads turn to who they talk to".
- Phone: Backspace is shown as the key to go back / close (Esc can pause the game).

## 1.16.2

- Voices: clone samples are pitch-checked against the NPC's sex (wrong-pitch samples and clones are dropped); Inworld voice design no longer fails on non-ASCII text, so it stops falling back to bad clones.
- Native prompt reads "TALK - NAME"; the overlay name tag hides while it shows.
- People sitting, lying or in a scenario keep their animation while talking. Only a standing person more than 10 m away walks over (runs only when urgent/tense).
- Target pick uses the screen centre (camera), closest on screen wins, within 20 m.
- Men lean to work talk, women to looks/clothes/gossip and speak softer; more swearing. Conspiracy talk removed from prompts, game topic data and traits, and filtered from output.
- Recast persistent NPCs are made visible again after placement.
- New action LocalInteraction: a list of usable things around each person (nearest seat/spot, nearby shops and stands, positioned game things), with IDs.
- Game Master runs twice as often; reactions at full chance by default; witness reactions and combat chatter on.
- New subtitle lines from a speaker replace their earlier ones.
- Combat: more shouts, aimed at foes and allies, kept to one short line.
- Persisted NPCs get a car (model, colour, plate, condition, trunk) matched to ped type and income; tourists get rentals unless rich.
- Visits (GoSeePerson action, phone VisitPlayer, dashboard "Come visit me"): drive in if far, walk/run if near, text the player, call out when close.

## 1.16.1

- Crash fix: GET_AMBIENT_VOICE_NAME_HASH crashed the game under VISE a few seconds after loading (it reads a
  ped's audio data without checking it exists). It is no longer called; voices come from the ViceNet ID.
- Crash breadcrumb: the native running at any moment is kept in plugins\ViceNet\lastnative.bin. If the game
  dies inside one, the next start switches that native off for good (Settings > Game safety lists it).
- Two experiments are off: the buddy-group check and the entity decorator test.

## 1.16.0

- Who's with whom: people know who stands right next to them and who they came with. Together = the game's
  buddy group or ped group, the same vehicle, or 6 of the last 8 seconds side by side moving the same way.
  Distances in prompts are from the speaker now, and companions are listed first by name.
- Senses (plan phases 1-2): walking, running, sprinting, swimming, climbing, falling, aiming, fist fights;
  road / sidewalk / away from the road / in the water; the weapon in each nearby hand; vehicles' siren,
  passengers, engine, damage, parked, at the lights, locked; the player's radio station; what the camera
  looks at (a line-of-sight probe), with names for objects learned from the vision role.
- Decorators and events (phase 3): movement_state, footing, interior_name, weapon_in_hand, is_armed,
  player_aiming_at, vehicle_class, vehicle_passengers, companions_of, is_with, siren_near,
  player_looking_at, radio_station; events weapon_drawn/holstered, entered/left_vehicle, started_running,
  fell, went_swimming, siren_passing, walked_inside/outside, ran_red_light, with default triggers.
- Audio (phase 4): a real game line (hi, a curse, a gasp) covers the wait when the reply uses a clone of
  their game voice; passengers know the radio station.
- The game's own UI (phase 5, route A): a TALK world prompt on the person you face; the F3 menu in the
  game's list menu (off by default); map blips for contacts and meetings (experimental, off by default).

## 1.15.2

- The ped model is the truth everywhere: age stays in the model's band (young 18-29, middle-aged 30-54,
  older 55-82) for quick bios, full bios, dates of birth, names and voices; the job guessed before any bio
  comes from the model's style and wealth (a tourist model is "tourist on vacation", not a line cook); every
  bio and naming prompt gets the model's facts and is told they outrank everything else.
- Kerosene isn't needed: the ped model name list is built into ViceNet.exe, place names ship with ViceNet,
  and the installer no longer looks for Kerosene. ViceNet runs on VISE alone.

## 1.15.1

- Homes make sense: houses only on residential streets (never a business's address), apartments, motels
  for the broke. Tourist peds are visitors on purpose: they're staying at a hotel that fits their money and
  their bio gives a hometown out of state or abroad (a snowbird or the odd tourist may rent a condo).
- Quick bios get the model's wealth band spelled out, so jobs fit (middle class isn't a line cook), and a
  nearby business isn't made their workplace unless the game says they work there.
- Designed voices: each person's speech style becomes an Inworld / ElevenLabs voice design. Similar styles
  (same sex, similar age, same accent, shared words) share a voice on a score; anyone who doesn't fit gets a
  new one. Voices & Cloning > Designed voices; settings for the fit needed and an hourly cap.

## 1.15.0

- Built on VISE (letilav0/VISE, C ABI 1.1): ViceNet.asi is a VISE plugin in bin\plugins. Natives go through
  the host's invoke_native; a native that faults is switched off and remembered. ViceNet.exe draws the text
  box, subtitles and name tags in its own click-through overlay window (VISE has no drawing for plugins).
- Runtime data from gta6-runtime-hashes (game build 1.0.2.1): street names, vehicle names and classes,
  districts, 1,259 shops and places. NPCs know the cars around them, the one they're in, places nearby.
- DriveUsThere: a passenger in your car takes the wheel and drives you both to where they're going.
- Handing over a gun removes it from your loadout (weapon GUID); NPCs get it in ViceNet's inventory.
- NPCs don't know your name until they hear it or have your number. Texting someone next to you: they
  answer out loud. Meeting at your spot: no waypoint; the old waypoint is cleared before a new one.
- Quick bios: the Meta role sketches each person from the game's data; full bios build on it.
- Dashboard reworked with the unslop skill (by Damir Sokolovsky, @heydamir, CC BY 4.0): graphite neutrals,
  one Vice pink accent, no gradients, glows, emoji or uppercase labels.

## 1.14.0
- **Meetings set a map waypoint.** When an NPC agrees to meet you (by text, or in person with the new MeetPlayer action), the in-game waypoint is set to the place (Settings: `meeting_waypoint`). They head there; a despawned persistent NPC shows up when you arrive.
- **Respawned NPCs aren't invisible.** "Bring here" first takes over an ambient ped of the same model nearby (made by the game itself, so dressed and visible); only if there's none is a new ped spawned, now forced visible and fully opaque.
- **Ped type.** GTA VI has no GET_PED_TYPE; the type is in the model name (`a_m_m_aa_corporate_formal_mixed_high_00`: ambient, male, middle-aged, corporate, formal, high wealth). ViceNet asks the game for the 64-bit key of each known model name (public GTA VI name list, plus Kerosene's peds.txt if present), checks the hash against the protagonist's known key, and saves model name, ped type and population type per NPC.
- **Voice id is stable.** The game's "voice" value changes on every read in this build (it isn't an id), so each NPC's voice id is now ViceNet's own, from their UUID. Recordings and clones belong to that person. Old recordings under the changing ids stay on the Voices page but no longer match anyone.
- **Date of birth and home address with the bio.** Picked from real places in the game's place data (apartments, condos, streets, motels, trailer parks, cabins), to fit wealth (model, cash, job, items), district and type of ped, or homeless. Each one has a map position and an "Add Destination" button that sets the in-game waypoint.
- **NPC page bio.** SkyrimNet-style colour-coded bio blocks on the NPC's page: edit them, write one yourself, or (re)generate with AI. The bio is still written once on its own; `POST /api/v1/actors/{id}/bio/regenerate` rewrites it (the home stays unless `new_address`).
- **Every NPC has a UUID** and their own dashboard URL: `/#npc/<uuid>`.
- **Typing is reliable.** Capturing the keyboard now starts the moment the text box key goes down, instead of a round trip later (the first letters used to get lost). Letters the plugin can't translate fall back to plain letters, digits and space.

## 1.13.0
- **World events.** A catalogue of street events NPCs react to: your crashes (hard stop, big crash/rollover/wrecked engine, hitting someone, your car on fire), other drivers' crashes, bikers coming off, people hit by cars, burnouts, horns, cars on fire, rollovers, speeding. Serious ones get direct narration and the passenger in your car reacts. Each one can be switched off (Settings → World events).
- **Standing close isn't a provocation.** Ambient people within ~3 m of you (unarmed, not aiming) no longer turn hostile from the game's own "in my space" reaction; hostility comes from what they decide in the conversation. Settings → World events.
- **Who's being addressed, for NPCs too.** When an NPC speaks, the person they address (or face) answers; otherwise only named people or your companions may chime in: no more random bystanders replying.
- **Game Master follower check-in.** Every 30 s (10–60 s on Settings → Game Master) the Game Master decides whether your followers/bodyguards talk to each other, to you, or not at all. The Game Master can be switched off entirely.
- **Texting.** NPCs know where they are relative to you (distance, direction), call it out when you text from right next to them (or play along if you're hiding), can answer in person when close, and text replies carry their game actions (a follower can be told by text to do something).
- **NPC vs NPC fights.** AttackPerson makes the attack stick and the target fights back; brawls (fists only) and combat styles.
- **Plugin Hub** (all off by default, each with its own settings page): Agency (companions bring things up on their own), Intel (fetch someone, deliver a message, meet somewhere; a Director with small stories), Sever (debts, tabs, extortion paid over BuckMe; brawls; follower rapport/trust/loyalty; optional fatigue).
- **Voices clone automatically.** With Inworld/ElevenLabs and cloning on, every game voice with enough recorded speech is cloned in the background (Inworld from 3 s). The Voices page shows sampling progress / cloning; "Clone now" only appears after a failed clone.
- **Voice id doesn't flicker.** The game's voice value for a ped jumps between reads; the first one sticks unless a different one holds for 30 s.
- **No more "(says something (game line))".** Game lines that couldn't be written down aren't shown anywhere (log file only). Conversation-package +/− notices are off in the Live Feed by default.
- **Overhead text fades by distance from the player** (not the camera).
- **AI voices pan with the camera.** The camera direction now comes from where the camera looks at the player, so voices move as you turn the camera.

## 1.12.0

- **No more "(says something)" lines in the context.** A game line whose words couldn't be written down no longer
  goes into the conversation log, NPC histories or any prompt (only the Live Feed notes it). More lines get
  written down: also when two NPCs overlap, only for speakers within Nearby, at most 3 at once. If game lines
  can't be written down at all, ViceNet says why once (in game and in Settings → Game audio: usually no
  speech-to-text provider, or local Whisper not running).
- **AI voices follow the game's own loudness curve.** ViceNet measures how loud the game plays NPC dialogue at each
  distance (from the game lines it hears) and fits a curve; AI lines are levelled to the game's level at 1 m and
  lose exactly what a game line loses at their distance, fading out past Nearby. Until 8 lines are measured it
  uses RAGE-like inverse-distance rolloff (-23 dBFS at 1 m). Settings → Game audio shows the curve.
- **Overhead text fades with distance** (solid up to 3 m, then down to the opacity set in Settings → Subtitles at the
  max overhead distance), every frame in ViceNet.asi.

## 1.11.0

- **Sneaking is detected now.** The native ViceNet used for "crouched" was a different function in GTA VI
  (found by checking every native ViceNet calls against openrage's GTA VI native database); stealth uses the real
  IS_PED_DUCKING.
- **Facial clips use hashes** (GTA VI's anim natives take name hashes, not strings).
- docs/GAME_FILES.md: what openrage's name lists add (script event names, the native audit).

## 1.10.0

- **NPCs' own recorded lines** (Settings → Voices: tone and faces). GTA VI makes no speech on the fly: every NPC
  line is a recording with its lip sync baked in, chosen by a speech context. ViceNet can now have an NPC say a
  real recorded line of theirs instead of TTS: Short (greetings, thanks, goodbyes, yes/no, insults, fear) or All
  (the closest recorded line for every line; the words then differ from the AI's). The real words are written down
  from the game's audio and shown as the subtitle. Off by default.

## 1.9.0

- **Mouths move like the game's.** While an AI line plays, the NPC silently "says" their own chatter lines (voice
  volume 0): the game plays those recorded lines' visemes and facial animation, so mouth, jaw and face move for
  real under the AI voice. Settings → Voices: tone and faces → Lip sync from the game (on). These silent lines
  aren't logged or recorded as vanilla lines.
- **GTA VI's own data.** ViceNet read the game's relationship groups, ambient conversation topics and speech event
  types out of `common.rpf` (plain zlib payloads; see docs/GAME_FILES.md):
  - all 64 groups are recognised: a ped's group now says if they're staff (REL_SERVICE), a tourist, old/new money,
    a Vice City local, a redneck, homeless, a tweaker, a bouncer, construction, boat people, or in one of the
    game's 15 named gangs. Bios, speech style, World Knowledge (12 new group entries) and workplace hints use it;
    REL_PLAYER_COP counts as police;
  - vanilla lines are labelled with the game's own conversation topics and speech rule sets (425 more labels).

## 1.8.0

- **Only NPCs nearby talk.** A new Nearby radius (Settings → Nearby, a slider; also in game: F3 → Settings) sets
  how close an NPC must be to make AI lines (replies, reactions, Game Master scenes) and to be heard. Default
  16 m, about a street and its sidewalks. Further away: no API call, and a line whose speaker walked off is not
  played.
- **Faster first replies.** A line never waits for voice sampling or a first voice clone any more (both happen in
  the background; the cloned voice is used from a later line on). The person you face close up answers without a
  decision call (unless you name someone else or address them by role, like "officer"). If the NPC is busy in a
  Game Master scene or a reaction, your line still gets answered after 1.5 s instead of being dropped after 10 s.
- **Bring them here** works from the dashboard while the game is in the background: it happens as soon as you're
  back in the game (the game doesn't run while alt-tabbed). It checks that the entity is still the same person
  (a despawned NPC's handle can be reused by another ped), spawns closer, and spawns again if the game drops the ped.

## 1.7.0

- **Overhead subtitles.** An NPC who is on screen and close gets their AI line above their head, following them
  as they move (ViceNet.asi places it every frame); everyone else's line goes to the bottom. Settings →
  Subtitles: overhead or all at the bottom, height above the NPC, text size, max distance, and whether the
  game's own (written-down) lines show overhead too.
- **Emotes that are wrong get fixed.**
  - Emotes → Corrections: rename any emote or mark it wrong (never played).
  - Vision check (on): when an emote plays on an NPC on screen, the vision role looks a moment later and corrects
    the name if they aren't doing what it says.
  - The game itself: every ambient ped's scenario is reported, and whether they're on their phone at the time.
    A scenario the game shows in use with a phone becomes the phone emote (and the player's phone animation,
    if you turn it on).
- **Story conversations.** While the game plays a scripted conversation, AI voices, triggers and the Game Master
  wait, and story characters in it aren't picked as the one you talk to.
- `docs/GAME_FILES.md`: what the game files and natives tell us about dialogue, events and UI.

## 1.6.0

- **Stealth.** While you sneak (crouched), an NPC only knows you're there once the game has you in their sight
  (facing you with a clear line of sight) or they fight you. Until then their prompts give no name, look, gear or
  items for you in replies, action choices and thoughts, and what you do to them arrives without your name. What
  they saw before you hid, they remember.
  - Speak while hidden: NPCs in earshot who haven't spotted you hear your exact words from someone out of sight and
    can answer (the one you aim at or name, else the nearest). If someone who can see you (a follower) heard it,
    they answer and the others only react. Start a line with `*whisper*` or `/w` to whisper: the unaware hear only a
    whisper, and it carries a few metres.
  - NPCs who heard you speak in the last few game days recognise your voice (Settings → Stealth).
  - Speaking makes noise (off by default): unaware NPCs near the voice turn to it and may come looking.
- **Fight sides.** The prompt names who the NPC is fighting, who fights beside them and who turned on them.
- **Mouths follow the audio.** With Inworld or ElevenLabs, the engine's word timing (and Inworld's mouth shapes when
  sent) drives the mouth instead of a guess from the text. Settings → Voices: tone and faces → Visemes from TTS
  (on). Other engines still follow the text.
- **Speech turns.** Triggers, narration, reactions and NPC-to-NPC replies are now requests to speak: at most one line
  playing and one being prepared, ranked P0 player · P1 directed · P2 trigger · P3 reaction · P4 continuation, with
  merging, expiry and a cap (Settings → Conversations). API: `/dialogue/purge`, `/dialogue/turns`; templates get
  `speech_turn` and `submodules/merged_events`.
- **Decisions.** Jev (the Decisions role) chooses who you address, who speaks next and NPC moods; if a decision
  request fails, the chat-based Meta role decides instead. When it's unclear who you address, the one you look at
  answers, else the nearest. Continue the scene from F3 → Continue or a key you set (none by default).
- **Speaker selector strictness:** Chatty / Balanced (default) / Strict, and in running exchanges bystanders join only
  when named, spoken to or their interjection text matches.
- **Memory embedding model** picker on the Memory page: ViceNet offline, Granite Embedding 278M Multilingual, BGE-M3,
  nomic-embed-text (all via Ollama) or OpenAI. Save Changes downloads, checks, then re-embeds every memory in the
  background with progress; on failure the previous model stays and the page says why. Existing installs aren't switched.
- **Speech-to-text name hints** (nearby names sent so Whisper spells them): off by default for local Whisper (it
  could turn a line into "3."), on for external services. Toggles on the Whisper page.
- **Bulk voice cloning** (Voices → Inworld/ElevenLabs → Clone all ready voices): only from the dashboard on this PC.
- **Phone:** F2 no longer plays the phone animation (it brought up the game's own phone, which stays blank). The
  "ViceNet Messages: F2" card on the right stays. Settings → Game audio → Phone animation on F2 brings it back.

## 1.5.0

- **Vanilla lines are heard again and written down.** The game's own NPC lines play normally; by default only
  persistent NPCs (who speak with their AI voice) are muted. Settings → Game audio → "Mute the game's own lines of":
  persistent NPCs / NPCs you've talked to / everyone / nobody (also in game: F3 → Settings).
- **What vanilla lines actually say.** Each game line is cut from the game's audio and run through speech-to-text, so
  the logs show the real words ("Watch it, pendejo!") instead of "(says something)". Nearby NPCs hear it as an event and
  can answer or comment. Needs a speech-to-text provider; "Write down what game lines say" switches it off.
- **NPCs act on their own again.** Besides NPC-to-NPC chats, the Game Master now lets someone nearby react to game
  lines and events by themselves (chance and minimum gap in Settings → Game Master). The story-character check no
  longer blocks the Game Master whenever a story character is around.
- **Talking to who you face.** Turn from the person you were dealing with to someone else and speak: the one you
  now face answers (unless you name someone else). The decision prompt knows this too.
- **Tone on every line.** The AI tags each line (annoyed, bored, suspicious, scared, flirty…) and the tone changes the
  delivery: ElevenLabs voice settings (or v3 audio tags), Inworld emotion markup and speaking rate, OpenAI
  gpt-4o-mini-tts instructions, Windows voice rate/pitch, Piper speed. Lines without a tone use the default tone
  (neutral = flat and unimpressed, not cheerful).
- **Speech style everywhere.** Each NPC's speech style is in every prompt and must be written as they sound
  (Spanglish in Little Cuba, kreyòl/patois in La Perle, AAVE, Southern drawl…), with a first guess from district and
  group before a bio exists. Game Master conversations follow it too.
- **Bios from place and job.** Profiles use where the NPC stands (district lore, nearby places, the vision scene)
  and a workplace hint (staff behind a counter work there).
- **World Knowledge overhaul.** About 60 built-in entries: Leonida, every Vice City district, small towns, prices,
  relationship groups (COP, gangs, dealers, security, medics…) and occupations (clerks, bartenders, hotel staff,
  mechanics…). New filters (groups, occupations, places, priority), plus NPCs know the named places around them.
  Its own dashboard page: search, categories, duplicate, import/export, restore defaults, "which entries apply" test.
- **Things around here.** Omnisight now also lists 20+ objects, goods and readable prices around you (kept per spot)
  and NPCs there know them.
- **Faces.** While an AI line plays, ViceNet plays a mood face for the tone and the talking clip (GTA V clip names;
  best effort: GTA VI's names aren't known, a wrong one does nothing).
- **Audio.** AI voices are levelled to the measured loudness of the game's own dialogue (quieter than before);
  indoors the voice pans and fades more clearly with where the NPC stands.
- **Look.** Notices, subtitles, the name tag, the phone card and the menu use the game's HUD look: dark navy
  bordered help box, rounded dark feed cards, white shadowed text, the HUD's teal accent. "Is thinking" is gone.
- **Phone.** F2 plays a phone animation for the player (on foot).
- **Followers.** Staff and other scenario peds now drop what they're doing to follow; if a story scene blocks an
  action, a notice says so instead of nothing happening.
- **Prompt and trigger editors** colour Jinja, Markdown and YAML.

## 1.4.5

- **Typing:** Shift, Caps Lock and AltGr now work in the text box and the phone (capitals, ! ? and the rest): the
  modifier keys are tracked from the keyboard events themselves, since the game hides them from the usual calls.
- **Replies first:** an NPC's reply is formed before its character profile is written; profiles run in the
  background, two at a time, and wait while anyone is answering.
- **Who can hear you:** inside a building only people in the same building (plus your followers and bodyguards);
  outside, nobody who's inside a building.
- **Prompts:** gritty and short. Replies match what was said ("hi" gets a few words), strangers give little, no life
  stories; adult content: swearing, crude humour, innuendo, crime and drug talk are part of the game (no slurs).
  Each game voice's own vanilla lines are transcribed as they're recorded (voices\game\<VOICE>\lines.txt) and
  every NPC with that voice gets them as examples of how they talk. Character profiles are rougher too.
- **AI voices in the game's sound:** band-limited, compressed and levelled like GTA's dialogue, with a small room
  indoors and faint reflections outside (Settings > Game audio > Make AI voices sound like the game).
- **Voices page:** tabs: Game voices (pools, try a voice, game voices seen), ElevenLabs and Inworld (key, model,
  cloning, Save and Save & test, the harvester, searchable reference voices with Clone now).
- **Harvester:** on by default; its switch shows the real setting.
- **"ViceNet is connecting":** only after 8 s without a connection (a short reconnect keeps your keys and says
  nothing), never in the first 15 s. Every lost connection is logged with its reason in ViceHook.log, and a slow
  ViceNet frame (over 120 ms) is logged with what took the time, to track down the remaining hitches.

## 1.4.4

- **Voice recordings from the game only:** the harvester used to record everything the PC played (a YouTube video in
  the background ended up in NPC voice samples). It now uses WASAPI process loopback on the game's process (and its
  child processes): other programs and ViceNet's own AI voices are never recorded. Needs Windows 10 version 2004 or
  newer; on older Windows it records nothing and says so (Voices page), rather than falling back to all PC audio.
  Samples recorded before 1.4.4 may contain other audio: delete them on the Voices page (and Clone now).

## 1.4.3

- **API keys kept for good:** the settings copy every part of ViceNet reads was shallow, so when the session log
  hid the keys in *its* copy ("••••abcd"), it hid them in the real settings too, and the next save wrote them to
  config.json that way. Keys looked saved but were gone, and the services answered HTTP 401. Settings copies are
  now deep, a masked key is never written, config.json is saved even when Windows won't replace it (written in
  place) and a config.json.bak is kept. Keys damaged by the old bug can't be recovered: the dashboard's To do list
  names them once; paste them again and they stay. Everything on the dashboard now saves as you change it.
- **Test buttons:** the provider Test waited for the game (AI calls are held while the game is paused or in the
  background, and the dashboard is in the background). Tests now always run. The Decisions API provider gets a
  decision test; every dashboard request gives up with a message instead of spinning forever.

## 1.4.2

- **Stuck after unpausing:** ViceNet.asi wrote to the pipe with blocking writes on the game's script thread. If
  ViceNet.exe stopped reading (one of its handlers waiting, e.g. an AI call held while paused), the pipe filled and
  the game froze. Now: the pipe is non-blocking on the game side (lines queue, and are dropped if ViceNet.exe falls
  far behind); ViceNet.exe reads the pipe on its own and hands lines to a separate worker (a slow handler is logged
  with every goroutine's stack); a backlog is worked off over several frames; AI calls held during a pause go out
  spread over a few seconds after you resume, and ones older than two minutes are dropped; nothing that moves or
  spawns people is sent while paused. Also fixed: overlapping copies in the pipe buffers.
- **Inworld voice clones:** every game voice (shared by all NPCs who have it) is cloned once with Inworld's Instant
  Voice Clone (POST /voices/v1/voices:clone) and its voiceId is used for every line in that voice. A voice ViceNet
  already cloned (found by name in your workspace) is reused instead of cloned again. A failed clone is retried after
  10 minutes; a read-only key gets a clear message (cloning needs Write access to voices). Voices page: Clone now.
- **Getting the recordings:** NPCs nearby whose game voice has no recording yet are left unmuted, so the lines they
  say anyway are recorded (on top of the voice sampling lines). Once a voice has 5 s, it's cloned and muted again.

## 1.4.1

- **Story-mode safety:** story characters (they have a persistent-character record) and peds owned by a mission
  script (mission entities ViceNet didn't make) are never muted, tasked, given packages, voice-sampled, moved or made
  persistent. ViceNet.asi refuses those commands itself and the companion doesn't send them. You can still talk to
  them. The Game Master stays out of scenes with story characters nearby.
- **People in cars:** an NPC in a car with the windows up (window intact at their seat; bikes count as open) is
  tagged IN A CAR, WINDOWS UP, goes last, and is only chosen if you look at them or say their name.
- **Keys:** F4 is the game's, so F3 alone opens the text box. Every key (text box, phone, push-to-talk, an optional
  extra text-box key) can be changed on the dashboard (Settings > Keys) or in game (F3, arrows, Settings).
  While ViceNet.exe isn't connected yet, F3 shows a short corner message instead of a box over the text box.
- **HTTP 401:** keys are cleaned of what gets pasted around them (spaces, line breaks, quotes, "Bearer"). A 401/403
  now says which service refused which key and where to fix it.
- **The game's phone:** while it's out, a small card at the right shows ViceNet Messages (F2) and your unread texts.
  GTA VI's phone, its notification feed and the ped name in the interaction prompt can't be changed by mods yet:
  no native for them is known in build 1.0.2.1 (the gta6-modding-sdk native list has none either).

## 1.4.0

- **Game-style notices:** GTA VI has no script natives for its help box or phone feed, so ViceNet draws look-alikes
  with ViceHook's overlay: the help box at the top left (someone attacks you, a contact shares their number, a
  meeting is planned, an NPC arrives...) and phone notifications with the contact's round picture and an app badge:
  "Kenton / Bucked You $1,000" when an NPC sends you money, and new texts while your phone is closed.
  Pictures come from the persistent NPC's portrait (ViceHook's createTexture / drawImage; older ViceHook: no pictures).
- **ViceNet phone (F2):** a Messages app drawn by ViceNet (the game's own phone can't be extended). Your contacts
  (persistent NPCs who gave you their number), unread counts, and a text box. NPCs answer in their own voice and
  can use phone actions: MeetPlayer (they walk or drive there; if despawned, they respawn there under their ViceNet
  ID when you get close), BuckPlayer, CancelMeeting.
- **Game Master texts:** every N minutes at most (default 15) while you play, the Game Master looks at your contacts
  and what they remember and may have one of them text you, possibly with a place to meet. Also on the API:
  `/api/v1/phone/...` (contacts, threads, npc-text, player-text, gamemaster, meetings). Dashboard: Phone & Texts.

## 1.3.4

- **Real NPC voices (voice sampling):** until now nothing recorded NPC voices unless you turned on the harvester
  *and* unmuted vanilla speech, so Inworld/ElevenLabs had nothing to clone and used stock voices. Now, when an
  NPC whose game voice isn't recorded yet is within 8 m and you look at it or talk to it, ViceNet.asi has it say
  a few of its own vanilla lines (GENERIC_HI, GENERIC_HOWS_IT_GOING, CHAT_STATE...), unmuted for that NPC
  only. They're recorded from the PC's audio output, levelled, and once a game voice has 5 s it is cloned. Every
  NPC with that game voice then speaks with it, accent included. GTA VI's own voice files can't be read (they
  are in encrypted archives with no public tools), so recording live is the only way. You hear those lines.
- **Piper:** a free local neural TTS engine. One click installs piper.exe and a starter set of voices (4 US voices
  plus L2-ARCTIC with Spanish, Arabic, Mandarin, Hindi, Korean and Vietnamese accents, used for NPCs whose look
  says where they're from). More voices can be downloaded by name.

## 1.3.3 fixes

- **No AI while you're not playing:** ViceNet.asi reports the game timer (it stops in the pause menu) and whether
  the game window has focus. While the game is paused, alt-tabbed or closed, every AI call (LLM, decisions,
  voices, cloning, speech-to-text, remote embeddings) waits, and starts again when you're back. AI voices pause
  mid-line and resume. Dashboard tests (Test buttons, test voice, Generate bio) still work.
- **In-game UI at the bottom:** F3 or F4 opens the text box at the bottom of the screen first. The arrow keys open
  the menu right above it: talk to someone specific, start an NPC conversation, every setting, and the
  instructions beside them. Backspace goes back, Esc closes. The "waiting for ViceNet.exe" note is at the bottom too.

## 1.3.2 fixes

- **Voices:** the Text-to-speech box on LLM Roles & Providers has its own Save button. Picking Inworld or ElevenLabs
  fills in the provider and its model, and shows that service's key field. Type any model id; Inworld defaults to
  `inworld-tts-2-flash`. "Save & play a test line" checks it works.
- **Name tag:** the NPC's ViceNet name now covers the game's own STRANGER label at the bottom right
  ("MATEO QUINTERO, STRANGER"). It moves with `name_tag_x` / `name_tag_y` in config.json.
- **Positional voices:** while an NPC speaks, ViceNet.asi sends its position and the camera 25 times a second.
  The voice pans as they or the camera move. It gets quieter and duller with distance, like the game's own voices,
  and goes silent past the hearing radius.

## 1.3.1 fixes

- **Black screen in game:** ViceNet no longer reads cash with `GET_PED_MONEY` (it crashed in game build 1.0.2.1 and
  left the game black). Nothing touches peds until the world has loaded (player ped, no loading screen, screen faded
  in, a few seconds of warm-up). Out-parameters are 64-bit aligned. The companion reads `ViceHook.log`; any native
  that crashes is switched off for good (`NATOFF`, `config.json` → `disabled_natives`, Settings → Game safety).
  BuckMe money is a ViceNet ledger only.
- **Whisper install:** newer whisper.cpp releases don't always ship the Windows zip. The installer now picks the newest
  release that has one and falls back to v1.8.2.
- **Dashboard:** a To do list on the home page with quick buttons (paste a key, install Whisper); the Events page
  error is fixed; a temperature slider for each model; "i" help icons everywhere; "← Back" buttons; API Keys grouped
  into LLM, Decisions, Text-to-speech and Speech-to-text.

