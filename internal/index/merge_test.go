package index

import (
	"strings"
	"testing"
	"time"
)

func file(root string, version Version) Entry {
	return Entry{Path: "docs/a.txt", Size: 10, Root: root, PieceSize: 1 << 20, Version: version, By: "dev", Mtime: 1764400000000}
}

func TestCompareAndMerge(t *testing.T) {
	if Compare(Version{"a": 2}, Version{"a": 1}) != Newer || Compare(Version{"a": 1}, Version{"a": 2}) != Older {
		t.Fatal("newer/older")
	}
	if Compare(Version{"a": 1}, Version{"b": 1}) != Concurrent || Compare(Version{"a": 1}, Version{"a": 1}) != Equal {
		t.Fatal("concurrent/equal")
	}
	if m := Merge(Version{"a": 2, "b": 1}, Version{"b": 3}); m["a"] != 2 || m["b"] != 3 {
		t.Fatalf("merge %v", m)
	}
	original := Version{"a": 1}
	if Bump(original, "a")["a"] != 2 || original["a"] != 1 {
		t.Fatal("bump must not change its input")
	}
}

func TestDecide(t *testing.T) {
	r1 := strings.Repeat("A", 43)
	r2 := strings.Repeat("B", 43)
	// Unknown here: take it; a deletion of something never had is only remembered.
	if d := Decide(nil, file(r1, Version{"x": 1})); d.Action != Take {
		t.Fatalf("new file %v", d.Action)
	}
	gone := file("", Version{"x": 2})
	gone.Deleted = true
	if d := Decide(nil, gone); d.Action != MergeOnly {
		t.Fatalf("unknown deletion %v", d.Action)
	}
	local := file(r1, Version{"x": 1})
	// Newer remote edit: take it. Older or equal: keep ours.
	if d := Decide(&local, file(r2, Version{"x": 2})); d.Action != Take || d.Winner.Root != r2 {
		t.Fatalf("newer %+v", d)
	}
	if d := Decide(&local, file(r2, Version{"x": 1})); d.Action != Keep {
		t.Fatalf("equal %+v", d)
	}
	// Newer deletion: take it (delete ours).
	if d := Decide(&local, gone); d.Action != Take || !d.Winner.Deleted {
		t.Fatalf("newer deletion %+v", d)
	}
	// Concurrent edit against deletion: the edit survives, on both sides, with the same version.
	edited := file(r2, Version{"x": 1, "me": 1})
	deleted := file("", Version{"x": 2})
	deleted.Deleted = true
	keep := Decide(&edited, deleted)
	take := Decide(&deleted, edited)
	if keep.Action != MergeOnly || keep.Winner.Deleted || take.Action != Take || take.Winner.Deleted {
		t.Fatalf("edit vs delete %+v %+v", keep, take)
	}
	if Compare(keep.Version, take.Version) != Equal {
		t.Fatalf("edit vs delete versions differ %v %v", keep.Version, take.Version)
	}
	// Concurrent edits: both devices pick the same winner and the same conflict copy.
	a := file(r1, Version{"x": 1, "a": 1})
	a.By = "Laptop"
	b := file(r2, Version{"x": 1, "b": 1})
	b.By = "Desktop"
	onA := Decide(&a, b)
	onB := Decide(&b, a)
	if onA.Action != Conflict || onB.Action != Conflict {
		t.Fatalf("conflict %v %v", onA.Action, onB.Action)
	}
	if onA.Winner.Root != onB.Winner.Root || onA.Copy.Path != onB.Copy.Path || onA.Copy.Root != onB.Copy.Root {
		t.Fatalf("devices disagree: %+v / %+v", onA, onB)
	}
	if onA.Copy.Root == onA.Winner.Root || !strings.Contains(onA.Copy.Path, "conflict") {
		t.Fatalf("copy %+v", onA.Copy)
	}
	if onA.CopyOurs == onB.CopyOurs {
		t.Fatal("exactly one side moves its own content to the copy")
	}
}

func TestCleanPath(t *testing.T) {
	for _, good := range []string{"a.txt", "docs/報告 v2.docx", "a/b/c.tar.gz"} {
		if _, err := CleanPath(good); err != nil {
			t.Errorf("%q refused", good)
		}
	}
	for _, bad := range []string{"", "/etc/passwd", "../x", "a/../../x", "a\b", "C:/x", "a/./b", "con", "docs/NUL.txt", "a.", "a /b", "a\u202eb", "a//b", "a/"} {
		if _, err := CleanPath(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestConflictPath(t *testing.T) {
	at := time.Date(2026, 11, 29, 15, 30, 0, 0, time.UTC)
	if got := ConflictPath("docs/report.docx", "Laptop", at); got != "docs/report (conflict Laptop 2026-11-29 1530).docx" {
		t.Fatalf("%s", got)
	}
	if got := ConflictPath("Makefile", "a/b", at); got != "Makefile (conflict a_b 2026-11-29 1530)" {
		t.Fatalf("%s", got)
	}
	// Chinese names (the file's or the device's) keep the Chinese word: the
	// same name on every device, and as earlier versions made it.
	if got := ConflictPath("docs/報告.docx", "Laptop", at); got != "docs/報告 (衝突 Laptop 2026-11-29 1530).docx" {
		t.Fatalf("%s", got)
	}
	if got := ConflictPath("report.docx", "辦公室", at); got != "report (衝突 辦公室 2026-11-29 1530).docx" {
		t.Fatalf("%s", got)
	}
}
