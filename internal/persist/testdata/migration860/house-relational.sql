-- SPDX-License-Identifier: GPL-3.0-or-later

INSERT INTO `tiles` (`id`, `world_id`, `house_id`, `x`, `y`, `z`) VALUES (7, 0, 1, 101, 100, 7);
INSERT INTO `tile_items` (`tile_id`, `world_id`, `sid`, `pid`, `itemtype`, `count`, `attributes`)
VALUES (7, 0, 1, 0, 1987,  1, X''),
       (7, 0, 2, 1, 2148, 32, X'0F20'),
       (7, 0, 3, 1, 1950,  1, X'80010004007465787401080000004B65657073616B65');
