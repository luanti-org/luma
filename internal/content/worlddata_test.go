package content

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func execSQL(t *testing.T, dbPath string, stmts ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("exec %q: %v", s, err)
		}
	}
}

func writeWorldFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func makeSQLiteWorld(t *testing.T, dir string) World {
	t.Helper()
	writeWorldFile(t, filepath.Join(dir, "world.mt"), strings.Join([]string{
		"world_name = Test World",
		"gameid = mtg",
		"backend = sqlite3",
		"player_backend = sqlite3",
		"mod_storage_backend = sqlite3",
		"auth_backend = sqlite3",
	}, "\n")+"\n")

	execSQL(t, filepath.Join(dir, "players.sqlite"),
		`CREATE TABLE player (
			name TEXT NOT NULL PRIMARY KEY,
			pitch NUMERIC NOT NULL,
			yaw NUMERIC NOT NULL,
			posX NUMERIC NOT NULL,
			posY NUMERIC NOT NULL,
			posZ NUMERIC NOT NULL,
			hp INT NOT NULL,
			breath INT NOT NULL,
			creation_date DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			modification_date DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE TABLE player_metadata (
			player TEXT NOT NULL,
			metadata TEXT NOT NULL,
			value TEXT NOT NULL,
			PRIMARY KEY (player, metadata)
		)`,
		`CREATE TABLE player_inventories (
			player TEXT NOT NULL,
			inv_id INT NOT NULL,
			inv_width INT NOT NULL,
			inv_name TEXT NOT NULL DEFAULT '',
			inv_size INT NOT NULL,
			PRIMARY KEY (player, inv_id)
		)`,
		`CREATE TABLE player_inventory_items (
			player TEXT NOT NULL,
			inv_id INT NOT NULL,
			slot_id INT NOT NULL,
			item TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (player, inv_id, slot_id)
		)`,
		`INSERT INTO player VALUES ('alice', 12.5, 90.0, 125.0, 40.0, -85.0, 18, 10, '2026-01-01 10:00:00', '2026-01-02 12:30:00')`,
		`INSERT INTO player VALUES ('bob', 0, 0, 0, 10, 0, 20, 10, '2026-01-03 00:00:00', '2026-01-03 00:00:00')`,
		`INSERT INTO player_metadata VALUES ('alice', 'home', '(0,10,0)')`,
		`INSERT INTO player_metadata VALUES ('alice', 'xp', '42')`,
		`INSERT INTO player_inventories VALUES ('alice', 0, 8, 'main', 32)`,
		`INSERT INTO player_inventories VALUES ('alice', 1, 3, 'craft', 9)`,
		`INSERT INTO player_inventory_items VALUES ('alice', 0, 0, 'default:pick_steel 1 500')`,
		`INSERT INTO player_inventory_items VALUES ('alice', 0, 1, '')`,
		`INSERT INTO player_inventory_items VALUES ('alice', 0, 2, 'default:torch 13')`,
	)

	execSQL(t, filepath.Join(dir, "auth.sqlite"),
		`CREATE TABLE auth (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT UNIQUE NOT NULL,
			password TEXT NOT NULL,
			last_login INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE user_privileges (
			id INTEGER,
			privilege TEXT,
			PRIMARY KEY (id, privilege)
		)`,
		`INSERT INTO auth (id, name, password, last_login) VALUES (1, 'alice', '#1#SECRET_SALT#SECRET_VERIFIER', 1735821000)`,
		`INSERT INTO user_privileges VALUES (1, 'shout'), (1, 'interact')`,
	)

	dbPath := filepath.Join(dir, "mod_storage.sqlite")
	execSQL(t, dbPath,
		`CREATE TABLE entries (
			modname TEXT NOT NULL,
			key BLOB NOT NULL,
			value BLOB NOT NULL,
			PRIMARY KEY (modname, key)
		)`,
	)
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO entries VALUES (?, ?, ?)`, "areas", []byte("next_id"), []byte("5")); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO entries VALUES (?, ?, ?)`, "areas", []byte("blob"), []byte{0x00, 0xff, 0x01}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO entries VALUES (?, ?, ?)`, "home", []byte("spawn"), []byte("(0,5,0)")); err != nil {
		t.Fatal(err)
	}
	db.Close()

	w, err := ScanWorld(dir)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestReadPlayersSQLite(t *testing.T) {
	// Include space and # in directory name to verify SQLite URI escaping.
	dir := filepath.Join(t.TempDir(), "world #1")
	w := makeSQLiteWorld(t, dir)

	summaries, authWarn, err := ListPlayers(w)
	if err != nil || authWarn != nil {
		t.Fatalf("ListPlayers: err=%v authWarn=%v", err, authWarn)
	}
	if len(summaries) != 2 || summaries[0].Name != "alice" || summaries[1].Name != "bob" {
		t.Fatalf("summaries = %+v", summaries)
	}
	if summaries[0].Pos != (Vec3{X: 12.5, Y: 4.0, Z: -8.5}) {
		t.Errorf("alice pos = %+v, want (12.5, 4, -8.5)", summaries[0].Pos)
	}
	if summaries[0].LastLogin != 1735821000 || !slices.Equal(summaries[0].Privileges, []string{"interact", "shout"}) {
		t.Errorf("alice auth = login %d privs %v", summaries[0].LastLogin, summaries[0].Privileges)
	}

	p, found, authWarn, err := ReadPlayer(w, "alice")
	if err != nil || authWarn != nil || !found {
		t.Fatalf("ReadPlayer(alice): found=%v err=%v authWarn=%v", found, err, authWarn)
	}
	if p.HP != 18 || p.Breath != 10 || p.Pitch != 12.5 || p.Yaw != 90.0 {
		t.Errorf("alice stats = %+v", p)
	}
	if p.Metadata["home"] != "(0,10,0)" || p.Metadata["xp"] != "42" {
		t.Errorf("alice meta = %+v", p.Metadata)
	}
	if len(p.Inventories) != 2 || p.Inventories[0].Name != "main" || len(p.Inventories[0].Items) != 2 {
		t.Errorf("alice inventories = %+v", p.Inventories)
	}
	if p.Inventories[0].Items[1] != (InventoryItem{Slot: 2, Item: "default:torch 13"}) {
		t.Errorf("second item = %+v", p.Inventories[0].Items[1])
	}

	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "SECRET_") {
		t.Errorf("password hash leaked in JSON: %s", raw)
	}

	_, found, _, err = ReadPlayer(w, "nobody")
	if err != nil || found {
		t.Errorf("ReadPlayer(nobody): found=%v err=%v", found, err)
	}
}

func TestReadModStorageSQLite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "world")
	w := makeSQLiteWorld(t, dir)

	mods, err := ListModStorageMods(w)
	if err != nil {
		t.Fatal(err)
	}
	wantMods := []ModStorageMod{{Name: "areas", EntryCount: 2}, {Name: "home", EntryCount: 1}}
	if !slices.Equal(mods, wantMods) {
		t.Errorf("mods = %+v, want %+v", mods, wantMods)
	}

	entries, err := ReadModStorage(w, "areas")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("areas entries = %+v", entries)
	}
	if string(entries[0].Key) != "blob" || IsTextBytes(entries[0].Value) {
		t.Errorf("expected binary blob entry first, got %+v", entries[0])
	}
	if !strings.HasPrefix(FormatStorageBytes(entries[0].Value), "<binary 3 bytes, base64:") {
		t.Errorf("FormatStorageBytes = %q", FormatStorageBytes(entries[0].Value))
	}
	b, err := json.Marshal(entries[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"value_base64":true`) {
		t.Errorf("binary JSON = %s", b)
	}

	all, err := ReadAllModStorage(w)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || len(all["home"]) != 1 {
		t.Errorf("ReadAllModStorage = %+v", all)
	}
}

func TestReadLegacyFilesBackend(t *testing.T) {
	dir := t.TempDir()
	// Omitted *_backend keys fall back to files, matching Luanti.
	writeWorldFile(t, filepath.Join(dir, "world.mt"), "world_name = Legacy\ngameid = mtg\n")
	writeWorldFile(t, filepath.Join(dir, "players", "singleplayer"), strings.Join([]string{
		"version = 1",
		"name = singleplayer",
		"hp = 15",
		"breath = 8",
		"pitch = 5.5",
		"yaw = 45",
		"position = (100,20,-50)",
		`extended_attributes = {"mode":"creative"}`,
		"PlayerArgsEnd",
		"List main 4",
		"Width 4",
		"Item default:dirt 10",
		"Empty",
		"Item default:torch",
		"Empty",
		"EndInventoryList",
		"EndInventory",
	}, "\n")+"\n")
	writeWorldFile(t, filepath.Join(dir, "auth.txt"), "singleplayer:#1#SECRET#HASH:fly,interact:1700000000\n")
	writeWorldFile(t, filepath.Join(dir, "mod_storage", "mymod"), `{"count": 1234567890, "title": "hi", "empty": null}`)

	w, err := ScanWorld(dir)
	if err != nil {
		t.Fatal(err)
	}

	players, authWarn, err := ReadPlayers(w)
	if err != nil || authWarn != nil {
		t.Fatalf("ReadPlayers: err=%v authWarn=%v", err, authWarn)
	}
	if len(players) != 1 {
		t.Fatalf("players = %+v", players)
	}
	p := players[0]
	if p.Name != "singleplayer" || p.HP != 15 || p.Breath != 8 || p.Pos != (Vec3{X: 10, Y: 2, Z: -5}) {
		t.Errorf("player = %+v", p)
	}
	if p.LastLogin != 1700000000 || !slices.Equal(p.Privileges, []string{"fly", "interact"}) {
		t.Errorf("auth = %d %v", p.LastLogin, p.Privileges)
	}
	if p.Metadata["mode"] != "creative" {
		t.Errorf("meta = %+v", p.Metadata)
	}
	if len(p.Inventories) != 1 || len(p.Inventories[0].Items) != 2 || p.Inventories[0].Items[1].Slot != 2 {
		t.Errorf("inventories = %+v", p.Inventories)
	}

	entries, err := ReadModStorage(w, "mymod")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 || string(entries[0].Value) != "1234567890" || string(entries[1].Value) != "" {
		t.Errorf("mod storage entries = %+v", entries)
	}

	// Path traversal in mod name must not escape mod_storage/.
	bad, err := ReadModStorage(w, "../world.mt")
	if err != nil || len(bad) != 0 {
		t.Errorf("traversal read returned %+v, %v", bad, err)
	}
}

func TestMissingSQLiteFilesNotCreated(t *testing.T) {
	dir := t.TempDir()
	writeWorldFile(t, filepath.Join(dir, "world.mt"), "gameid = mtg\nplayer_backend = sqlite3\nmod_storage_backend = sqlite3\nauth_backend = sqlite3\n")
	w, err := ScanWorld(dir)
	if err != nil {
		t.Fatal(err)
	}

	players, authWarn, err := ReadPlayers(w)
	if err != nil || authWarn != nil || len(players) != 0 {
		t.Fatalf("ReadPlayers = %v, %v, %v", players, authWarn, err)
	}
	storage, err := ReadAllModStorage(w)
	if err != nil || len(storage) != 0 {
		t.Fatalf("ReadAllModStorage = %v, %v", storage, err)
	}

	for _, name := range []string{"players.sqlite", "auth.sqlite", "mod_storage.sqlite"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s should not have been created", name)
		}
	}
}

func TestUnsupportedBackends(t *testing.T) {
	dir := t.TempDir()
	writeWorldFile(t, filepath.Join(dir, "world.mt"), strings.Join([]string{
		"gameid = mtg",
		"player_backend = postgresql",
		"mod_storage_backend = dummy",
		"auth_backend = leveldb",
	}, "\n")+"\n")
	w, err := ScanWorld(dir)
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := ReadPlayers(w); !errors.Is(err, ErrUnsupportedBackend) {
		t.Errorf("ReadPlayers err = %v, want ErrUnsupportedBackend", err)
	}
	if _, err := ReadAllModStorage(w); !errors.Is(err, ErrUnsupportedBackend) {
		t.Errorf("ReadAllModStorage err = %v, want ErrUnsupportedBackend", err)
	}

	// Valid players + unsupported auth returns players plus a non-fatal auth warning.
	writeWorldFile(t, filepath.Join(dir, "world.mt"), "gameid = mtg\nplayer_backend = sqlite3\nauth_backend = postgresql\n")
	w, err = ScanWorld(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, authWarn, err := ReadPlayers(w)
	if err != nil || !errors.Is(authWarn, ErrUnsupportedBackend) {
		t.Errorf("mixed backend: err=%v authWarn=%v", err, authWarn)
	}
}
