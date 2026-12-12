package cli

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/luanti-org/luma/internal/engine"
)

func seedDumpWorld(t *testing.T) (engine.Info, string) {
	t.Helper()
	eng, root := worldsInstall(t)
	dir := filepath.Join(root, "user", "worlds", "alpha")
	writeTestFile(t, filepath.Join(dir, "world.mt"), strings.Join([]string{
		"world_name = Alpha",
		"gameid = mtg",
		"backend = sqlite3",
		"player_backend = sqlite3",
		"mod_storage_backend = sqlite3",
		"auth_backend = sqlite3",
	}, "\n")+"\n")

	exec := func(name string, stmts ...string) {
		db, err := sql.Open("sqlite", filepath.Join(dir, name))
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
		`INSERT INTO player VALUES ('alice', 10, 180, 50, 20, -30, 20, 10, '2026-01-01 00:00:00', '2026-01-02 00:00:00')`,
		`INSERT INTO player VALUES ('bob', 0, 0, 0, 0, 0, 14, 9, '2026-01-03 00:00:00', '2026-01-03 00:00:00')`,
		`INSERT INTO player_metadata VALUES ('alice', 'note', 'line1' || char(10) || 'line2')`,
		`INSERT INTO player_inventories VALUES ('alice', 0, 8, 'main', 32)`,
		`INSERT INTO player_inventory_items VALUES ('alice', 0, 0, 'default:sword_steel')`,
	)
	exec("auth.sqlite",
		`CREATE TABLE auth (id INTEGER PRIMARY KEY, name TEXT UNIQUE, password TEXT, last_login INTEGER)`,
		`CREATE TABLE user_privileges (id INTEGER, privilege TEXT, PRIMARY KEY (id, privilege))`,
		`INSERT INTO auth VALUES (1, 'alice', '#1#DO_NOT_LEAK#HASH', 1735821000)`,
		`INSERT INTO user_privileges VALUES (1, 'interact'), (1, 'shout')`,
	)
	exec("mod_storage.sqlite",
		`CREATE TABLE entries (modname TEXT, key BLOB, value BLOB, PRIMARY KEY (modname, key))`,
		`INSERT INTO entries VALUES ('areas', CAST('next_id' AS BLOB), CAST('7' AS BLOB))`,
		`INSERT INTO entries VALUES ('homes', CAST('alice' AS BLOB), CAST('(5,2,-3)' AS BLOB))`,
	)

	return eng, dir
}

func TestWorldsDumpRequiresSelector(t *testing.T) {
	eng, _ := seedDumpWorld(t)

	for _, args := range [][]string{
		{"worlds", "dump"},
		{"worlds", "dump", "Alpha"},
		{"worlds", "dump", "-j", "Alpha"},
	} {
		code, out, errOut := runWorld(t, eng, WorldFlag{}, args...)
		if code != exitUsage || out != "" || !strings.Contains(errOut, "--players") || !strings.Contains(errOut, "--mod-storage") {
			t.Errorf("args %v: code=%d out=%q stderr=%q", args, code, out, errOut)
		}
	}

	code, _, errOut := runWorld(t, eng, WorldFlag{}, "worlds", "dump", "-p", "-P", "alice", "Alpha")
	if code != exitUsage || !strings.Contains(errOut, "can't be used together") {
		t.Errorf("conflicting player flags: code=%d stderr=%q", code, errOut)
	}

	code, _, errOut = runWorld(t, eng, WorldFlag{}, "worlds", "dump", "-m", "-M", "areas", "Alpha")
	if code != exitUsage || !strings.Contains(errOut, "can't be used together") {
		t.Errorf("conflicting mod flags: code=%d stderr=%q", code, errOut)
	}
}

func TestWorldsDumpTextAndFilters(t *testing.T) {
	eng, dir := seedDumpWorld(t)

	code, out, errOut := runWorld(t, eng, WorldFlag{}, "worlds", "dump", "-p", "Alpha")
	if code != exitOK || errOut != "" {
		t.Fatalf("-p: code=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{
		"Player: alice",
		"Position:   (5.0, 2.0, -3.0)",
		"Last login: 2025-01-02 12:30:00 UTC",
		"Privileges: interact, shout",
		"note = line1\n      line2",
		"[0] default:sword_steel",
		"Player: bob",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("-p missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "DO_NOT_LEAK") {
		t.Errorf("password hash leaked:\n%s", out)
	}

	// Single player + single mod combined, using world path.
	code, out, errOut = runWorld(t, eng, WorldFlag{}, "worlds", "dump", "-P", "alice", "-M", "areas", dir)
	if code != exitOK || errOut != "" {
		t.Fatalf("-P -M: code=%d stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "Player: alice") || strings.Contains(out, "Player: bob") {
		t.Errorf("player filter failed:\n%s", out)
	}
	if !strings.Contains(out, "Mod storage: areas (1)\n  next_id = 7") || strings.Contains(out, "homes") {
		t.Errorf("mod filter failed:\n%s", out)
	}

	// -w world works without positional arg.
	code, out, errOut = runWorld(t, eng, WorldFlag{Value: "Alpha", Explicit: true}, "worlds", "dump", "-m")
	if code != exitOK || errOut != "" || !strings.Contains(out, "Mod storage: areas") || !strings.Contains(out, "Mod storage: homes") {
		t.Errorf("-w -m: code=%d stderr=%q out:\n%s", code, errOut, out)
	}

	// Unknown player / unknown mod return error.
	code, _, errOut = runWorld(t, eng, WorldFlag{}, "worlds", "dump", "-P", "nobody", "Alpha")
	if code != exitError || !strings.Contains(errOut, `player "nobody" not found`) {
		t.Errorf("unknown player: code=%d stderr=%q", code, errOut)
	}
	code, _, errOut = runWorld(t, eng, WorldFlag{}, "worlds", "dump", "-M", "nope", "Alpha")
	if code != exitError || !strings.Contains(errOut, `no mod storage found for "nope"`) {
		t.Errorf("unknown mod: code=%d stderr=%q", code, errOut)
	}
}

func TestWorldsDumpJSON(t *testing.T) {
	eng, _ := seedDumpWorld(t)

	code, out, errOut := runWorld(t, eng, WorldFlag{}, "worlds", "dump", "-p", "-m", "-j", "Alpha")
	if code != exitOK || errOut != "" {
		t.Fatalf("json dump: code=%d stderr=%q", code, errOut)
	}

	var parsed struct {
		World      string `json:"world"`
		Players    []any  `json:"players"`
		ModStorage map[string][]struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		} `json:"mod_storage"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if parsed.World != "Alpha" || len(parsed.Players) != 2 || len(parsed.ModStorage["areas"]) != 1 {
		t.Errorf("parsed = %+v", parsed)
	}
	if strings.Contains(out, "DO_NOT_LEAK") {
		t.Errorf("password hash leaked in JSON:\n%s", out)
	}
}
