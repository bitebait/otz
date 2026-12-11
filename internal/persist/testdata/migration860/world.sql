-- SPDX-License-Identifier: GPL-3.0-or-later

INSERT INTO `accounts` (`id`, `name`, `password`) VALUES (10, 'wayfarers', 'fixture');
INSERT INTO `players` (`id`, `name`, `account_id`, `group_id`, `level`, `experience`, `health`, `healthmax`, `town_id`, `posx`, `posy`, `posz`, `conditions`, `cap`, `balance`, `rank_id`)
VALUES (100, 'Aster Wayfarer', 10, 1, 10, 9300, 195, 195, 1, 100, 100, 7, X'', 490, 410, 0),
       (101, 'Briar Wayfarer', 10, 1, 10, 9300, 195, 195, 1, 100, 100, 7, X'', 490, 320, 0);

INSERT INTO `player_items` (`player_id`, `pid`, `sid`, `itemtype`, `count`, `attributes`)
VALUES (100, 3,   101, 1988,  1, X''),
       (100, 101, 102, 1987,  1, X''),
       (100, 101, 103, 2376,  1, X''),
       (100, 102, 104, 2148, 90, X'0F5A'),
       (100, 102, 105, 2671,  1, X'0F01'),
       (100, 102, 106, 2671,  2, X'0F02'),
       (100, 102, 107, 2671,  3, X'0F03'),
       (100, 102, 108, 2671,  4, X'0F04'),
       (100, 102, 109, 2671,  5, X'0F05'),
       (100, 102, 110, 2671,  6, X'0F06'),
       (100, 102, 111, 2671,  7, X'0F07');

INSERT INTO `player_depotitems` (`player_id`, `pid`, `sid`, `itemtype`, `count`, `attributes`)
VALUES (100, 1, 101, 2589, 1, X''),
       (100, 101, 102, 2594, 1, X''),
       (100, 102, 103, 2148, 12, X'0F0C');
INSERT INTO `player_storage` (`player_id`, `key`, `value`) VALUES (100, 45000, '41');
INSERT INTO `global_storage` (`key`, `world_id`, `value`) VALUES (45001, 0, 'before save');

INSERT INTO `houses` (`id`, `owner`, `paid`, `warnings`, `lastwarning`, `name`, `town`, `tiles`)
VALUES (1, 100, 1700000000, 2, 1690000000, 'Wayfarer Cottage', 1, 1);
INSERT INTO `house_lists` (`house_id`, `listid`, `list`) VALUES (1, 256, 'Briar Wayfarer');
