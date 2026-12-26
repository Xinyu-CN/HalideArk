package agent

import (
	"path/filepath"
	"testing"
)

func TestJournalPersistenceAndResume(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	j, err := OpenJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	file := "/tmp/photo.jpg"
	entry := JournalEntry{
		Size:      1234,
		ModTimeNS: 5678,
		Blake3:    "abcd",
		Uploaded:  map[string]string{"ep-1": "trip/photo.jpg"},
		Committed: false,
	}
	if err := j.Update(file, entry); err != nil {
		t.Fatal(err)
	}

	reloaded, err := OpenJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reloaded.Lookup(file, 1234, 5678)
	if !ok || got.Blake3 != "abcd" || got.Uploaded["ep-1"] != "trip/photo.jpg" || got.Committed {
		t.Fatalf("unexpected reloaded entry: ok=%v entry=%+v", ok, got)
	}
	if _, ok := reloaded.Lookup(file, 9999, 5678); ok {
		t.Fatalf("expected size mismatch to miss cache")
	}
}
