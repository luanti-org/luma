package util

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseConfFile(t *testing.T) {
	tests := []struct {
		name     string
		data     []byte
		expected map[string]string
	}{
		{
			name:     "empty input",
			data:     []byte(""),
			expected: map[string]string{},
		},
		{
			name:     "simple key-value",
			data:     []byte("key = value"),
			expected: map[string]string{"key": "value"},
		},
		{
			name:     "multiple lines",
			data:     []byte("a = 1\nb = 2\nc = 3"),
			expected: map[string]string{"a": "1", "b": "2", "c": "3"},
		},
		{
			name:     "comment lines skipped",
			data:     []byte("# comment\nkey = value"),
			expected: map[string]string{"key": "value"},
		},
		{
			name:     "blank lines skipped",
			data:     []byte("\n\nkey = value\n"),
			expected: map[string]string{"key": "value"},
		},
		{
			name:     "whitespace trimmed",
			data:     []byte("  key  =  value  "),
			expected: map[string]string{"key": "value"},
		},
		{
			name:     "line without equals skipped",
			data:     []byte("invalid_line\nkey = value"),
			expected: map[string]string{"key": "value"},
		},
		{
			name:     "hash comment skipped",
			data:     []byte("# this is a comment\nkey=value"),
			expected: map[string]string{"key": "value"},
		},
		{
			name:     "multiline value",
			data:     []byte("a = \"\"\"\n\tx,\n\n  y = 2\n\"\"\"\nb = 1"),
			expected: map[string]string{"a": "\tx,\n\n  y = 2", "b": "1"},
		},
		{
			name:     "multiline crlf",
			data:     []byte("a = \"\"\"\r\nx\r\n\"\"\"\r\nb = 1"),
			expected: map[string]string{"a": "x", "b": "1"},
		},
		{
			name:     "indented closing marker is part of the value",
			data:     []byte("a = \"\"\"\nx\n  \"\"\"\n\"\"\"\nb = 1"),
			expected: map[string]string{"a": "x\n  \"\"\"", "b": "1"},
		},
		{
			name:     "marker with text after is a plain value",
			data:     []byte("a = \"\"\"x, y\nb = 1"),
			expected: map[string]string{"a": "\"\"\"x, y", "b": "1"},
		},
		{
			name:     "unterminated multiline takes the rest",
			data:     []byte("a = \"\"\"\nx\nb = 1"),
			expected: map[string]string{"a": "x\nb = 1"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ParseConfFile(tt.data)
			if len(result) != len(tt.expected) {
				t.Errorf("got %v, want %v", result, tt.expected)
				return
			}
			for k, v := range tt.expected {
				if result[k] != v {
					t.Errorf("result[%q] = %q, want %q", k, result[k], v)
				}
			}
		})
	}
}

func TestParseIntField(t *testing.T) {
	tests := []struct {
		name     string
		conf     map[string]string
		key      string
		expected int
	}{
		{
			name:     "valid integer",
			conf:     map[string]string{"port": "8080"},
			key:      "port",
			expected: 8080,
		},
		{
			name:     "missing key returns 0",
			conf:     map[string]string{"port": "8080"},
			key:      "missing",
			expected: 0,
		},
		{
			name:     "invalid integer returns 0",
			conf:     map[string]string{"port": "abc"},
			key:      "port",
			expected: 0,
		},
		{
			name:     "zero value",
			conf:     map[string]string{"count": "0"},
			key:      "count",
			expected: 0,
		},
		{
			name:     "empty conf map",
			conf:     map[string]string{},
			key:      "key",
			expected: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ParseIntField(tt.conf, tt.key)
			if result != tt.expected {
				t.Errorf("got %d, want %d", result, tt.expected)
			}
		})
	}
}

func TestSplitList(t *testing.T) {
	tests := []struct {
		name     string
		value    string
		expected []string
	}{
		{
			name:     "empty string",
			value:    "",
			expected: nil,
		},
		{
			name:     "single item",
			value:    "mod_a",
			expected: []string{"mod_a"},
		},
		{
			name:     "comma-separated",
			value:    "mod_a,mod_b,mod_c",
			expected: []string{"mod_a", "mod_b", "mod_c"},
		},
		{
			name:     "whitespace trimmed",
			value:    "mod_a, mod_b , mod_c",
			expected: []string{"mod_a", "mod_b", "mod_c"},
		},
		{
			name:     "empty entries dropped",
			value:    "mod_a,,mod_b",
			expected: []string{"mod_a", "mod_b"},
		},
		{
			name:     "trailing comma",
			value:    "mod_a,mod_b,",
			expected: []string{"mod_a", "mod_b"},
		},
		{
			name:     "all empty",
			value:    ",,",
			expected: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := SplitList(tt.value)
			if len(result) != len(tt.expected) {
				t.Errorf("got %v, want %v", result, tt.expected)
				return
			}
			for i := range result {
				if result[i] != tt.expected[i] {
					t.Errorf("result[%d] = %q, want %q", i, result[i], tt.expected[i])
				}
			}
		})
	}
}

func TestFileExists(t *testing.T) {
	tmpDir := t.TempDir()

	tmpFile := filepath.Join(tmpDir, "testfile.txt")
	if err := os.WriteFile(tmpFile, []byte("test"), 0644); err != nil {
		t.Fatal(err)
	}

	tmpSubdir := filepath.Join(tmpDir, "testdir")
	if err := os.Mkdir(tmpSubdir, 0755); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name     string
		path     string
		expected bool
	}{
		{
			name:     "existing file",
			path:     tmpFile,
			expected: true,
		},
		{
			name:     "directory does not count",
			path:     tmpSubdir,
			expected: false,
		},
		{
			name:     "nonexistent path",
			path:     filepath.Join(tmpDir, "nonexistent.txt"),
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := FileExists(tt.path)
			if result != tt.expected {
				t.Errorf("got %v, want %v", result, tt.expected)
			}
		})
	}
}

func TestSetConfFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mod.conf")
	orig := "# a comment\nname = mymod\nrelease = 1\ndepends = default\n"
	if err := os.WriteFile(path, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}

	err := SetConfFields(path, map[string]string{"release": "42", "author": "jane"})
	if err != nil {
		t.Fatalf("SetConfFields: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "# a comment\nname = mymod\nrelease = 42\ndepends = default\nauthor = jane\n"
	if string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSetConfFieldsCreatesMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mod.conf")

	if err := SetConfFields(path, map[string]string{"name": "mymod", "author": "jane"}); err != nil {
		t.Fatalf("SetConfFields: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := "author = jane\nname = mymod\n"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSetConfFieldsDeduplicatesKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "world.mt")
	orig := "gameid = minetest\nload_mod_foo = true\nload_mod_bar = true\nload_mod_foo = mods/foo\n"
	if err := os.WriteFile(path, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := SetConfFields(path, map[string]string{"load_mod_foo": "false"}); err != nil {
		t.Fatalf("SetConfFields: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "gameid = minetest\nload_mod_foo = false\nload_mod_bar = true\n"
	if string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
