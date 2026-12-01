package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSnapshotIsReadable(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.db")
	if err := CreateSample(source); err != nil {
		t.Fatal(err)
	}
	db, err := Open(source, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.DeleteKey(NewPath("Users"), []byte("user:1")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "snapshot.db")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Snapshot(f); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	copyDB, err := Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer copyDB.Close()
	if _, _, err := copyDB.Value(NewPath("Users"), []byte("user:1"), 0); !errors.Is(err, ErrKeyNotFound) {
		t.Fatalf("deleted key in snapshot: %v", err)
	}
	if _, _, err := copyDB.Value(NewPath("Users"), []byte("user:2"), 0); err != nil {
		t.Fatalf("remaining key in snapshot: %v", err)
	}
}
