package appdata

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteFileAtomicCreatesAndReplacesWithoutLeftoverTemps(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "state.json")

	if err := WriteFileAtomic(target, []byte(`{"v":1}`), 0644); err != nil {
		t.Fatalf("initial WriteFileAtomic: %v", err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != `{"v":1}` {
		t.Fatalf("initial read = %q, err=%v", got, err)
	}

	if err := WriteFileAtomic(target, []byte(`{"v":2}`), 0600); err != nil {
		t.Fatalf("replace WriteFileAtomic: %v", err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != `{"v":2}` {
		t.Fatalf("replaced read = %q, err=%v", got, err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "state.json" {
		t.Fatalf("unexpected directory entries after atomic write: %v", entries)
	}
}
