package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// mp4TestBox builds one box: 32-bit size, type, payload.
func mp4TestBox(typ string, payload []byte) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint32(8+len(payload)))
	b.WriteString(typ)
	b.Write(payload)
	return b.Bytes()
}

func mp4TestFile(t *testing.T, parts ...[]byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "clip.mp4")
	if err := os.WriteFile(path, bytes.Join(parts, nil), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestScrubMP4MetadataTrailing: a udta at the end (top level or inside moov) is removed,
// the media bytes and the rest of moov are kept byte for byte.
func TestScrubMP4MetadataTrailing(t *testing.T) {
	ftyp := mp4TestBox("ftyp", []byte("isom\x00\x00\x02\x00isomiso2mp41"))
	mdat := mp4TestBox("mdat", bytes.Repeat([]byte{0xAB}, 4096))
	trak := mp4TestBox("trak", []byte("tk-1"))
	udtaInner := mp4TestBox("udta", []byte("location=+00.0000-00.0000"))
	udtaTop := mp4TestBox("udta", []byte("encoder=Lavf"))
	moov := mp4TestBox("moov", bytes.Join([][]byte{trak, udtaInner}, nil))
	path := mp4TestFile(t, ftyp, mdat, moov, udtaTop)

	before := int64(len(ftyp) + len(mdat) + len(moov) + len(udtaTop))
	removed, err := scrubMP4Metadata(path)
	if err != nil {
		t.Fatal(err)
	}
	want := int64(len(udtaInner) + len(udtaTop))
	if removed != want {
		t.Fatalf("removed=%d, want %d (file %d)", removed, want, before)
	}
	got := readFile(t, path)
	wantBytes := bytes.Join([][]byte{ftyp, mdat, mp4TestBox("moov", trak)}, nil)
	if !bytes.Equal(got, wantBytes) {
		t.Fatalf("scrubbed file = %d bytes, want %d: got %x want %x", len(got), len(wantBytes), got, wantBytes)
	}
	// The media payload survives intact.
	if !bytes.Contains(got, bytes.Repeat([]byte{0xAB}, 4096)) {
		t.Fatal("mdat payload was damaged")
	}
	// A second pass has nothing left to remove.
	if removed, err := scrubMP4Metadata(path); err != nil || removed != 0 {
		t.Fatalf("second pass removed=%d err=%v", removed, err)
	}
}

// TestScrubMP4KeepsBoxesBeforeMedia: removing a box in front of mdat would shift every
// chunk offset, so it is left alone and the file is byte-identical.
func TestScrubMP4KeepsBoxesBeforeMedia(t *testing.T) {
	ftyp := mp4TestBox("ftyp", []byte("isom\x00\x00\x02\x00"))
	udta := mp4TestBox("udta", []byte("early metadata"))
	mdat := mp4TestBox("mdat", []byte("media"))
	moov := mp4TestBox("moov", mp4TestBox("trak", []byte("t")))
	path := mp4TestFile(t, ftyp, udta, mdat, moov)
	original := readFile(t, path)

	removed, err := scrubMP4Metadata(path)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 0 {
		t.Fatalf("removed=%d in front of mdat", removed)
	}
	if !bytes.Equal(readFile(t, path), original) {
		t.Fatal("file changed when the scrub was not feasible")
	}
}

// TestScrubMP4RejectsNonMP4: a random file is not an error, it is simply left alone.
func TestScrubMP4RejectsNonMP4(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.bin")
	if err := os.WriteFile(path, []byte("this is not an mp4 at all"), 0o644); err != nil {
		t.Fatal(err)
	}
	if removed, err := scrubMP4Metadata(path); err != nil || removed != 0 {
		t.Fatalf("removed=%d err=%v", removed, err)
	}
	if string(readFile(t, path)) != "this is not an mp4 at all" {
		t.Fatal("non-mp4 was modified")
	}
}

// TestIsMP4Content: the temp file has no useful extension, so the content type decides.
func TestIsMP4Content(t *testing.T) {
	cases := []struct {
		ct, name string
		want     bool
	}{
		{"video/mp4", "coldpre-1", true},
		{"application/mp4", "x", true},
		{"", "/tmp/clip.mp4", true},
		{"video/webm", "coldpre-2", false},
		{"video/mp4", "coldpre-3", true},
	}
	for _, c := range cases {
		if got := isMP4Content(c.ct, c.name); got != c.want {
			t.Fatalf("isMP4Content(%q,%q)=%v, want %v", c.ct, c.name, got, c.want)
		}
	}
}
