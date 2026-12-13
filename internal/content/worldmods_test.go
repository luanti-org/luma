package content

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func makeTestWorldInfo(t *testing.T, worldMT string, gameMods, worldMods, globalMods []Mod) (WorldInfo, []Mod) {
	t.Helper()
	dir := t.TempDir()
	if worldMT != "" {
		if err := os.WriteFile(filepath.Join(dir, "world.mt"), []byte(worldMT), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w := readWorld(dir)
	info := WorldInfo{
		World:         w,
		GameInstalled: true,
		Loaded:        w.LoadedMods(gameMods, worldMods, globalMods, filepath.Join(dir, "mods")),
	}
	return info, globalMods
}

func TestBuildWorldModConfig(t *testing.T) {
	gameMods := []Mod{{Name: "default", HasInit: true}}
	globalMods := []Mod{
		{Name: "areas", HasInit: true, Depends: []string{"default"}},
		{Name: "default", HasInit: true},
		{Name: "empty_dir", HasInit: false},
		{
			Name:      "mesecons",
			IsModpack: true,
			ModpackMods: []Mod{
				{Name: "mesecons_wires", HasInit: true},
				{Name: "mesecons_mvps", HasInit: true, Depends: []string{"mesecons_wires"}},
			},
		},
	}

	info, mods := makeTestWorldInfo(t,
		"world_name = test\ngameid = minetest\nload_mod_areas = true\nload_mod_mesecons_wires = true\nload_mod_orphan = true\n",
		gameMods, nil, globalMods,
	)

	cfg := BuildWorldModConfig(info, mods, "")
	if len(cfg.Items) != 3 {
		t.Fatalf("got %d items, want 3 (areas, default, mesecons)", len(cfg.Items))
	}
	if cfg.Items[0].Name != "areas" || !cfg.Items[0].Enabled {
		t.Errorf("areas item = %+v, want enabled", cfg.Items[0])
	}
	if cfg.Items[1].Name != "default" || cfg.Items[1].Enabled || cfg.Items[1].Overrides != SourceGame {
		t.Errorf("default item = %+v, want disabled with SourceGame override", cfg.Items[1])
	}
	mp := cfg.Items[2]
	if mp.Name != "mesecons" || !mp.IsModpack || len(mp.Members) != 2 {
		t.Fatalf("mesecons item = %+v", mp)
	}
	if mp.Members[0].Name != "mesecons_mvps" || mp.Members[0].Enabled {
		t.Errorf("member 0 = %+v, want mesecons_mvps disabled", mp.Members[0])
	}
	if mp.Members[1].Name != "mesecons_wires" || !mp.Members[1].Enabled {
		t.Errorf("member 1 = %+v, want mesecons_wires enabled", mp.Members[1])
	}
	if !slices.Equal(cfg.Missing, []string{"orphan"}) {
		t.Errorf("missing = %v, want [orphan]", cfg.Missing)
	}
}

func TestPlanWorldModChangesEnableWithDeps(t *testing.T) {
	gameMods := []Mod{{Name: "default", HasInit: true}}
	globalMods := []Mod{
		{Name: "app", HasInit: true, Depends: []string{"lib_a", "default", "not_installed"}},
		{Name: "lib_a", HasInit: true, Depends: []string{"lib_b"}},
		{Name: "lib_b", HasInit: true},
	}

	info, mods := makeTestWorldInfo(t, "world_name = test\ngameid = minetest\n", gameMods, nil, globalMods)

	plan := PlanWorldModChanges(info, mods, []string{"app"}, nil, true)
	if len(plan.Errors) != 0 {
		t.Fatalf("unexpected errors: %v", plan.Errors)
	}
	if !slices.Equal(plan.Enabled, []string{"app"}) {
		t.Errorf("enabled = %v, want [app]", plan.Enabled)
	}
	if !slices.Equal(plan.AutoEnabled, []string{"lib_a", "lib_b"}) {
		t.Errorf("autoEnabled = %v, want [lib_a lib_b]", plan.AutoEnabled)
	}
	if !slices.Equal(plan.MissingDeps, []string{"not_installed"}) {
		t.Errorf("missingDeps = %v, want [not_installed]", plan.MissingDeps)
	}
	if !plan.Changes["app"] || !plan.Changes["lib_a"] || !plan.Changes["lib_b"] || len(plan.Changes) != 3 {
		t.Errorf("changes = %v", plan.Changes)
	}

	// withDeps = false skips lib_a / lib_b
	planNoDeps := PlanWorldModChanges(info, mods, []string{"app"}, nil, false)
	if len(planNoDeps.AutoEnabled) != 0 || len(planNoDeps.MissingDeps) != 0 || len(planNoDeps.Changes) != 1 {
		t.Errorf("no-deps plan = %+v", planNoDeps)
	}
}

func TestPlanWorldModChangesModpackAndDisable(t *testing.T) {
	gameMods := []Mod{{Name: "default", HasInit: true}}
	worldMods := []Mod{{Name: "wm_only", HasInit: true}}
	globalMods := []Mod{
		{Name: "lib", HasInit: true},
		{Name: "consumer", HasInit: true, Depends: []string{"lib"}},
		{Name: "default", HasInit: true},
		{
			Name:      "pack",
			IsModpack: true,
			ModpackMods: []Mod{
				{Name: "pack_a", HasInit: true},
				{Name: "pack_b", HasInit: true},
			},
		},
	}

	info, mods := makeTestWorldInfo(t,
		"world_name = test\ngameid = minetest\nload_mod_lib = true\nload_mod_consumer = true\nload_mod_orphan = true\n",
		gameMods, worldMods, globalMods,
	)

	// Enable modpack + override game mod, disable lib (with dependent consumer) + orphan
	plan := PlanWorldModChanges(info, mods, []string{"pack", "default"}, []string{"lib", "orphan"}, true)
	if len(plan.Errors) != 0 {
		t.Fatalf("unexpected errors: %v", plan.Errors)
	}
	if !slices.Equal(plan.Enabled, []string{"default", "pack_a", "pack_b"}) {
		t.Errorf("enabled = %v", plan.Enabled)
	}
	if !slices.Equal(plan.Disabled, []string{"lib", "orphan"}) {
		t.Errorf("disabled = %v", plan.Disabled)
	}
	if len(plan.DepWarnings) != 1 || !strings.Contains(plan.DepWarnings[0], "consumer") {
		t.Errorf("depWarnings = %v, want warning about consumer", plan.DepWarnings)
	}
	if len(plan.OverrideNotes) != 1 || !strings.Contains(plan.OverrideNotes[0], "default overrides game") {
		t.Errorf("overrideNotes = %v", plan.OverrideNotes)
	}

	// Disabling worldmods-only or game-only mod is an error
	errPlan := PlanWorldModChanges(info, mods, nil, []string{"wm_only"}, true)
	if len(errPlan.Errors) != 1 || !strings.Contains(errPlan.Errors[0], "worldmods") {
		t.Errorf("wm_only disable errors = %v", errPlan.Errors)
	}
}

func TestPlanWorldModChangesErrorsAndIdempotency(t *testing.T) {
	globalMods := []Mod{{Name: "areas", HasInit: true}}
	info, mods := makeTestWorldInfo(t, "world_name = test\ngameid = minetest\nload_mod_areas = true\n", nil, nil, globalMods)

	// Already enabled
	p := PlanWorldModChanges(info, mods, []string{"areas"}, nil, true)
	if len(p.Errors) != 0 || len(p.Changes) != 0 || !slices.Equal(p.AlreadyOn, []string{"areas"}) {
		t.Errorf("already on plan = %+v", p)
	}

	// Conflict: enable and disable same mod
	p = PlanWorldModChanges(info, mods, []string{"areas"}, []string{"areas"}, true)
	if len(p.Errors) != 1 || !strings.Contains(p.Errors[0], "both enabled and disabled") {
		t.Errorf("overlap errors = %v", p.Errors)
	}

	// Unknown mod
	p = PlanWorldModChanges(info, mods, []string{"nope"}, nil, true)
	if len(p.Errors) != 1 || !strings.Contains(p.Errors[0], "not installed") {
		t.Errorf("unknown errors = %v", p.Errors)
	}

	// Embedded game world
	embInfo := info
	embInfo.HasEmbeddedGame = true
	p = PlanWorldModChanges(embInfo, mods, []string{"areas"}, nil, true)
	if len(p.Errors) != 1 || !strings.Contains(p.Errors[0], "embedded game") {
		t.Errorf("embedded game errors = %v", p.Errors)
	}

	// Legacy world
	legInfo := info
	legInfo.Legacy = true
	p = PlanWorldModChanges(legInfo, mods, []string{"areas"}, nil, true)
	if len(p.Errors) != 1 || !strings.Contains(p.Errors[0], "legacy world") {
		t.Errorf("legacy errors = %v", p.Errors)
	}
}

func TestApplyWorldModChangesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	mtPath := filepath.Join(dir, "world.mt")
	if err := os.WriteFile(mtPath, []byte("world_name = survival\ngameid = minetest\nload_mod_old = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	w, err := ScanWorld(dir)
	if err != nil {
		t.Fatal(err)
	}

	err = ApplyWorldModChanges(w, map[string]bool{
		"areas": true,
		"old":   false,
	})
	if err != nil {
		t.Fatalf("ApplyWorldModChanges: %v", err)
	}

	w2, err := ScanWorld(dir)
	if err != nil {
		t.Fatal(err)
	}
	if w2.EnabledMods["areas"] != "true" {
		t.Errorf("areas not enabled: %v", w2.EnabledMods)
	}
	if _, ok := w2.EnabledMods["old"]; ok {
		t.Errorf("old still enabled: %v", w2.EnabledMods)
	}
	if w2.Conf["load_mod_old"] != "false" {
		t.Errorf("load_mod_old = %q, want false", w2.Conf["load_mod_old"])
	}
}

func TestPinnedVirtualPathHandling(t *testing.T) {
	modsDir := t.TempDir()
	globalMods := []Mod{
		{Name: "tubelib2", Path: filepath.Join(modsDir, "tubelib2"), HasInit: true},
		{Name: "ui", Path: filepath.Join(modsDir, "ui"), HasInit: true},
		{
			Name:      "techage_modpack",
			Path:      filepath.Join(modsDir, "techage_modpack"),
			IsModpack: true,
			ModpackMods: []Mod{
				{Name: "tubelib2", Path: filepath.Join(modsDir, "techage_modpack", "tubelib2"), HasInit: true},
			},
		},
	}

	dir := t.TempDir()
	mt := "world_name = test\ngameid = minetest\nload_mod_tubelib2 = mods/techage_modpack/tubelib2\nload_mod_ui = mods/nowhere/ui\n"
	if err := os.WriteFile(filepath.Join(dir, "world.mt"), []byte(mt), 0o644); err != nil {
		t.Fatal(err)
	}
	w := readWorld(dir)
	info := WorldInfo{
		World:         w,
		GameInstalled: true,
		Loaded:        w.LoadedMods(nil, nil, globalMods, modsDir),
	}

	cfg := BuildWorldModConfig(info, globalMods, modsDir)
	// techage_modpack/tubelib2 should be enabled; standalone tubelib2 and ui should be disabled.
	for _, item := range cfg.Items {
		switch item.Name {
		case "tubelib2":
			if item.Enabled {
				t.Errorf("standalone tubelib2 should be disabled when pinned to modpack")
			}
		case "ui":
			if item.Enabled {
				t.Errorf("ui should be disabled when pinned to nonexistent path")
			}
		case "techage_modpack":
			if !item.Members[0].Enabled {
				t.Errorf("techage_modpack/tubelib2 should be enabled")
			}
		}
	}

	// Enabling ui should replace the broken pin instead of reporting AlreadyOn.
	plan := PlanWorldModChanges(info, globalMods, []string{"ui"}, nil, true)
	if !slices.Equal(plan.Enabled, []string{"ui"}) || len(plan.AlreadyOn) != 0 {
		t.Errorf("enabling broken-pin ui: enabled=%v alreadyOn=%v", plan.Enabled, plan.AlreadyOn)
	}
}

func TestUnsatisfiedDeps(t *testing.T) {
	modDepends := map[string][]string{
		"a":            {"default", "lib", "ghost_x"},
		"b":            {"ghost_x", "disabled_dep", "missing_entry"},
		"c":            {"ghost_ignored"},
		"lib":          nil,
		"disabled_dep": nil,
	}
	baseLoaded := map[string]ModSource{
		"default": SourceGame,
	}
	enabled := map[string]bool{
		"a":             true,
		"b":             true,
		"c":             false,
		"lib":           true,
		"disabled_dep":  false,
		"missing_entry": true, // enabled in world.mt, but not installed in modDepends
	}

	got := UnsatisfiedDeps(modDepends, baseLoaded, enabled)
	if len(got) != 3 {
		t.Fatalf("got %v, want 3 unsatisfied deps", got)
	}
	if !slices.Equal(got["ghost_x"], []string{"a", "b"}) {
		t.Errorf("ghost_x = %v, want [a b]", got["ghost_x"])
	}
	if !slices.Equal(got["disabled_dep"], []string{"b"}) {
		t.Errorf("disabled_dep = %v, want [b]", got["disabled_dep"])
	}
	if !slices.Equal(got["missing_entry"], []string{"b"}) {
		t.Errorf("missing_entry = %v, want [b]", got["missing_entry"])
	}
}
