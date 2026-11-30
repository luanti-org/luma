package engine

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSetUserPathsWorldsDirs(t *testing.T) {
	user := t.TempDir()
	a, b := filepath.Join(user, "a"), filepath.Join(user, "b")
	t.Setenv("LUANTI_WORLD_PATH", a+string(os.PathListSeparator)+string(os.PathListSeparator)+b)
	t.Setenv("MINETEST_WORLD_PATH", filepath.Join(user, "old"))

	var info Info
	setUserPaths(&info, user, true, true)
	want := []string{a, b, filepath.Join(user, "worlds")}
	if !reflect.DeepEqual(info.WorldsDirs, want) {
		t.Errorf("WorldsDirs = %v, want %v", info.WorldsDirs, want)
	}
}

func TestSetUserPathsLegacyWorldEnv(t *testing.T) {
	user := t.TempDir()
	old := filepath.Join(user, "old")
	t.Setenv("LUANTI_WORLD_PATH", "") // restores it after the test
	os.Unsetenv("LUANTI_WORLD_PATH")
	t.Setenv("MINETEST_WORLD_PATH", old)

	var info Info
	setUserPaths(&info, user, true, true)
	want := []string{old, filepath.Join(user, "worlds")}
	if !reflect.DeepEqual(info.WorldsDirs, want) {
		t.Errorf("WorldsDirs = %v, want %v", info.WorldsDirs, want)
	}
}

func TestSetUserPathsFlatpakIgnoresWorldEnv(t *testing.T) {
	user := t.TempDir()
	t.Setenv("LUANTI_WORLD_PATH", filepath.Join(user, "env"))

	var info Info
	setUserPaths(&info, user, false, false)
	want := []string{filepath.Join(user, "worlds")}
	if !reflect.DeepEqual(info.WorldsDirs, want) {
		t.Errorf("WorldsDirs = %v, want %v", info.WorldsDirs, want)
	}
}

func TestSetUserPathsEnvDuplicatesDefault(t *testing.T) {
	user := t.TempDir()
	t.Setenv("LUANTI_WORLD_PATH", filepath.Join(user, "worlds"))

	var info Info
	setUserPaths(&info, user, true, true)
	if len(info.WorldsDirs) != 1 {
		t.Errorf("WorldsDirs = %v, want one entry", info.WorldsDirs)
	}
}

func TestReadMapDir(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "srv", "world")
	tests := []struct {
		name    string
		files   map[string]string // relative to <root>/a/b, the user path
		inPlace bool
		want    string
	}{
		{"unset", map[string]string{"minetest.conf": "name = x\n"}, true, ""},
		{"user path", map[string]string{"minetest.conf": "map-dir = " + abs + "\n"}, true, abs},
		{"relative ignored", map[string]string{"minetest.conf": "map-dir = worlds/x\n"}, true, ""},
		{"first readable wins", map[string]string{"minetest.conf": "name = x\n", "../minetest.conf": "map-dir = " + abs + "\n"}, true, ""},
		{"legacy location", map[string]string{"../minetest.conf": "map-dir = " + abs + "\n"}, false, abs},
		{"two up only in place", map[string]string{"../../minetest.conf": "map-dir = " + abs + "\n"}, true, abs},
		{"two up not in place", map[string]string{"../../minetest.conf": "map-dir = " + abs + "\n"}, false, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			user := filepath.Join(t.TempDir(), "a", "b")
			if err := os.MkdirAll(user, 0o755); err != nil {
				t.Fatal(err)
			}
			for rel, content := range tt.files {
				writeFile(t, filepath.Join(user, rel), content, 0o644)
			}

			var info Info
			setUserPaths(&info, user, tt.inPlace, false)
			if info.MapDir != tt.want {
				t.Errorf("MapDir = %q, want %q", info.MapDir, tt.want)
			}
		})
	}
}
