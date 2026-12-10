package tap

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExportHARGolden(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "session.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	exchanges, err := ReadSession(f)
	if err != nil {
		t.Fatalf("ReadSession: %v", err)
	}
	if len(exchanges) != 3 {
		t.Fatalf("got %d exchanges, want 3", len(exchanges))
	}

	var got bytes.Buffer
	if err := WriteHAR(&got, exchanges, "1.0.0-test"); err != nil {
		t.Fatalf("WriteHAR: %v", err)
	}

	wantBytes, err := os.ReadFile(filepath.Join("testdata", "session.har.golden"))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.ReplaceAll(string(wantBytes), "\r\n", "\n")
	if got.String() != want {
		t.Fatalf("HAR mismatch:\ngot:\n%s\nwant:\n%s", got.String(), want)
	}
}

func TestWriteJSONLRoundTrip(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "session.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	exchanges, err := ReadSession(f)
	if err != nil {
		t.Fatalf("ReadSession: %v", err)
	}

	var buf bytes.Buffer
	if err := WriteJSONL(&buf, exchanges); err != nil {
		t.Fatalf("WriteJSONL: %v", err)
	}

	roundTripped, err := ReadSession(&buf)
	if err != nil {
		t.Fatalf("ReadSession round-trip: %v", err)
	}
	if len(roundTripped) != len(exchanges) {
		t.Fatalf("round-trip count = %d, want %d", len(roundTripped), len(exchanges))
	}
}
