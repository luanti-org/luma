package content

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func names(worlds []World) []string {
	var out []string
	for _, w := range worlds {
		out = append(out, w.Name)
	}
	return out
}

func TestScanWorlds(t *testing.T) {
	root := t.TempDir()
	env, def := filepath.Join(root, "env"), filepath.Join(root, "worlds")

	writeFile(t, filepath.Join(env, "e1", "world.mt"), "gameid = mtg\n")
	writeFile(t, filepath.Join(def, "named", "world.mt"), "world_name = Pretty Name\ngameid = mtg\nbackend = sqlite3\n")
	writeFile(t, filepath.Join(def, "old", "map_meta.txt"), "seed = 1\n")
	writeFile(t, filepath.Join(def, "nogame", "world.mt"), "world_name = x\n")
	writeFile(t, filepath.Join(def, "notworld", "readme.txt"), "hi\n")
	writeFile(t, filepath.Join(def, "afile"), "not a dir\n")
	writeFile(t, filepath.Join(root, "world", "world.mt"), "gameid = mtg\n") // legacy location, never scanned

	worlds, err := ScanWorlds([]string{env, def, filepath.Join(root, "missing")})
	if err != nil {
		t.Fatalf("ScanWorlds: %v", err)
	}
	if got, want := names(worlds), []string{"e1", "Pretty Name", "old"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("names = %v, want %v", got, want)
	}

	named := worlds[1]
	if named.Folder != "named" || named.GameID != "mtg" || named.Backend != "sqlite3" || named.Legacy {
		t.Errorf("named = %+v", named)
	}
	old := worlds[2]
	if old.GameID != LegacyGameID || !old.Legacy {
		t.Errorf("old = %+v, want legacy gameid", old)
	}
}

func TestScanWorld(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "w")
	writeFile(t, filepath.Join(dir, "world.mt"), "gameid = mtg\nload_mod_a = true\nload_mod_b = false\nload_mod_c = nil\nload_mod_d = mods/pack/d\nload_mod_ = true\n")
	writeFile(t, filepath.Join(dir, "worldmods", "x", "init.lua"), "")
	writeFile(t, filepath.Join(dir, "game", "game.conf"), "")

	for _, path := range []string{dir, filepath.Join(dir, "world.mt")} {
		w, err := ScanWorld(path)
		if err != nil {
			t.Fatalf("ScanWorld(%s): %v", path, err)
		}
		if w.Path != dir || w.Name != "w" || !w.HasWorldMods || !w.HasEmbeddedGame {
			t.Errorf("ScanWorld(%s) = %+v", path, w)
		}
		want := map[string]string{"a": "true", "d": "mods/pack/d"}
		if !reflect.DeepEqual(w.EnabledMods, want) {
			t.Errorf("EnabledMods = %v, want %v", w.EnabledMods, want)
		}
	}

	if _, err := ScanWorld(root); !errors.Is(err, ErrNotWorld) {
		t.Errorf("ScanWorld(no world) err = %v, want ErrNotWorld", err)
	}
	if _, err := ScanWorld(filepath.Join(root, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("ScanWorld(missing) err = %v, want not exist", err)
	}
}

func TestFindWorld(t *testing.T) {
	worlds := []World{
		{Name: "Alpha", Folder: "alpha", Path: "/w/alpha"},
		{Name: "alpha", Folder: "beta", Path: "/w/beta"},
		{Name: "Dup", Folder: "d1", Path: "/w/d1"},
		{Name: "Dup", Folder: "d2", Path: "/w/d2"},
	}

	tests := []struct {
		name, want, err string
	}{
		{"Alpha", "/w/alpha", ""},
		{"alpha", "/w/beta", ""}, // world_name beats folder name
		{"d2", "/w/d2", ""},
		{"Dup", "", "ambiguous"},
		{"nope", "", "no world named"},
	}
	for _, tt := range tests {
		w, err := FindWorld(worlds, tt.name)
		if tt.err != "" {
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Errorf("FindWorld(%q) err = %v, want %q", tt.name, err, tt.err)
			}
			continue
		}
		if err != nil || w.Path != tt.want {
			t.Errorf("FindWorld(%q) = %s, %v, want %s", tt.name, w.Path, err, tt.want)
		}
	}
}

func TestLoadedMods(t *testing.T) {
	root := t.TempDir()
	game, worldmods, mods := filepath.Join(root, "game"), filepath.Join(root, "worldmods"), filepath.Join(root, "mods")

	writeFile(t, filepath.Join(game, "default", "init.lua"), "")
	writeFile(t, filepath.Join(game, "patched", "init.lua"), "")
	writeFile(t, filepath.Join(worldmods, "patched", "init.lua"), "")
	writeFile(t, filepath.Join(worldmods, "wm", "init.lua"), "")
	writeFile(t, filepath.Join(mods, "yes", "init.lua"), "")
	writeFile(t, filepath.Join(mods, "off", "init.lua"), "")
	writeFile(t, filepath.Join(mods, "unlisted", "init.lua"), "")
	writeFile(t, filepath.Join(mods, "pack", "modpack.conf"), "name = pack\n")
	writeFile(t, filepath.Join(mods, "pack", "member", "init.lua"), "")
	writeFile(t, filepath.Join(mods, "pack", "pinned", "init.lua"), "")
	writeFile(t, filepath.Join(mods, "elsewhere", "init.lua"), "")
	writeFile(t, filepath.Join(mods, "default", "init.lua"), "")

	scan := func(dir string) []Mod {
		m, err := ScanMods(dir)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}

	w := World{EnabledMods: map[string]string{
		"yes":       "true",
		"member":    "1",
		"pinned":    "mods/pack/pinned",
		"elsewhere": "mods/other/elsewhere",
		"default":   "true",
		"gone":      "true",
	}}
	got := w.LoadedMods(scan(game), scan(worldmods), scan(mods), mods)

	bySource := map[string]LoadedMod{}
	for _, m := range got.Mods {
		bySource[m.Name] = m
	}
	check := func(name string, src, overrides ModSource) {
		t.Helper()
		m, ok := bySource[name]
		if !ok {
			t.Errorf("%s not loaded", name)
			return
		}
		if m.Source != src || m.Overrides != overrides {
			t.Errorf("%s = %s overriding %q, want %s overriding %q", name, m.Source, m.Overrides, src, overrides)
		}
	}
	check("patched", SourceWorldMods, SourceGame)
	check("wm", SourceWorldMods, "")
	check("yes", SourceMods, "")
	check("member", SourceMods, "")
	check("pinned", SourceMods, "")
	check("default", SourceMods, SourceGame)

	if p := bySource["pinned"]; p.Pinned != "mods/pack/pinned" || p.Pack != "pack" {
		t.Errorf("pinned = %+v", p)
	}
	for _, name := range []string{"off", "unlisted", "elsewhere"} {
		if _, ok := bySource[name]; ok {
			t.Errorf("%s loaded, want not", name)
		}
	}
	if want := []string{"elsewhere", "gone"}; !reflect.DeepEqual(got.Missing, want) {
		t.Errorf("Missing = %v, want %v", got.Missing, want)
	}
	if len(got.Mods) != 6 {
		t.Errorf("loaded %d mods, want 6: %+v", len(got.Mods), got.Mods)
	}
}

func TestIsYes(t *testing.T) {
	for s, want := range map[string]bool{
		"true": true, "Yes": true, "y": true, " 1 ": true, "2abc": true, "-1": true,
		"false": false, "0": false, "": false, "mods/x": false, "no": false,
	} {
		if got := isYes(s); got != want {
			t.Errorf("isYes(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestLoadedModsConflicts(t *testing.T) {
	root := t.TempDir()
	game, mods := filepath.Join(root, "game"), filepath.Join(root, "mods")

	// same name twice in game mods: a conflict, unless a later source overrides it
	writeFile(t, filepath.Join(game, "a1", "init.lua"), "")
	writeFile(t, filepath.Join(game, "a1", "mod.conf"), "name = dup\n")
	writeFile(t, filepath.Join(game, "a2", "init.lua"), "")
	writeFile(t, filepath.Join(game, "a2", "mod.conf"), "name = dup\n")
	writeFile(t, filepath.Join(game, "b1", "init.lua"), "")
	writeFile(t, filepath.Join(game, "b1", "mod.conf"), "name = fixed\n")
	writeFile(t, filepath.Join(game, "b2", "init.lua"), "")
	writeFile(t, filepath.Join(game, "b2", "mod.conf"), "name = fixed\n")
	writeFile(t, filepath.Join(mods, "fixed", "init.lua"), "")
	// two mods/ mods conflicting over a game mod still override it
	writeFile(t, filepath.Join(game, "over", "init.lua"), "")
	writeFile(t, filepath.Join(mods, "o1", "init.lua"), "")
	writeFile(t, filepath.Join(mods, "o1", "mod.conf"), "name = over\n")
	writeFile(t, filepath.Join(mods, "o2", "init.lua"), "")
	writeFile(t, filepath.Join(mods, "o2", "mod.conf"), "name = over\n")
	// a modpack member and a plain mod of one name are different passes, the plain one wins
	writeFile(t, filepath.Join(mods, "pack", "modpack.conf"), "name = pack\n")
	writeFile(t, filepath.Join(mods, "pack", "shared", "init.lua"), "")
	writeFile(t, filepath.Join(mods, "shared", "init.lua"), "")

	scan := func(dir string) []Mod {
		m, err := ScanMods(dir)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	w := World{EnabledMods: map[string]string{"fixed": "true", "shared": "true", "over": "true"}}
	got := w.LoadedMods(scan(game), nil, scan(mods), mods)

	if want := []string{"dup", "over"}; !reflect.DeepEqual(got.Conflicts, want) {
		t.Errorf("Conflicts = %v, want %v", got.Conflicts, want)
	}
	for _, m := range got.Mods {
		if m.Name == "shared" && m.Pack != "" {
			t.Errorf("shared = %+v, want the plain mod", m)
		}
		if m.Name == "over" && (m.Source != SourceMods || m.Overrides != SourceGame) {
			t.Errorf("over = %+v, want a mods/ mod overriding the game", m)
		}
	}
}

func TestInspectWorldGameFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "w")
	writeFile(t, filepath.Join(dir, "world.mt"), "gameid = mtg\n")
	writeFile(t, filepath.Join(dir, "game"), "not a dir\n")

	w, err := ScanWorld(dir)
	if err != nil {
		t.Fatal(err)
	}
	info, err := InspectWorld(w, filepath.Join(dir, "games"), filepath.Join(dir, "mods"))
	if err != nil {
		t.Fatalf("InspectWorld: %v", err)
	}
	if !info.HasEmbeddedGame || !info.GameInstalled || len(info.Loaded.Mods) != 0 {
		t.Errorf("info = %+v, want an embedded game with no mods", info)
	}
}

func TestGameLabel(t *testing.T) {
	for _, tt := range []struct {
		info WorldInfo
		want string
	}{
		{WorldInfo{World: World{GameID: "mtg"}, GameInstalled: true}, "mtg"},
		{WorldInfo{World: World{GameID: "mtg"}}, "mtg (not installed)"},
		{WorldInfo{}, "no gameid (not installed)"},
		{WorldInfo{World: World{HasEmbeddedGame: true}, GameInstalled: true}, "no gameid (embedded game)"},
		{WorldInfo{World: World{GameID: LegacyGameID, Legacy: true}}, "minetest (not installed), from map_meta.txt"},
	} {
		if got := tt.info.GameLabel(); got != tt.want {
			t.Errorf("GameLabel() = %q, want %q", got, tt.want)
		}
	}
}

func TestResolveWorldBareWorldMT(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "w")
	writeFile(t, filepath.Join(dir, "world.mt"), "gameid = mtg\n")
	t.Chdir(dir)

	w, err := ResolveWorld(nil, "world.mt")
	if err != nil || w.Folder != "w" {
		t.Errorf("ResolveWorld(world.mt) = %+v, %v", w, err)
	}
}

func TestListWorldsNoDefaultDir(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "w", "world.mt"), "gameid = mtg\n")
	t.Chdir(root)

	worlds, err := ListWorlds([]string{"."}, "", "")
	if err != nil || len(worlds) != 1 || worlds[0].Source != WorldFromEnv {
		t.Errorf("ListWorlds = %+v, %v, want one env world", worlds, err)
	}
}

func TestInspectWorldGameSuffixAndAlias(t *testing.T) {
	root := t.TempDir()
	gamesDir := filepath.Join(root, "games")
	modsDir := filepath.Join(root, "mods")

	// minetest_game installed, world has gameid = minetest
	writeFile(t, filepath.Join(gamesDir, "minetest_game", "game.conf"), "title = Minetest Game\n")
	writeFile(t, filepath.Join(gamesDir, "minetest_game", "mods", "default", "init.lua"), "")
	w1Dir := filepath.Join(root, "w1")
	writeFile(t, filepath.Join(w1Dir, "world.mt"), "gameid = minetest\n")
	w1, err := ScanWorld(w1Dir)
	if err != nil {
		t.Fatal(err)
	}
	info1, err := InspectWorld(w1, gamesDir, modsDir)
	if err != nil {
		t.Fatalf("InspectWorld(minetest): %v", err)
	}
	if !info1.GameInstalled || info1.GamePath != filepath.Join(gamesDir, "minetest_game") {
		t.Errorf("minetest -> minetest_game: installed=%v path=%q", info1.GameInstalled, info1.GamePath)
	}
	if len(info1.Loaded.Mods) != 1 || info1.Loaded.Mods[0].Name != "default" {
		t.Errorf("expected default mod loaded from minetest_game, got %+v", info1.Loaded.Mods)
	}

	// plain folder "foo" installed with alias, world has gameid = foo_game or alias
	writeFile(t, filepath.Join(gamesDir, "foo", "game.conf"), "title = Foo\naliases = legacy_foo_game\n")
	for _, gameID := range []string{"foo_game", "legacy_foo", "legacy_foo_game"} {
		wDir := filepath.Join(root, "w_"+gameID)
		writeFile(t, filepath.Join(wDir, "world.mt"), "gameid = "+gameID+"\n")
		w, err := ScanWorld(wDir)
		if err != nil {
			t.Fatal(err)
		}
		info, err := InspectWorld(w, gamesDir, modsDir)
		if err != nil {
			t.Fatalf("InspectWorld(%s): %v", gameID, err)
		}
		if !info.GameInstalled || info.GamePath != filepath.Join(gamesDir, "foo") {
			t.Errorf("%s -> foo: installed=%v path=%q", gameID, info.GameInstalled, info.GamePath)
		}
	}
}
