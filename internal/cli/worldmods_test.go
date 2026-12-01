package cli

import (
	"bytes"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/luanti-org/luma/internal/contentdb"
	"github.com/luanti-org/luma/internal/engine"
)

func runWorldWithCDB(t *testing.T, eng engine.Info, cdb *contentdb.Client, world WorldFlag, args ...string) (code int, stdout, stderr string) {
	t.Helper()

	var out, errOut bytes.Buffer
	c := &ctx{eng: eng, cdb: cdb, world: world, stdout: &out, stderr: &errOut}
	code = c.run(args)

	return code, out.String(), errOut.String()
}

func setupWorldInstall(t *testing.T) (engine.Info, *fakeCDB, *contentdb.Client, string) {
	t.Helper()
	t.Setenv("LUMA_CACHE_DIR", t.TempDir())

	root := t.TempDir()
	worldDir := filepath.Join(root, "worlds", "survival")
	writeTestFile(t, filepath.Join(worldDir, "world.mt"), "world_name = Survival\ngameid = mtg\n")
	writeTestFile(t, filepath.Join(root, "games", "mtg", "mods", "default", "init.lua"), "")

	eng := engine.Info{
		ModsDir:     filepath.Join(root, "mods"),
		GamesDir:    filepath.Join(root, "games"),
		TexturesDir: filepath.Join(root, "textures"),
		WorldsDirs:  []string{filepath.Join(root, "worlds")},
		Version:     "5.17.0",
	}

	f := &fakeCDB{
		packagesJSON: `[
			{"author": "jane", "name": "thing", "title": "Thing", "type": "mod", "release": 7},
			{"author": "amy", "name": "lib", "title": "Lib", "type": "mod", "release": 9},
			{"author": "bob", "name": "default", "title": "Default Override", "type": "mod", "release": 2},
			{"author": "jane", "name": "quest", "title": "Quest", "type": "game", "release": 3},
			{"author": "jane", "name": "pixels", "title": "Pixels", "type": "txp", "release": 4}
		]`,
		depsJSON: map[string]string{
			"jane/thing": `{"jane/thing": [{"name": "lib", "is_optional": false, "packages": ["amy/lib"]}]}`,
		},
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)

	return eng, f, contentdb.New(srv.URL), worldDir
}

func TestWorldInstallCreatesWorldmodsAndWritesConf(t *testing.T) {
	eng, f, cdb, worldDir := setupWorldInstall(t)

	code, stdout, stderr := runWorldWithCDB(t, eng, cdb, WorldFlag{Value: "Survival", Explicit: true}, "install", "-y", "thing")
	if code != exitOK {
		t.Fatalf("code = %d, stderr = %q", code, stderr)
	}
	if got := f.downloaded(); got != "lib,thing" {
		t.Errorf("downloads = %q, want lib,thing", got)
	}
	if !strings.Contains(stdout, "jane/thing: installed 7") || !strings.Contains(stdout, "amy/lib: installed 9") {
		t.Errorf("stdout = %q", stdout)
	}

	wm := filepath.Join(worldDir, "worldmods")
	conf := readConf(t, filepath.Join(wm, "thing", "mod.conf"))
	if conf["author"] != "jane" || conf["release"] != "7" || conf["name"] != "thing" {
		t.Errorf("thing mod.conf = %v", conf)
	}
	if _, err := os.Stat(filepath.Join(wm, "lib", "mod.conf")); err != nil {
		t.Errorf("lib not in worldmods: %v", err)
	}
	if _, err := os.Stat(filepath.Join(eng.ModsDir, "thing")); !os.IsNotExist(err) {
		t.Errorf("thing should not be in global mods/")
	}
}

func TestWorldInstallEnvIgnoredWithoutExplicitFlag(t *testing.T) {
	eng, _, cdb, worldDir := setupWorldInstall(t)

	code, _, stderr := runWorldWithCDB(t, eng, cdb, WorldFlag{Value: "Survival", Explicit: false}, "install", "-y", "thing")
	if code != exitOK {
		t.Fatalf("code = %d, stderr = %q", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(eng.ModsDir, "thing", "mod.conf")); err != nil {
		t.Errorf("expected install into global mods/: %v", err)
	}
	if _, err := os.Stat(filepath.Join(worldDir, "worldmods")); !os.IsNotExist(err) {
		t.Errorf("worldmods should not be created when only LUMA_LUANTI_WORLD is set")
	}
}

func TestWorldInstallRejectsNonModsAndUnknownWorld(t *testing.T) {
	eng, f, cdb, _ := setupWorldInstall(t)

	// ContentDB game and txp rejected before any download
	code, _, stderr := runWorldWithCDB(t, eng, cdb, WorldFlag{Value: "Survival", Explicit: true}, "install", "-y", "thing", "quest", "pixels")
	if code != exitError {
		t.Fatalf("code = %d, want exitError", code)
	}
	if !strings.Contains(stderr, "only mods can be installed into a world") {
		t.Errorf("stderr = %q", stderr)
	}
	if got := f.downloaded(); got != "" {
		t.Errorf("downloads = %q, want none", got)
	}

	// Local game rejected
	localGame := filepath.Join(t.TempDir(), "mygame")
	writeTestFile(t, filepath.Join(localGame, "game.conf"), "title = My Game\n")
	code, _, stderr = runWorldWithCDB(t, eng, cdb, WorldFlag{Value: "Survival", Explicit: true}, "install", "-l", localGame)
	if code != exitError || !strings.Contains(stderr, "only mods can be installed into a world") {
		t.Errorf("local game: code = %d, stderr = %q", code, stderr)
	}

	// Unknown world
	code, _, stderr = runWorldWithCDB(t, eng, cdb, WorldFlag{Value: "nope", Explicit: true}, "install", "-y", "thing")
	if code != exitError || !strings.Contains(stderr, `no world named "nope"`) {
		t.Errorf("unknown world: code = %d, stderr = %q", code, stderr)
	}
}

func TestWorldInstallDepResolutionSet(t *testing.T) {
	t.Run("game mod satisfies dep", func(t *testing.T) {
		eng, f, cdb, worldDir := setupWorldInstall(t)
		writeTestFile(t, filepath.Join(eng.GamesDir, "mtg", "mods", "lib", "init.lua"), "")

		code, _, stderr := runWorldWithCDB(t, eng, cdb, WorldFlag{Value: worldDir, Explicit: true}, "install", "-y", "thing")
		if code != exitOK {
			t.Fatalf("code = %d, stderr = %q", code, stderr)
		}
		if got := f.downloaded(); got != "thing" {
			t.Errorf("downloads = %q, want only thing", got)
		}
	})

	t.Run("worldmods mod satisfies dep", func(t *testing.T) {
		eng, f, cdb, worldDir := setupWorldInstall(t)
		writeTestFile(t, filepath.Join(worldDir, "worldmods", "lib", "init.lua"), "")

		code, _, stderr := runWorldWithCDB(t, eng, cdb, WorldFlag{Value: worldDir, Explicit: true}, "install", "-y", "thing")
		if code != exitOK {
			t.Fatalf("code = %d, stderr = %q", code, stderr)
		}
		if got := f.downloaded(); got != "thing" {
			t.Errorf("downloads = %q, want only thing", got)
		}
	})

	t.Run("enabled mods/ mod satisfies dep", func(t *testing.T) {
		eng, f, cdb, worldDir := setupWorldInstall(t)
		writeTestFile(t, filepath.Join(eng.ModsDir, "lib", "init.lua"), "")
		writeTestFile(t, filepath.Join(worldDir, "world.mt"), "world_name = Survival\ngameid = mtg\nload_mod_lib = true\n")

		code, _, stderr := runWorldWithCDB(t, eng, cdb, WorldFlag{Value: worldDir, Explicit: true}, "install", "-y", "thing")
		if code != exitOK {
			t.Fatalf("code = %d, stderr = %q", code, stderr)
		}
		if got := f.downloaded(); got != "thing" {
			t.Errorf("downloads = %q, want only thing", got)
		}
	})

	t.Run("disabled mods/ mod is installed into worldmods and noted in plan", func(t *testing.T) {
		eng, f, cdb, worldDir := setupWorldInstall(t)
		writeTestFile(t, filepath.Join(eng.ModsDir, "lib", "init.lua"), "")

		code, stdout, stderr := runWorldWithCDB(t, eng, cdb, WorldFlag{Value: worldDir, Explicit: true}, "install", "-n", "thing")
		if code != exitOK {
			t.Fatalf("dry-run code = %d, stderr = %q", code, stderr)
		}
		if !strings.Contains(stdout, "also in mods/, not enabled in this world") {
			t.Errorf("dry-run stdout missing note:\n%s", stdout)
		}

		code, _, stderr = runWorldWithCDB(t, eng, cdb, WorldFlag{Value: worldDir, Explicit: true}, "install", "-y", "thing")
		if code != exitOK {
			t.Fatalf("install code = %d, stderr = %q", code, stderr)
		}
		if got := f.downloaded(); got != "lib,thing" {
			t.Errorf("downloads = %q, want lib,thing", got)
		}
	})

	t.Run("embedded game ignores mods/", func(t *testing.T) {
		eng, f, cdb, worldDir := setupWorldInstall(t)
		writeTestFile(t, filepath.Join(worldDir, "game", "game.conf"), "title = Embedded\n")
		writeTestFile(t, filepath.Join(worldDir, "world.mt"), "world_name = Survival\ngameid = mtg\nload_mod_lib = true\n")
		writeTestFile(t, filepath.Join(eng.ModsDir, "lib", "init.lua"), "")

		code, _, stderr := runWorldWithCDB(t, eng, cdb, WorldFlag{Value: worldDir, Explicit: true}, "install", "-y", "thing")
		if code != exitOK {
			t.Fatalf("code = %d, stderr = %q", code, stderr)
		}
		if got := f.downloaded(); got != "lib,thing" {
			t.Errorf("downloads = %q, want lib,thing", got)
		}
	})

	t.Run("missing game warns", func(t *testing.T) {
		eng, _, cdb, worldDir := setupWorldInstall(t)
		writeTestFile(t, filepath.Join(worldDir, "world.mt"), "world_name = Survival\ngameid = missing_game\n")

		code, _, stderr := runWorldWithCDB(t, eng, cdb, WorldFlag{Value: worldDir, Explicit: true}, "install", "-n", "thing")
		if code != exitOK {
			t.Fatalf("code = %d, stderr = %q", code, stderr)
		}
		if !strings.Contains(stderr, "game missing_game is not installed") {
			t.Errorf("stderr = %q", stderr)
		}
	})
}

func TestWorldInstallConflictsAndForce(t *testing.T) {
	t.Run("game mod clash refused then allowed with -f without warning", func(t *testing.T) {
		eng, _, cdb, worldDir := setupWorldInstall(t)

		code, _, stderr := runWorldWithCDB(t, eng, cdb, WorldFlag{Value: worldDir, Explicit: true}, "install", "bob/default")
		if code != exitError || !strings.Contains(stderr, "from its game") {
			t.Fatalf("code = %d, stderr = %q", code, stderr)
		}

		code, _, stderr = runWorldWithCDB(t, eng, cdb, WorldFlag{Value: worldDir, Explicit: true}, "install", "-f", "bob/default")
		if code != exitOK {
			t.Fatalf("with -f: code = %d, stderr = %q", code, stderr)
		}
		if strings.Contains(stderr, "warning:") {
			t.Errorf("unexpected warning for game override: %q", stderr)
		}
	})

	t.Run("enabled mods/ clash refused then allowed with --force and warns", func(t *testing.T) {
		eng, _, cdb, worldDir := setupWorldInstall(t)
		writeTestFile(t, filepath.Join(eng.ModsDir, "lib", "init.lua"), "")
		writeTestFile(t, filepath.Join(worldDir, "world.mt"), "world_name = Survival\ngameid = mtg\nload_mod_lib = true\n")

		code, _, stderr := runWorldWithCDB(t, eng, cdb, WorldFlag{Value: worldDir, Explicit: true}, "install", "amy/lib")
		if code != exitError || !strings.Contains(stderr, "from mods/") {
			t.Fatalf("code = %d, stderr = %q", code, stderr)
		}

		code, _, stderr = runWorldWithCDB(t, eng, cdb, WorldFlag{Value: worldDir, Explicit: true}, "install", "--force", "amy/lib")
		if code != exitOK {
			t.Fatalf("with --force: code = %d, stderr = %q", code, stderr)
		}
		if !strings.Contains(stderr, "warning:") || !strings.Contains(stderr, "overrides worldmods") {
			t.Errorf("expected mods/ override warning, got stderr = %q", stderr)
		}
	})

	t.Run("local modpack member clash refused", func(t *testing.T) {
		eng, _, cdb, worldDir := setupWorldInstall(t)
		pack := filepath.Join(t.TempDir(), "mypack")
		writeTestFile(t, filepath.Join(pack, "modpack.conf"), "name = mypack\n")
		writeTestFile(t, filepath.Join(pack, "default", "init.lua"), "")

		code, _, stderr := runWorldWithCDB(t, eng, cdb, WorldFlag{Value: worldDir, Explicit: true}, "install", "-l", pack)
		if code != exitError || !strings.Contains(stderr, `"default"`) || !strings.Contains(stderr, "from its game") {
			t.Fatalf("code = %d, stderr = %q", code, stderr)
		}
	})

	t.Run("force never overwrites existing worldmods folder", func(t *testing.T) {
		eng, _, cdb, worldDir := setupWorldInstall(t)
		writeTestFile(t, filepath.Join(worldDir, "worldmods", "lib", "init.lua"), "")

		code, _, stderr := runWorldWithCDB(t, eng, cdb, WorldFlag{Value: worldDir, Explicit: true}, "install", "--force", "amy/lib")
		if code != exitError || !strings.Contains(stderr, "already installed") {
			t.Fatalf("code = %d, stderr = %q", code, stderr)
		}
	})
}

func TestWorldUsageErrors(t *testing.T) {
	eng, _, cdb, worldDir := setupWorldInstall(t)
	explicit := WorldFlag{Value: worldDir, Explicit: true}
	fromEnv := WorldFlag{Value: worldDir, Explicit: false}

	usageCases := []struct {
		name  string
		world WorldFlag
		args  []string
		want  string
	}{
		{"install --game with -w", explicit, []string{"install", "--game", "mtg", "thing"}, "--game can't be used with -w"},
		{"install --force without -w", WorldFlag{}, []string{"install", "--force", "thing"}, "--force can only be used with -w"},
		{"mods update --game with -w", explicit, []string{"mods", "update", "--game", "mtg"}, "--game can't be used with -w"},
		{"mods list-deps --game with -w", explicit, []string{"mods", "list-deps", "--game", "mtg", "thing"}, "--game can't be used with -w"},
		{"mods install-deps --game with -w", explicit, []string{"mods", "install-deps", "--game", "mtg", "thing"}, "--game can't be used with -w"},
		{"games list with -w", explicit, []string{"games", "list"}, "-w can't be used here"},
		{"texturepacks list with -w", explicit, []string{"texturepacks", "list"}, "-w can't be used here"},
	}
	for _, tc := range usageCases {
		t.Run(tc.name, func(t *testing.T) {
			code, _, stderr := runWorldWithCDB(t, eng, cdb, tc.world, tc.args...)
			if code != exitUsage || !strings.Contains(stderr, tc.want) {
				t.Errorf("code = %d, stderr = %q, want exitUsage containing %q", code, stderr, tc.want)
			}
		})
	}

	// LUMA_LUANTI_WORLD alone must not break games/texturepacks
	code, _, stderr := runWorldWithCDB(t, eng, cdb, fromEnv, "games", "list")
	if code != exitOK {
		t.Errorf("games list with env world: code = %d, stderr = %q", code, stderr)
	}
}

func TestWorldModsVerbs(t *testing.T) {
	eng, f, cdb, worldDir := setupWorldInstall(t)
	wf := WorldFlag{Value: "Survival", Explicit: true}

	// World with no worldmods/ yet: list and outdated succeed cleanly
	code, stdout, stderr := runWorldWithCDB(t, eng, cdb, wf, "mods", "list", "--names")
	if code != exitOK || stdout != "" {
		t.Fatalf("empty worldmods list: code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}

	// Put an outdated mod in worldmods/ and another mod in global mods/
	writeTestFile(t, filepath.Join(worldDir, "worldmods", "thing", "init.lua"), "")
	writeTestFile(t, filepath.Join(worldDir, "worldmods", "thing", "mod.conf"), "name = thing\nauthor = jane\nrelease = 5\n")
	writeTestFile(t, filepath.Join(eng.ModsDir, "globalmod", "init.lua"), "")

	f.updatesJSON = `{"jane/thing": 7}`

	code, stdout, stderr = runWorldWithCDB(t, eng, cdb, wf, "mods", "list", "--names")
	if code != exitOK || strings.TrimSpace(stdout) != "thing" {
		t.Fatalf("mods list: code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}

	code, stdout, stderr = runWorldWithCDB(t, eng, cdb, wf, "mods", "outdated", "--names")
	if code != exitOK || strings.TrimSpace(stdout) != "thing" {
		t.Fatalf("mods outdated: code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}

	code, stdout, stderr = runWorldWithCDB(t, eng, cdb, wf, "mods", "list-deps", "thing")
	if code != exitOK || !strings.Contains(stdout, "lib") || !strings.Contains(stdout, "available") {
		t.Fatalf("mods list-deps: code = %d, stdout = %q, stderr = %q", code, stdout, stderr)
	}

	// mods update installs new dep into worldmods/ and updates thing in place
	code, stdout, stderr = runWorldWithCDB(t, eng, cdb, wf, "mods", "update", "-y")
	if code != exitOK {
		t.Fatalf("mods update: code = %d, stderr = %q", code, stderr)
	}
	if !strings.Contains(stdout, "thing: updated 5 -> 7") || !strings.Contains(stdout, "amy/lib: installed 9") {
		t.Errorf("mods update stdout = %q", stdout)
	}
	if _, err := os.Stat(filepath.Join(worldDir, "worldmods", "lib", "mod.conf")); err != nil {
		t.Errorf("new dep lib not installed in worldmods: %v", err)
	}
	if _, err := os.Stat(filepath.Join(eng.ModsDir, "lib")); !os.IsNotExist(err) {
		t.Errorf("new dep lib should not be in global mods/")
	}
}
