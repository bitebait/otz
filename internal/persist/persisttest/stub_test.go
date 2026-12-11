// SPDX-License-Identifier: GPL-3.0-or-later

package persisttest_test

import (
	"reflect"
	"testing"

	"github.com/bitebait/otz/internal/enums"
	"github.com/bitebait/otz/internal/persist"
	"github.com/bitebait/otz/internal/persist/persisttest"
	"github.com/bitebait/otz/internal/position"
)

func TestStubDefaults(t *testing.T) {
	value := reflect.ValueOf(persisttest.Stub{})
	for i := 0; i < value.NumMethod(); i++ {
		name, method := value.Type().Method(i).Name, value.Method(i)
		t.Run(name+"/zero", func(t *testing.T) {
			checkStubDefaults(t, name, method, nil)
		})
		t.Run(name+"/populated", func(t *testing.T) {
			checkStubDefaults(t, name, method, populatedArguments(t))
		})
	}
}

func checkStubDefaults(t *testing.T, name string, method reflect.Value, inputs map[reflect.Type]reflect.Value) {
	t.Helper()
	args := make([]reflect.Value, method.Type().NumIn())
	for i := range args {
		typ := method.Type().In(i)
		if inputs == nil {
			args[i] = reflect.Zero(typ)
			continue
		}
		arg, ok := inputs[typ]
		if !ok {
			t.Fatalf("missing populated argument %d of type %s", i+1, typ)
		}
		args[i] = arg
	}

	for i, got := range method.Call(args) {
		want := reflect.Zero(got.Type())
		switch {
		case name == "DeleteCharacter" && i == 1:
			want = reflect.ValueOf(persist.DeleteCharacterInternal)
		case name == "GetBanData" && i == 0:
			want = args[0]
		case name == "GetGuildLevel":
			want = reflect.ValueOf(enums.GUILDLEVEL_NONE)
		case name == "LoadGlobalStorage" && i == 1:
			want = reflect.ValueOf(true)
		}
		if !reflect.DeepEqual(got.Interface(), want.Interface()) {
			t.Errorf("return value %d = %#v, want %#v", i+1, got.Interface(), want.Interface())
		}
	}
}

func populatedArguments(t *testing.T) map[reflect.Type]reflect.Value {
	pos := position.Position{X: 100, Y: 200, Z: 7}
	values := []any{
		true, "Test Player", uint16(1), uint32(42), int16(2), int32(3), int64(1700000000),
		enums.PlayerFlag_CannotAttackPlayer,
		enums.PlayerCustomFlag_CanSeePosition,
		enums.GUILDLEVEL_MEMBER,
		enums.ACTION_BANISHMENT,
		enums.WAR_ENEMY,
		persist.BanPlayer,
		persist.PlayerBanBanishment,
		persist.Account{Number: 42, PremiumDays: 7, Characters: []string{"Test Player"}},
		persist.BanRecord{
			Type: persist.BanPlayer, Action: enums.ACTION_BANISHMENT, ID: 1, Value: 2,
			Param: 3, Added: 4, AdminID: 5, Reason: 6, Expires: 7,
			Comment: "test comment", Statement: "test statement",
		},
		persist.CharacterCreation{AccountID: 42, Name: "Test Player", Position: pos},
		&persist.PlayerRecord{GUID: 43, AccountID: 42, Level: 10},
		map[persist.StorageKey]string{"1": "test value"},
		[]persist.DeathKiller{{PlayerGUID: 44, Last: true}},
		&persist.GuildKill{GuildID: 1, WarID: 2},
		[]persist.HouseSync{{ID: 1, Flags: persist.HouseSyncPrice, Price: 100}},
		persist.HouseRecord{ID: 1, Owner: 43},
		[]persist.HouseRecord{{ID: 1, Owner: 43}},
		[]persist.HouseBlob{{HouseID: 1, Data: []byte{2}}},
		pos,
		[]persist.TileRow{{ID: 1, HouseID: 1, Pos: pos}},
		[]persist.TileItemRow{{TileID: 1, SID: 1, ItemType: 100, Count: 1}},
		func(guid uint32) bool {
			t.Errorf("DeleteCharacter called ownsHouse(%d)", guid)
			return true
		},
	}
	inputs := make(map[reflect.Type]reflect.Value, len(values))
	for _, input := range values {
		value := reflect.ValueOf(input)
		inputs[value.Type()] = value
	}
	return inputs
}

type accountStub struct {
	persisttest.Stub
	account persist.Account
}

func (s accountStub) GetAccountID(name string) (uint32, bool) {
	if name == s.account.Name {
		return s.account.Number, true
	}
	return s.Stub.GetAccountID(name)
}

func (s accountStub) LoadAccount(id uint32, preLoad bool) persist.Account {
	if id == s.account.Number {
		return s.account
	}
	return s.Stub.LoadAccount(id, preLoad)
}

func TestStubEmbedding(t *testing.T) {
	account := persist.Account{Number: 42, Name: "test-account", Characters: []string{"Test Player"}}
	var store persist.AccountAuth = accountStub{account: account}
	var other persist.AccountAuth = accountStub{account: persist.Account{Number: 43, Name: "other-account"}}

	if id, ok := store.GetAccountID(account.Name); !ok || id != account.Number {
		t.Errorf("GetAccountID(%q) = (%d, %t), want (%d, true)", account.Name, id, ok, account.Number)
	}
	if got := store.LoadAccount(account.Number, true); !reflect.DeepEqual(got, account) {
		t.Errorf("LoadAccount(%d) = %+v, want %+v", account.Number, got, account)
	}
	if id, ok := other.GetAccountID(account.Name); id != 0 || ok {
		t.Errorf("other.GetAccountID(%q) = (%d, %t), want (0, false)", account.Name, id, ok)
	}
	if password, ok := store.GetPassword(account.Number, account.Characters[0]); password != "" || ok {
		t.Errorf("embedded GetPassword = (%q, %t), want (empty, false)", password, ok)
	}
	changed := account
	changed.Name = "changed"
	if store.SaveAccount(changed) {
		t.Error("embedded SaveAccount succeeded")
	}
	if got := store.LoadAccount(account.Number, true); !reflect.DeepEqual(got, account) {
		t.Errorf("LoadAccount after rejected save = %+v, want %+v", got, account)
	}
}
