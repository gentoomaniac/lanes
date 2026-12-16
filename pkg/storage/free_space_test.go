package storage

import (
	"errors"
	"strings"
	"testing"
)

func TestPutRefusesToFillTheDisk(t *testing.T) {
	const minFree = 100
	tests := []struct {
		name        string
		freeBefore  uint64
		freeAfter   uint64
		wantRefused bool
	}{
		{"plenty of space", 1000, 900, false},
		{"exactly the minimum", 100, 100, false},
		{"already below the minimum", 99, 99, true},
		{"this file takes the margin", 1000, 99, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store, err := NewFilesystem(t.TempDir(), minFree)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			store.freeBytes = func(string) (uint64, error) {
				calls++
				if calls == 1 {
					return test.freeBefore, nil
				}
				return test.freeAfter, nil
			}

			stored, err := store.Put(t.Context(), strings.NewReader("data"), 10, "text/plain")
			if test.wantRefused {
				if !errors.Is(err, ErrInsufficientStorage) {
					t.Fatalf("err = %v, want ErrInsufficientStorage", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if stored.Size != 4 {
				t.Errorf("size %d, want 4", stored.Size)
			}
		})
	}
}

func TestZeroMinimumTurnsTheCheckOff(t *testing.T) {
	store, err := NewFilesystem(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	store.freeBytes = func(string) (uint64, error) { return 0, errors.New("must not be asked") }
	if _, err := store.Put(t.Context(), strings.NewReader("data"), 10, "text/plain"); err != nil {
		t.Fatal(err)
	}
}

func TestFreeDiskBytesReadsTheFilesystem(t *testing.T) {
	free, err := freeDiskBytes(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if free == 0 {
		t.Error("a test directory with no free space at all")
	}
}
