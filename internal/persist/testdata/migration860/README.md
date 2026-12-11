# TFS 0.4 save and reload fixture

Create a disposable database and import `schema-sqlite.sql` or
`schema-mysql.sql`, then `world.sql` and exactly one of `house-binary.sql`
or `house-relational.sql`. Both house files represent the same items.

The schemas come from The Forgotten Server 0.4 r3777, source commit
`f48d9ea00240afa792e3b8d07bb96aeab4290a1d`, files `schemas/sqlite.sql`
and `schemas/mysql.sql`. Both report schema version 26. The fixture
normalizes line endings and trailing whitespace. The MySQL file omits the
destructive reset statements and references the unique `(id, world_id)`
tile key so it imports on MySQL versions that reject non-unique referenced
keys. The data files are synthetic. Their player rows follow
`iologindata.cpp` and their house rows and binary tiles follow
`iomapserialize.cpp` in the same revision.

- World 0, town 1. Aster Wayfarer (100) and Briar Wayfarer (101) log in
  at (100, 100, 7). Both start at level 10 with 9,300 experience.
- Aster carries a backpack (1988) in slot 3 with a bag (1987) and a sword
  (2376). The bag has eight occupied slots: 90 gold coins (2148), then
  seven ham stacks (2671) of counts 1 through 7. Depot 1 contains a
  locker (2589) with a chest (2594) holding 12 gold coins. Aster's balance
  is 410 and player storage key 45000 has value `41`. Global key 45001
  has `before save`.
- House 1 is owned by Aster and grants Briar guest access (list 256).
  Paid until is 1700000000, there are two warnings, and the last warning
  is 1690000000. Tile (101, 100, 7) holds a bag with 32 gold coins and a
  book (1950) whose text is `Keepsake`.

The SQL test saves Aster with 100 gold in the nested bag, the seven ham
stacks, no sword, 15 depot gold, balance 415 and storage value `42`.
The house changes owner to Briar and lists Aster as a guest. The warning
count becomes one, timestamps are preserved, and the house bag has 37
gold and the same book. Global storage becomes `after save`. Reload
after the rejected save must reproduce this state and its commit marker.
A boot test can start from the same import and compare the effects of
its own gameplay scenario.
