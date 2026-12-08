// SPDX-License-Identifier: GPL-3.0-or-later

package world

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bitebait/otz/internal/dispatch"
	"github.com/bitebait/otz/internal/enums"
)

func TestChannelLogFormatsAndFiltersMessages(t *testing.T) {
	dir := t.TempDir() + "/"
	if err := os.Mkdir(dir+"chat", 0o755); err != nil {
		t.Fatal(err)
	}
	s, cl := chatScenario(t, fmt.Sprintf("logsDirectory = %q\nprefixChannelLogs = 'x-'\n", dir), cfx{"Alice", pos(110, 105, 7), 1})
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		clockAt(g, 1_700_000_000_000)
		g.PlayerOpenChannel(alice.id, 9)
		g.PlayerSay(alice.id, 9, enums.SPEAK_CHANNEL_Y, "", "texto")
		if !cl["Alice"].has("tochan:9:7:Alice:texto:0") {
			t.Fatalf("the speech arrived: %v", cl["Alice"].events())
		}
	})
	data, err := os.ReadFile(dir + "chat/x-Help.log")
	if err != nil {
		t.Fatal(err)
	}
	tm := time.Unix(1_700_000_000, 0).Local()
	want := fmt.Sprintf("[%d/%d/%d %d:%d:%d] Alice: texto\n", tm.Day(), int(tm.Month()), tm.Year(), tm.Hour(), tm.Minute(), tm.Second())
	if string(data) != want {
		t.Fatalf("log = %q, expected %q", data, want)
	}
	if _, err := os.Stat(dir + "chat/x-Rule Violations.log"); err != nil {
		t.Fatal("channel 3 is also LOGGED and opens the file on load")
	}
}

func TestClosingChatRemovesChannelMembership(t *testing.T) {
	for _, phase := range []string{"boot failed", "queue stopped"} {
		t.Run(phase, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "chat"), 0o755); err != nil {
				t.Fatal(err)
			}
			g := NewGame(nil, nil)
			g.Config = testConfig(t, fmt.Sprintf("logsDirectory = %q\n", dir+"/"))
			g.InitChat(loadChannelsXML(t, g, `<channel id="9" name="Help" logged="yes"/>
				<channel id="65535" name="Private Chat" logged="yes"/>`))
			defer g.CloseChat()
			g.chat.private[100] = g.newChatChannel(100, "Alice's Channel", chanFlagLogged)
			g.chat.guild[1] = g.newChatChannel(channelGuildID, "Clan", chanFlagLogged)
			channels := []*chatChannel{g.chat.normal[9], g.chat.private[100], g.chat.guild[1], g.chat.dummy}
			files := make([]*os.File, 0, len(channels))
			for _, ch := range channels {
				if ch == nil || ch.file == nil {
					t.Fatal("the channel should have an open log")
				}
				files = append(files, ch.file)
			}

			q := dispatch.New(dispatch.Options{})
			g.Attach(q)
			defer q.Shutdown()
			cl := &recClient{}
			if phase == "queue stopped" {
				if !q.Post(func() {
					defer q.Shutdown()
					help := g.chat.normal[9]
					player := &Player{client: cl}
					help.users[1] = player
					g.chat.private[100].users[1] = player
					help.talkNick("Alice", enums.SPEAK_CHANNEL_Y, "texto")
				}) {
					t.Fatal("the chat task should be queued")
				}
				q.Run()
				if !cl.has("chanmsg:9:7:Alice:texto") {
					t.Fatalf("speech before the interruption: %v", cl.events())
				}
				data, err := os.ReadFile(filepath.Join(dir, "chat", "Help.log"))
				if err != nil || !strings.HasSuffix(string(data), "] Alice: texto\n") {
					t.Fatalf("log before stop: %q, %v", data, err)
				}
			}

			before := len(cl.events())
			g.CloseChat()
			g.CloseChat()
			if len(cl.events()) != before {
				t.Fatalf("CloseChat sent packets: %v", since(cl, before))
			}
			for i, ch := range channels {
				// Probe the file without changing the log.
				if _, err := files[i].Write(nil); ch.file != nil || !errors.Is(err, os.ErrClosed) {
					t.Errorf("%s log opened after CloseChat: %v", ch.name, err)
				}
			}
		})
	}
}

// Without the log directory, the channel drops LOGGED and still accepts speech.
func TestChannelLogDirectoryMissingDropsFlag(t *testing.T) {
	s, cl := chatScenario(t, "logsDirectory = '/nonexistent-tfs-dir/'\n", cfx{"Alice", pos(110, 105, 7), 1})
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		if g.cs().normal[9].hasFlag(chanFlagLogged) {
			t.Fatal("LOGGED flag drops when file does not open")
		}
		g.PlayerOpenChannel(alice.id, 9)
		g.PlayerSay(alice.id, 9, enums.SPEAK_CHANNEL_Y, "", "ok")
		if !cl["Alice"].has("tochan:9:7:Alice:ok:0") {
			t.Fatal("the line follows")
		}
	})
}

func TestChatObserverOrderAndPublicChannels(t *testing.T) {
	s, _ := chatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1})
	s.must(func() {
		g, alice := s.g, s.pl("Alice")
		alice.level = 10
		var log []string
		g.SetChatObserver(chatObs{&log})
		g.Scripts = &chatHooks{recScripts: s.scripts,
			join:  func(p *Player, ch uint16, users []*Player) { log = append(log, fmt.Sprintf("join:%d", ch)) },
			leave: func(p *Player, ch uint16, users []*Player) { log = append(log, fmt.Sprintf("leave:%d", ch)) },
		}
		g.PlayerOpenChannel(alice.id, 5)
		g.PlayerSay(alice.id, 5, enums.SPEAK_CHANNEL_Y, "", "oi")
		g.PlayerCreatePrivateChannel(alice.id)
		g.PlayerSay(alice.id, 100, enums.SPEAK_CHANNEL_Y, "", "privado")
		g.PlayerCloseChannel(alice.id, 5)
		want := []string{"join:5", "add:5", "talk:5:oi", "join:100", "leave:5", "remove:5"}
		wantEvents(t, "observer", log, want)
	})
}

func TestReloadChat(t *testing.T) {
	s, cl := chatScenario(t, "", cfx{"Alice", pos(110, 105, 7), 1}, cfx{"Carol", pos(111, 105, 7), 1})
	s.must(func() {
		g, alice, carol := s.g, s.pl("Alice"), s.pl("Carol")
		alice.level = 10
		alice.guildID, alice.guild.name = 7, "Clan"
		g.PlayerRequestChannels(alice.id)
		g.PlayerOpenChannel(alice.id, 0)
		g.PlayerCreatePrivateChannel(alice.id)
		g.PlayerChannelInvite(alice.id, "Carol")
		g.PlayerOpenChannel(carol.id, 100)
		g.PlayerOpenChannel(alice.id, 5)
		cm := mark(cl["Carol"])
		if !g.reloadChat(loadChannelsXML(t, g, `<channel id="5" name="Novo"/>`), true) {
			t.Fatal("reload succeeded")
		}
		if len(chatEv(cl["Carol"], cm, "closepriv:")) != 0 {
			t.Fatal("reload deletes the private without 0xB3")
		}
		if g.chatGetChannel(alice, 0) == nil || g.chatGetChannel(alice, 5) == nil || g.cs().normal[5].name != "Novo" || g.cs().normal[6] != nil {
			t.Fatal("the guild stays and the new XML valley")
		}
		if len(g.cs().normal[5].users) != 0 || g.chatGetPrivateChannel(alice) != nil || g.cs().dummy != nil {
			t.Fatal("normal and private channels recreated from scratch; without 65535 in XML the dummy some")
		}
		if g.reloadChat(nil, false) || len(g.cs().normal) != 0 || g.chatGetChannel(alice, 0) == nil {
			t.Fatal("failure: normal clean, preserved guild")
		}
	})
}
