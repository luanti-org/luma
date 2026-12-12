package tui

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	_ "modernc.org/sqlite"

	"github.com/luanti-org/luma/internal/content"
	"github.com/luanti-org/luma/internal/engine"
)

func setupInspectWorld(t *testing.T) (engine.Info, content.World) {
	t.Helper()
	eng, w := setupWorldTestEnv(t)

	worldMT := strings.Join([]string{
		"world_name = My World",
		"gameid = mygame",
		"backend = sqlite3",
		"player_backend = sqlite3",
		"mod_storage_backend = sqlite3",
		"auth_backend = sqlite3",
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(w.Path, "world.mt"), []byte(worldMT), 0o644); err != nil {
		t.Fatal(err)
	}

	exec := func(name string, stmts ...string) {
		db, err := sql.Open("sqlite", filepath.Join(w.Path, name))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		for _, s := range stmts {
			if _, err := db.Exec(s); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
	}

	exec("players.sqlite",
		`CREATE TABLE player (name TEXT PRIMARY KEY, pitch NUMERIC, yaw NUMERIC, posX NUMERIC, posY NUMERIC, posZ NUMERIC, hp INT, breath INT, creation_date DATETIME, modification_date DATETIME)`,
		`CREATE TABLE player_metadata (player TEXT, metadata TEXT, value TEXT, PRIMARY KEY (player, metadata))`,
		`CREATE TABLE player_inventories (player TEXT, inv_id INT, inv_width INT, inv_name TEXT, inv_size INT, PRIMARY KEY (player, inv_id))`,
		`CREATE TABLE player_inventory_items (player TEXT, inv_id INT, slot_id INT, item TEXT, PRIMARY KEY (player, inv_id, slot_id))`,
		`INSERT INTO player VALUES ('alice', 5.0, 90.0, 100.0, 20.0, -40.0, 19, 10, '2026-01-01 00:00:00', '2026-01-02 00:00:00')`,
		`INSERT INTO player VALUES ('bob', 0, 0, 0, 0, 0, 20, 10, '2026-01-03 00:00:00', '2026-01-03 00:00:00')`,
		`INSERT INTO player_metadata VALUES ('alice', 'home', '(10,2,-4)')`,
		`INSERT INTO player_inventories VALUES ('alice', 0, 8, 'main', 32)`,
		`INSERT INTO player_inventory_items VALUES ('alice', 0, 0, 'default:pick_steel')`,
	)
	exec("auth.sqlite",
		`CREATE TABLE auth (id INTEGER PRIMARY KEY, name TEXT UNIQUE, password TEXT, last_login INTEGER)`,
		`CREATE TABLE user_privileges (id INTEGER, privilege TEXT, PRIMARY KEY (id, privilege))`,
		`INSERT INTO auth VALUES (1, 'alice', '#1#SECRET#HASH', 1735821000)`,
		`INSERT INTO user_privileges VALUES (1, 'interact'), (1, 'shout')`,
	)

	db, err := sql.Open("sqlite", filepath.Join(w.Path, "mod_storage.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE entries (modname TEXT, key BLOB, value BLOB, PRIMARY KEY (modname, key))`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO entries VALUES (?, ?, ?)`, "areas", []byte("bin"), []byte{0x00, 0xfe, 0x01}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO entries VALUES (?, ?, ?)`, "areas", []byte("cfg"), []byte(`{"enabled":true,"max":5}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO entries VALUES (?, ?, ?)`, "homes", []byte("alice"), []byte("(10,2,-4)")); err != nil {
		t.Fatal(err)
	}
	db.Close()

	w2, err := content.ScanWorld(w.Path)
	if err != nil {
		t.Fatal(err)
	}
	return eng, w2
}

func TestWorldInspectPlayersFlow(t *testing.T) {
	eng, w := setupInspectWorld(t)
	m := New(eng, nil, "").openWorldDetail(w)
	m.worldCursor = worldActPlayers

	next, _ := m.Update(keyType(tea.KeyEnter))
	m = next.(model)
	if m.screen != screenWorldPlayers {
		t.Fatalf("expected screenWorldPlayers, got %v", m.screen)
	}

	view := m.View()
	for _, want := range []string{"My World - players", "alice", "bob", "(10.0, 2.0, -4.0)", "2025-01-02 12:30 UTC"} {
		if !strings.Contains(view, want) {
			t.Errorf("players view missing %q:\n%s", want, view)
		}
	}

	// Open alice detail.
	next, _ = m.Update(keyType(tea.KeyEnter))
	m = next.(model)
	if m.screen != screenWorldPlayerDetail {
		t.Fatalf("expected screenWorldPlayerDetail, got %v", m.screen)
	}

	detail := m.View()
	for _, want := range []string{"player: alice", "hp/breath:   19 / 10", "interact, shout", "home = (10,2,-4)", "[0] default:pick_steel"} {
		if !strings.Contains(detail, want) {
			t.Errorf("player detail missing %q:\n%s", want, detail)
		}
	}
	if strings.Contains(detail, "SECRET") {
		t.Errorf("password hash leaked:\n%s", detail)
	}

	// Esc back to players list, then back to world detail.
	next, _ = m.Update(keyType(tea.KeyEsc))
	m = next.(model)
	if m.screen != screenWorldPlayers {
		t.Fatalf("expected screenWorldPlayers, got %v", m.screen)
	}
	next, _ = m.Update(keyType(tea.KeyEsc))
	m = next.(model)
	if m.screen != screenWorldDetail {
		t.Fatalf("expected screenWorldDetail, got %v", m.screen)
	}
}

func TestWorldInspectModStorageFlow(t *testing.T) {
	eng, w := setupInspectWorld(t)
	m := New(eng, nil, "").openWorldDetail(w)
	m.worldCursor = worldActModStorage

	next, _ := m.Update(keyType(tea.KeyEnter))
	m = next.(model)
	if m.screen != screenWorldModStorage {
		t.Fatalf("expected screenWorldModStorage, got %v", m.screen)
	}

	view := m.View()
	if !strings.Contains(view, "areas") || !strings.Contains(view, "2 entries") || !strings.Contains(view, "1 entry") {
		t.Errorf("mod storage list unexpected:\n%s", view)
	}

	// Open "areas" entries.
	next, _ = m.Update(keyType(tea.KeyEnter))
	m = next.(model)
	if m.screen != screenWorldModStorageEntries {
		t.Fatalf("expected screenWorldModStorageEntries, got %v", m.screen)
	}

	// First entry is binary "bin".
	next, _ = m.Update(keyType(tea.KeyEnter))
	m = next.(model)
	if m.screen != screenWorldModStorageValue {
		t.Fatalf("expected screenWorldModStorageValue, got %v", m.screen)
	}
	binView := m.View()
	if !strings.Contains(binView, "[binary]") || !strings.Contains(binView, "binary value (3 bytes, base64):") {
		t.Errorf("binary view unexpected:\n%s", binView)
	}

	// Back to entries, move to JSON entry "cfg", open it and toggle raw/pretty.
	next, _ = m.Update(keyType(tea.KeyEsc))
	m = next.(model)
	next, _ = m.Update(keyType(tea.KeyDown))
	m = next.(model)
	next, _ = m.Update(keyType(tea.KeyEnter))
	m = next.(model)

	pretty := m.View()
	if !strings.Contains(pretty, "[json]") || !strings.Contains(pretty, `"enabled": true`) {
		t.Errorf("expected pretty JSON view:\n%s", pretty)
	}

	next, _ = m.Update(keyRune('r'))
	m = next.(model)
	raw := m.View()
	if !strings.Contains(raw, "[raw]") || !strings.Contains(raw, `{"enabled":true,"max":5}`) {
		t.Errorf("expected raw JSON view:\n%s", raw)
	}

	// Back out to world detail.
	for _, want := range []screen{screenWorldModStorageEntries, screenWorldModStorage, screenWorldDetail} {
		next, _ = m.Update(keyType(tea.KeyEsc))
		m = next.(model)
		if m.screen != want {
			t.Fatalf("expected %v, got %v", want, m.screen)
		}
	}
}

func TestWorldInspectErrorsAndWarnings(t *testing.T) {
	eng, w := setupInspectWorld(t)

	// Valid players + unsupported auth shows warning banner and still lists players.
	worldMT := "world_name = My World\ngameid = mygame\nplayer_backend = sqlite3\nauth_backend = postgresql\nmod_storage_backend = postgresql\n"
	if err := os.WriteFile(filepath.Join(w.Path, "world.mt"), []byte(worldMT), 0o644); err != nil {
		t.Fatal(err)
	}
	w2, err := content.ScanWorld(w.Path)
	if err != nil {
		t.Fatal(err)
	}

	m := New(eng, nil, "").openWorldDetail(w2).openWorldPlayers()
	pview := m.View()
	if !strings.Contains(pview, "warning: unsupported auth backend") || !strings.Contains(pview, "alice") {
		t.Errorf("expected auth warning + player list:\n%s", pview)
	}

	m = m.openWorldModStorage()
	sview := m.View()
	if !strings.Contains(sview, "error: unsupported mod_storage backend") {
		t.Errorf("expected mod_storage error:\n%s", sview)
	}
}
