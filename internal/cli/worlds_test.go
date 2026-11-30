package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/luanti-org/luma/internal/engine"
)

func writeTestFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

// worldsInstall builds a user path with two worlds, an env worlds dir and a game.
func worldsInstall(t *testing.T) (engine.Info, string) {
	t.Helper()
	root := t.TempDir()
	user := filepath.Join(root, "user")
	env := filepath.Join(root, "env")

	writeTestFile(t, filepath.Join(user, "worlds", "alpha", "world.mt"),
		"world_name = Alpha\ngameid = mtg\nbackend = sqlite3\nload_mod_extra = true\nload_mod_off = false\nload_mod_gone = true\n")
	writeTestFile(t, filepath.Join(user, "worlds", "alpha", "worldmods", "patched", "init.lua"), "")
	writeTestFile(t, filepath.Join(user, "worlds", "beta", "world.mt"), "gameid = other\n")
	writeTestFile(t, filepath.Join(env, "gamma", "world.mt"), "gameid = mtg\n")
	writeTestFile(t, filepath.Join(user, "games", "mtg", "mods", "default", "init.lua"), "")
	writeTestFile(t, filepath.Join(user, "games", "mtg", "mods", "patched", "init.lua"), "")
	writeTestFile(t, filepath.Join(user, "mods", "extra", "init.lua"), "")
	writeTestFile(t, filepath.Join(user, "mods", "off", "init.lua"), "")

	eng := engine.Info{
		ModsDir:    filepath.Join(user, "mods"),
		GamesDir:   filepath.Join(user, "games"),
		WorldsDirs: []string{env, filepath.Join(user, "worlds")},
	}

	return eng, root
}

func runWorld(t *testing.T, eng engine.Info, world WorldFlag, args ...string) (code int, stdout, stderr string) {
	t.Helper()

	var out, errOut bytes.Buffer
	c := &ctx{eng: eng, world: world, stdout: &out, stderr: &errOut}
	code = c.run(args)

	return code, out.String(), errOut.String()
}

func TestWorldsListNames(t *testing.T) {
	eng, root := worldsInstall(t)
	want := "gamma\nAlpha\nbeta\n"

	for _, world := range []WorldFlag{{}, {Value: "Alpha"}, {Value: "Alpha", Explicit: true}, {Value: filepath.Join(root, "elsewhere"), Explicit: true}} {
		code, out, errOut := runWorld(t, eng, world, "worlds", "list", "--names")
		if code != exitOK || out != want {
			t.Errorf("world %+v: code %d, out %q, want %q (stderr %q)", world, code, out, want, errOut)
		}
	}
}

func TestWorldsList(t *testing.T) {
	eng, root := worldsInstall(t)

	code, out, _ := runWorld(t, eng, WorldFlag{Value: "Alpha"}, "worlds", "list")
	if code != exitOK || strings.Contains(out, "*") {
		t.Errorf("env world: code %d, out %q, want no mark", code, out)
	}
	for _, want := range []string{"gamma", "env", "Alpha", "alpha", "worlds", "beta"} {
		if !strings.Contains(out, want) {
			t.Errorf("out missing %q:\n%s", want, out)
		}
	}

	code, out, _ = runWorld(t, eng, WorldFlag{Value: "Alpha", Explicit: true}, "worlds", "list")
	if code != exitOK || !strings.Contains(out, "* Alpha") || strings.Count(out, "*") != 1 {
		t.Errorf("explicit world: code %d, out:\n%s", code, out)
	}

	outside := filepath.Join(root, "srv", "w")
	writeTestFile(t, filepath.Join(outside, "world.mt"), "gameid = mtg\n")
	code, out, _ = runWorld(t, eng, WorldFlag{Value: outside, Explicit: true}, "worlds", "list")
	if code != exitOK || !strings.Contains(out, "* w ") || !strings.Contains(out, " -w ") {
		t.Errorf("outside world: code %d, out:\n%s", code, out)
	}

	code, _, errOut := runWorld(t, eng, WorldFlag{Value: "nope", Explicit: true}, "worlds", "list")
	if code != exitError || !strings.Contains(errOut, `no world named "nope"`) {
		t.Errorf("unknown world: code %d, stderr %q", code, errOut)
	}
}

func TestWorldsListMapDir(t *testing.T) {
	eng, root := worldsInstall(t)

	// inside a scanned dir: not listed twice
	eng.MapDir = filepath.Join(root, "user", "worlds", "alpha")
	_, out, _ := runWorld(t, eng, WorldFlag{}, "worlds", "list", "--names")
	if strings.Count(out, "Alpha") != 1 {
		t.Errorf("map-dir in worlds/ listed twice:\n%s", out)
	}

	eng.MapDir = filepath.Join(root, "srv", "server")
	writeTestFile(t, filepath.Join(eng.MapDir, "world.mt"), "gameid = mtg\n")
	_, out, _ = runWorld(t, eng, WorldFlag{}, "worlds", "list")
	if !strings.Contains(out, "map-dir") {
		t.Errorf("map-dir world not listed:\n%s", out)
	}

	eng.MapDir = filepath.Join(root, "missing")
	code, out, errOut := runWorld(t, eng, WorldFlag{}, "worlds", "list", "--names")
	if code != exitOK || !strings.Contains(errOut, "warning: map-dir") || !strings.Contains(out, "Alpha") {
		t.Errorf("missing map-dir: code %d, out %q, stderr %q", code, out, errOut)
	}
}

func TestWorldsShow(t *testing.T) {
	eng, root := worldsInstall(t)

	code, out, errOut := runWorld(t, eng, WorldFlag{}, "worlds", "show", "Alpha")
	if code != exitOK {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	for _, want := range []string{
		"Game:     mtg\n", "Backend:  sqlite3",
		"Worldmods (1):\n  patched  overrides game mod\n",
		"Game mods (1):\n  default\n",
		"Enabled mods from mods/ (1):\n  extra",
		"  gone  load_mod_gone = true",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("out missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "  off") {
		t.Errorf("disabled mod shown:\n%s", out)
	}

	// positional name beats -w, -w beats the env value
	_, out, _ = runWorld(t, eng, WorldFlag{Value: "beta", Explicit: true}, "worlds", "show", "Alpha")
	if !strings.Contains(out, "Name:     Alpha") {
		t.Errorf("positional name not used:\n%s", out)
	}
	_, out, _ = runWorld(t, eng, WorldFlag{Value: "beta"}, "worlds", "show")
	if !strings.Contains(out, "Game:     other (not installed)") || !strings.Contains(out, "game not installed") {
		t.Errorf("env world:\n%s", out)
	}

	// a path to world.mt works too
	_, out, _ = runWorld(t, eng, WorldFlag{}, "worlds", "show", filepath.Join(root, "user", "worlds", "alpha", "world.mt"))
	if !strings.Contains(out, "Name:     Alpha") {
		t.Errorf("world.mt path:\n%s", out)
	}

	code, _, errOut = runWorld(t, eng, WorldFlag{}, "worlds", "show")
	if code != exitUsage || !strings.Contains(errOut, "name a world") {
		t.Errorf("no world: code %d, stderr %q", code, errOut)
	}

	code, _, errOut = runWorld(t, eng, WorldFlag{Value: "nope"}, "worlds", "show")
	if code != exitError || !strings.Contains(errOut, engine.WorldEnv+" nope") {
		t.Errorf("bad env world: code %d, stderr %q", code, errOut)
	}
}

func TestWorldsShowEmbeddedGame(t *testing.T) {
	eng, root := worldsInstall(t)
	dir := filepath.Join(root, "user", "worlds", "alpha")
	writeTestFile(t, filepath.Join(dir, "game", "mods", "inner", "init.lua"), "")

	_, out, _ := runWorld(t, eng, WorldFlag{}, "worlds", "show", "Alpha")
	for _, want := range []string{"mtg (embedded game)", "Game mods (1):\n  inner", "not loaded, the world has an embedded game", "  extra  load_mod_extra"} {
		if !strings.Contains(out, want) {
			t.Errorf("out missing %q:\n%s", want, out)
		}
	}
}

func TestWorldsShowPathNoGameID(t *testing.T) {
	eng, root := worldsInstall(t)
	eng.MapDir = filepath.Join(root, "nomap")
	dir := filepath.Join(root, "loose")
	writeTestFile(t, filepath.Join(dir, "world.mt"), "world_name = Loose\n")

	code, out, errOut := runWorld(t, eng, WorldFlag{}, "worlds", "show", dir)
	if code != exitOK || !strings.Contains(out, "Game:     no gameid (not installed)\n") {
		t.Errorf("code %d, out:\n%s", code, out)
	}
	// a path needs no world list, so no map-dir warning
	if errOut != "" {
		t.Errorf("stderr %q, want empty", errOut)
	}
}
