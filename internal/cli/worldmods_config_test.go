package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorldsModsList(t *testing.T) {
	eng, root := worldsInstall(t)
	writeTestFile(t, filepath.Join(root, "user", "mods", "pack", "modpack.conf"), "name = pack\n")
	writeTestFile(t, filepath.Join(root, "user", "mods", "pack", "p1", "init.lua"), "")
	writeTestFile(t, filepath.Join(root, "user", "mods", "pack", "p2", "init.lua"), "")

	code, out, errOut := runWorld(t, eng, WorldFlag{}, "worlds", "mods", "Alpha")
	if code != exitOK {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	for _, want := range []string{"extra", "enabled", "off", "disabled", "pack [P]", "disabled (0/2)", "gone", "enabled (missing)"} {
		if !strings.Contains(out, want) {
			t.Errorf("list output missing %q:\n%s", want, out)
		}
	}

	// LUMA_LUANTI_WORLD works for read-only listing
	code, out2, errOut := runWorld(t, eng, WorldFlag{Value: "Alpha"}, "worlds", "mods")
	if code != exitOK || out2 != out {
		t.Errorf("env world list: code %d, stderr %q", code, errOut)
	}
}

func TestWorldsModsEnableDisable(t *testing.T) {
	eng, root := worldsInstall(t)
	writeTestFile(t, filepath.Join(root, "user", "mods", "dep_lib", "init.lua"), "")
	writeTestFile(t, filepath.Join(root, "user", "mods", "app", "init.lua"), "")
	writeTestFile(t, filepath.Join(root, "user", "mods", "app", "mod.conf"), "name = app\ndepends = dep_lib\n")

	mtPath := filepath.Join(root, "user", "worlds", "alpha", "world.mt")

	// Dry run leaves world.mt untouched
	orig, err := os.ReadFile(mtPath)
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runWorld(t, eng, WorldFlag{}, "worlds", "mods", "Alpha", "-e", "app", "-n")
	if code != exitOK {
		t.Fatalf("dry-run code %d, stderr %q", code, errOut)
	}
	if !strings.Contains(out, "Would enable: app") || !strings.Contains(out, "Would auto-enable (dependencies): dep_lib") {
		t.Errorf("unexpected dry-run output:\n%s", out)
	}
	afterDry, _ := os.ReadFile(mtPath)
	if string(afterDry) != string(orig) {
		t.Errorf("dry-run modified world.mt")
	}

	// Real enable (with auto-dep) + disable (including missing mod 'gone')
	code, out, errOut = runWorld(t, eng, WorldFlag{}, "worlds", "mods", "Alpha", "-e", "app", "-d", "extra,gone")
	if code != exitOK {
		t.Fatalf("apply code %d, stderr %q", code, errOut)
	}
	if !strings.Contains(out, "Enabled: app") || !strings.Contains(out, "Auto-enabled (dependencies): dep_lib") || !strings.Contains(out, "Disabled: extra, gone") {
		t.Errorf("unexpected output:\n%s", out)
	}

	data, _ := os.ReadFile(mtPath)
	mt := string(data)
	for _, want := range []string{"load_mod_app = true", "load_mod_dep_lib = true", "load_mod_extra = false", "load_mod_gone = false"} {
		if !strings.Contains(mt, want) {
			t.Errorf("world.mt missing %q:\n%s", want, mt)
		}
	}

	// Disabling dep_lib while app is enabled warns on stderr and still disables
	code, out, errOut = runWorld(t, eng, WorldFlag{Value: "Alpha", Explicit: true}, "worlds", "mods", "-d", "dep_lib")
	if code != exitOK {
		t.Fatalf("disable dep_lib code %d, stderr %q", code, errOut)
	}
	if !strings.Contains(out, "Disabled: dep_lib") {
		t.Errorf("expected Disabled: dep_lib, got:\n%s", out)
	}
	if !strings.Contains(errOut, "required by enabled mod(s): app") {
		t.Errorf("expected dependent warning on stderr, got:\n%s", errOut)
	}
}

func TestWorldsModsGuardsAndUsage(t *testing.T) {
	eng, root := worldsInstall(t)

	// LUMA_LUANTI_WORLD (non-explicit) is rejected for -e/-d
	code, _, errOut := runWorld(t, eng, WorldFlag{Value: "Alpha"}, "worlds", "mods", "-e", "off")
	if code != exitUsage || !strings.Contains(errOut, "ignored when editing world.mt") {
		t.Errorf("env write: code %d, stderr %q", code, errOut)
	}

	// --dry-run without -e/-d is a usage error
	code, _, errOut = runWorld(t, eng, WorldFlag{}, "worlds", "mods", "Alpha", "-n")
	if code != exitUsage {
		t.Errorf("dry-run without flags: code %d, stderr %q", code, errOut)
	}

	// Unknown mod errors and does not touch world.mt
	mtPath := filepath.Join(root, "user", "worlds", "alpha", "world.mt")
	before, _ := os.ReadFile(mtPath)
	code, _, errOut = runWorld(t, eng, WorldFlag{}, "worlds", "mods", "Alpha", "-e", "off,nonexistent")
	if code != exitError || !strings.Contains(errOut, "not installed") {
		t.Errorf("unknown mod: code %d, stderr %q", code, errOut)
	}
	after, _ := os.ReadFile(mtPath)
	if string(after) != string(before) {
		t.Errorf("failed run modified world.mt")
	}

	// Embedded game world
	emb := filepath.Join(root, "user", "worlds", "emb")
	writeTestFile(t, filepath.Join(emb, "world.mt"), "world_name = Emb\ngameid = mtg\n")
	writeTestFile(t, filepath.Join(emb, "game", "game.conf"), "title = Embedded\n")
	code, out, _ := runWorld(t, eng, WorldFlag{}, "worlds", "mods", "Emb")
	if code != exitOK || !strings.Contains(out, "embedded game") {
		t.Errorf("embedded list: code %d, out %q", code, out)
	}
	code, _, errOut = runWorld(t, eng, WorldFlag{}, "worlds", "mods", "Emb", "-e", "off")
	if code != exitError || !strings.Contains(errOut, "embedded game") {
		t.Errorf("embedded enable: code %d, stderr %q", code, errOut)
	}
}
