package runtimeextras

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestAgyRenameHelpers(t *testing.T) {
	if got := NormalizeRenameTitle("  fix\t the\n build  "); got != "fix the build" {
		t.Fatalf("NormalizeRenameTitle = %q", got)
	}

	// SetSessionManualTitle clones and sets manual provenance without mutating input.
	orig := []proto.Session{{SessionID: "agy-1", Title: "Old"}}
	updated, ok := SetSessionManualTitle(orig, "agy-1", "New Manual")
	if !ok || orig[0].Title != "Old" || updated[0].Title != "New Manual" || !updated[0].TitleManual || updated[0].TitleSource != proto.TitleSourceManual {
		t.Fatalf("SetSessionManualTitle = (%+v, %v), orig = %+v", updated, ok, orig)
	}
	if _, ok := SetSessionManualTitle(orig, "missing", "New"); ok {
		t.Fatal("expected false for missing session")
	}

	// AgyStandInTitle identifies folder/default placeholders.
	if !AgyStandInTitle(proto.Session{Title: "Antigravity"}, "Antigravity") {
		t.Fatal("expected Antigravity stand-in")
	}
	if !AgyStandInTitle(proto.Session{Title: "proj", Cwd: "/tmp/proj"}, "Antigravity") {
		t.Fatal("expected folder stand-in")
	}
	if AgyStandInTitle(proto.Session{Title: "Custom", Cwd: "/tmp/proj"}, "Antigravity") {
		t.Fatal("unexpected stand-in for custom title")
	}

	// AgyRenameEligible rejects daemons, remote agents, non-rename conns, and wrong data roots.
	same := func(a, b string) bool { return filepath.Clean(a) == filepath.Clean(b) }
	if !AgyRenameEligible(true, "", false, "agy", "agy", true, "", "/def", "/def", same) {
		t.Fatal("expected default-root local companion to be eligible")
	}
	if AgyRenameEligible(true, "remote-daemon", false, "agy", "agy", true, "", "/def", "/def", same) {
		t.Fatal("daemon conn must not be eligible")
	}
	if AgyRenameEligible(true, "", true, "agy", "agy", true, "", "/def", "/def", same) {
		t.Fatal("remote-agent conn must not be eligible")
	}
	if AgyRenameEligible(true, "", false, "agy", "agy", true, "", "/extra", "/def", same) {
		t.Fatal("extra-root conversation must not match default companion")
	}
	if !AgyRenameEligible(true, "", false, "agy", "agy", true, "/extra", "/extra", "/def", same) {
		t.Fatal("matching explicit DataDir must be eligible")
	}

	// ReadAgyTitles handles valid and malformed metadata files.
	dir := t.TempDir()
	meta := filepath.Join(dir, "conversation_metadata.json")
	if err := os.WriteFile(meta, []byte(`{"conversations":{"c1":{"summary":{"Title":"  A\nB  "}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	book := ReadAgyTitles(meta)
	if book == nil || book.Titles["c1"] != "A B" {
		t.Fatalf("ReadAgyTitles = %+v", book)
	}
	if err := os.WriteFile(meta, []byte(`{bad`), 0o600); err != nil {
		t.Fatal(err)
	}
	if book := ReadAgyTitles(meta); book == nil || len(book.Titles) != 0 {
		t.Fatalf("malformed ReadAgyTitles = %+v", book)
	}
}
