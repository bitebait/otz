package persist

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/db"
)

func TestWorldSavePlayerOrder(t *testing.T) {
	players := worldSaveRecords(false).Players
	reversed := []PlayerRecord{players[1], players[0]}
	t.Run("owners", func(t *testing.T) {
		storage := worldSaveStorage{players: reversed, globals: worldStoragePlan{save: true}}
		want := []storageOwner{{id: 7}, {player: true, id: 100}, {player: true, id: 101}}
		if got := storage.owners(7); !slices.Equal(got, want) {
			t.Fatalf("owners = %v, want global first and players by GUID %v", got, want)
		}
		if reversed[0].GUID != 101 {
			t.Fatal("owners reordered the caller's snapshot")
		}
	})
	for _, test := range []struct {
		name string
		save func(db.ContextSource, context.Context) WorldSaveResult
	}{
		{"SaveWorld", func(src db.ContextSource, ctx context.Context) WorldSaveResult {
			return NewWorldSaveWriter(src, Config{}).SaveWorld(ctx, WorldSaveBatch{Players: reversed})
		}},
		{"Transfer", func(src db.ContextSource, ctx context.Context) WorldSaveResult {
			batch := TransferBatch{}
			for _, p := range reversed {
				batch.Players = append(batch.Players, TransferPlayer{Record: p})
			}
			return NewWorldSaveWriter(src, Config{}).Transfer(ctx, batch)
		}},
	} {
		t.Run(test.name+"/sqlite", func(t *testing.T) {
			d := worldSaveFixture(t, env)
			mustExec(t, d, "CREATE TABLE save_order (seq INTEGER PRIMARY KEY AUTOINCREMENT, player_id INTEGER)")
			mustExec(t, d, "CREATE TRIGGER log_player_update AFTER UPDATE ON players BEGIN INSERT INTO save_order (player_id) VALUES (NEW.id); END")
			var checked []string // GUIDs in the order the save flags were read
			src := &worldSaveSource{ContextSource: d, query: func(q string, args []any) {
				if strings.HasPrefix(q, "SELECT `save` FROM `players`") {
					checked = append(checked, fmt.Sprint(args[0]))
				}
			}}
			if got := test.save(src, t.Context()); got.Outcome != WorldSaveCommitted || got.Err != nil {
				t.Fatalf("save = %+v", got)
			}
			if !slices.Equal(checked, []string{"100", "101"}) {
				t.Fatalf("save flag reads = %q, want GUID order 100, 101", checked)
			}
			wantRows(t, "write order", rows(t, d, "SELECT `player_id` FROM `save_order` ORDER BY `seq`", "player_id"),
				"player_id=101", "player_id=100")
		})
	}
}
