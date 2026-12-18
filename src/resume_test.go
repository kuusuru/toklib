package main

import (
	"path/filepath"
	"testing"
)

// TestResumePositionMs pins the resume rule: a real mid-episode position resumes, while a
// barely-started or almost-finished episode restarts instead of skipping content.
func TestResumePositionMs(t *testing.T) {
	cases := []struct {
		name     string
		pos      int64
		duration int
		want     int64
	}{
		{"mid episode", 42_000, 120, 42_000},
		{"barely started", 1_500, 120, 0},
		{"exactly at the floor", 3_000, 120, 3_000},
		{"near the end", 119_000, 120, 0},
		{"last five percent", 116_000, 120, 0},
		{"unknown duration still resumes", 42_000, 0, 42_000},
		{"no duration, near nothing", 900, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := resumePositionMs(Progress{PositionMs: c.pos}, c.duration); got != c.want {
				t.Fatalf("resumePositionMs(%d, %d)=%d, want %d", c.pos, c.duration, got, c.want)
			}
		})
	}
}

// TestProgressGetRoundTrip proves the per-episode lookup used by resume returns exactly the
// last saved position, and reports absence cleanly.
func TestProgressGetRoundTrip(t *testing.T) {
	st, err := OpenStore(filepath.Join(t.TempDir(), "resume.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if _, ok, err := st.ProgressGet("7715280724953156885"); err != nil || ok {
		t.Fatalf("empty store: ok=%v err=%v", ok, err)
	}
	if err := st.ProgressPut(Progress{VideoID: "7715280724953156885", SeriesID: "s_0123456789", Part: 3, PositionMs: 42_000, DurationMs: 120_000}); err != nil {
		t.Fatal(err)
	}
	p, ok, err := st.ProgressGet("7715280724953156885")
	if err != nil || !ok {
		t.Fatalf("lookup: ok=%v err=%v", ok, err)
	}
	if p.PositionMs != 42_000 || p.Part != 3 || p.SeriesID != "s_0123456789" {
		t.Fatalf("got %+v", p)
	}
}
