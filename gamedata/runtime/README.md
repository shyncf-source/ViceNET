# GTA VI runtime data dump: Xbox build 1.0.2.1

This repository holds data read from the memory of the running game (Xbox 1.0.2.1, under the larp emulator). We collected it while building an NPC AI mod.

We checked it against the public GTA VI modding projects we know of, such as VISE. Almost none of it is in them, so it may be useful to other people.

**How it was made:** see [METHOD.md](METHOD.md). **Contributing more indexes:** see [CONTRIBUTING.md](CONTRIBUTING.md). To build your own scanner with an AI assistant, use the prompt in [LLM_PROMPT.md](LLM_PROMPT.md).

**Download everything:** go to [Releases](../../releases/latest) and get the zip there. Each version of the data is one release.

## Files

The `.tsv` files are UTF-8 with a header row, one entry per line and tab-separated columns. GitHub shows them as searchable tables. Exact counts for each release are in [`data/meta.json`](data/meta.json).

### Single lists

| File | Entries | Columns |
|---|---|---|
| [`data/texts.tsv`](data/texts.tsv) | 124,459 | `hash`, `text` (the game's text table) |
| [`data/streets.tsv`](data/streets.tsv) | 2,206 | `hash`, `street` |
| [`data/radio.tsv`](data/radio.tsv) | 1,695 | `hash`, `name` (song, artist or station) |
| [`data/scenarios.tsv`](data/scenarios.tsv) | 742 | `hash`, `scenario` (NPC scenario names, each checked against the game's own scenario table) |
| [`data/districts.tsv`](data/districts.tsv) | 433 points, 35 districts | `district`, `x`, `y`, `nearest_place`. The district of any position is the district of its nearest points. |
| [`data/vehicles.tsv`](data/vehicles.tsv) | 327 | `model_hash` (64-bit), `model_name`, `model_name_guessed`, `label`, `text`, `make_label`, `make`, `class_label`, `class` |
| [`data/npc_outfits.json`](data/npc_outfits.json) | 64 | outfit hash (first 4 bytes of the look) and the full look bytes |
| [`data/meta.json`](data/meta.json) | — | counts, section descriptions, overlap check |

### Lists split by category

Each of these folders has one file per category. All files in a folder have the same columns. The category names were given by us from the content of each table; the game does not name them (see METHOD.md).

| Folder | Entries | Columns | Categories |
|---|---|---|---|
| [`data/locations/`](data/locations) | 3,535 locations | `name`, `x`, `y`, `z`, `label`, `sources`, `poi_kind`, `poi_flags`, `shop_type`, `shop_subtype`, `shop_id` | `places` (named places with no more specific type), `food`, `restaurants_and_bars`, `clothing_stores`, `convenience_stores`, `liquor_stores`, `gun_stores`, `pawn_shops`, `electronics_stores`, `sports_stores`, `souvenir_shops`, `jewelry_stores`, `tattoo_parlors`, `gyms`, `banks`, `loans`, `gas_stations`, `ev_chargers`, `pay_n_spray`, `vehicle_workshops`, `impound_lots`, `shooting_ranges`, `boats`, `building_floors`, `districts`, `areas`, `road_segments`, `venues`, `properties`, `pool_tables`, `story_missions`, `missions`, `side_jobs`, `challenges`, `activities`, `contacts`, `pickups`, `collectibles`, `criminal_businesses`, `meditation_and_vehicles`, `interactables`, `map_filters`, `other_businesses` |
| [`data/label_tables/`](data/label_tables) | 11,443 names | `table`, `index`, `label`, `text` | `animals`, `animal_quality` (pelts as Imaculada / Boa / Arruinada), `fish`, `treasures`, `weapons`, `inventory_items`, `shop_items`, `scavenge_items`, `clothing`, `liveries_and_patterns`, `skin_tones`, `vehicles`, `vehicle_makes`, `vehicle_classes`, `photo_collections`, `card_variants`, `radio_stations`, `water_bodies`, `roads_and_landmarks`, `road_segments`, `road_signs`, `bus_routes`, `place_names` (places with no position), `speakers`, `npc_roles`, `missions_and_objectives`, `races_and_activities`, `phone_and_social`, `map_filters`, `ui_menus` |
| [`data/items/`](data/items) | 769 in 6 lists | `list`, `item`, `text` | `food_and_drink`, `food_and_drink_2`, `weapons`, `weapons_and_variants`, `weapons_and_variants_2`, `melee_weapons` |

**Changed in v5:** `places.tsv`, `pois/`, `shops/` and `map_points/` are merged into `locations/`. The game keeps the same place in several tables (named places, map POIs, the shop table and other map tables); each real location is now **one row**, and `sources` says where it was found: `place`, `poi`, `shop` and `map:<table ids>`. POI and shop fields are kept in their own columns. Place names that already have a position were removed from `label_tables/`; the rest are in `label_tables/place_names.tsv`.

**Fixed in v5:** the map-point coordinates in v4 and v4.1 were shifted by one record (most points had the position of their neighbour). The scanner now picks the coordinate offset that matches known positions; 99% of the points that can be checked sit within 60 m of the game's own POI or place position.

`locations` (the `map:` part) and `label_tables` come from a generic scan for any table of text labels (METHOD.md). A table id is its first label and its stride in bytes.

## Notes

- **Language:** the strings are the game's **Brazilian Portuguese (pt-BR)** localisation. The hashes do not depend on the language, so you can join them with the text of other languages.
- **Hashes:** 32-bit, upper-case hex, as the game stores them. Vehicle model keys are 64-bit (see METHOD.md).
- **Escapes:** a tab, newline or backslash inside a value is written as `\t`, `\n` or `\\`.
- **Source:** everything was observed live in memory. Nothing comes from static RE or from other projects' data.
- **Overlap with public projects** (checked 2026-12-08 against VISE and the other public repos we know of):

  | Section | Already public |
  |---|---|
  | texts | 24 of a 3,000 sample (v1 data) |
  | street names | 53 of 1,541 (1 hash) |
  | scenarios | 2 of 742 |
  | radio | 93 of 1,580 |
  | districts | 11 of 33 names, with no positions |
  | POIs (now in locations) | 24 of 1,136 |
  | shops (now in locations) | 1 of 139 |
  | items | 22 of 595 |
  | vehicles | **all 327** model names and 64-bit keys are already in VISE's static asset catalog. What this repo adds is the runtime confirmation, the pt-BR names, make and class. |
  | other locations, label_tables | not compared yet |

## Licence

This is shared for modding research and contains no game files. The strings and names are game text and belong to their owner. Credit is welcome but not required.

## Clothing (2.1.23)

- `items/clothing.tsv`: every clothing piece by its id (the 8 hex digits Hot-CofVIe's menu shows): `item`, `category`, `name_en`, `style_en`, `name_br`, `style_br` (4,859 pieces).
- `items/clothing_names.tsv`: Hot-CofVIeNet's names, `<id> <tab> <description>` (4,813 pieces, all also in `clothing.tsv`).
- Shown on the dashboard under Game Assets > Clothing.
