package main

import (
	"image"
	"image/color"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestScoreQualityTiers(t *testing.T) {
	cases := []struct {
		name string
		sig  QualitySignals
		want QualityTier
	}{
		{"strong everything", QualitySignals{MaxHeight: 1080, Views: 1_000_000, Likes: 80_000, Episodes: 30, VisualScore: 0.9, VoiceStyle: "voiceover", VoiceScore: 0.8}, QualityHigh},
		{"strong metadata only", QualitySignals{MaxHeight: 720, Views: 500_000, Likes: 30_000, Episodes: 12, VisualScore: -1}, QualityHigh},
		{"weak everywhere", QualitySignals{MaxHeight: 360, Views: 1_000_000, Likes: 2_000, Episodes: 1, VisualScore: 0.1, VoiceStyle: "tts", VoiceScore: 0.2}, QualityLow},
		{"nothing known", QualitySignals{VisualScore: -1}, QualityUnknown},
		{"blurry frames pull a good drama down", QualitySignals{MaxHeight: 1080, Views: 1_000_000, Likes: 80_000, Episodes: 30, VisualScore: 0.02, VoiceStyle: "voiceover", VoiceScore: 0.8}, QualityStandard},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ScoreQuality(c.sig)
			if got.Tier != c.want {
				t.Fatalf("tier=%s score=%d reasons=%v, want %s", got.Tier, got.Score, got.Reasons, c.want)
			}
		})
	}
}

func TestEngagementScore(t *testing.T) {
	if engagementScore(0, 10) != 0 || engagementScore(100, 0) != 0 {
		t.Fatal("missing numbers must not score")
	}
	if engagementScore(1000, 10) >= engagementScore(1000, 50) {
		t.Fatal("more likes per view must score higher")
	}
	if engagementScore(1000, 500) != 1 {
		t.Fatal("a saturated ratio is capped at 1")
	}
}

func TestVisualScoreSharpBeatsFlat(t *testing.T) {
	sharp := image.NewGray(image.Rect(0, 0, 64, 64))
	flat := image.NewGray(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			c := uint8(40)
			if (x/4+y/4)%2 == 0 {
				c = 220
			}
			sharp.SetGray(x, y, color.Gray{Y: c})
			flat.SetGray(x, y, color.Gray{Y: 128})
		}
	}
	ss, fs := VisualScoreFromImage(sharp), VisualScoreFromImage(flat)
	if ss <= fs {
		t.Fatalf("sharp=%f flat=%f", ss, fs)
	}
	if fs > 0.1 {
		t.Fatalf("a flat frame should score near zero, got %f", fs)
	}
}

func TestVoiceStyleHeuristic(t *testing.T) {
	rate := 16000
	gen := func(sec float64, f func(t float64) float64) []float64 {
		n := int(sec * float64(rate))
		out := make([]float64, n)
		for i := 0; i < n; i++ {
			tt := float64(i) / float64(rate)
			out[i] = 0.4 * math.Sin(2*math.Pi*f(tt)*tt)
		}
		return out
	}
	flat, conf := voiceStyleHeuristic(gen(3, func(float64) float64 { return 220 }), rate)
	if flat != "tts" || conf <= 0 {
		t.Fatalf("steady pitch = %q (%f), want tts", flat, conf)
	}
	expressive, conf := voiceStyleHeuristic(gen(3, func(tt float64) float64 { return 180 + 60*math.Sin(2*math.Pi*0.7*tt) }), rate)
	if expressive != "voiceover" || conf <= 0 {
		t.Fatalf("varying pitch = %q (%f), want voiceover", expressive, conf)
	}
	if silence, _ := voiceStyleHeuristic(make([]float64, rate*2), rate); silence != "" {
		t.Fatalf("silence = %q, want unknown", silence)
	}
}

func requireFFmpeg(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
}

// TestSampleQualityOnRealFiles proves the ffmpeg samplers on generated clips: a sharp clip
// beats a blurred one, and a steady tone is read as machine-flat.
func TestSampleQualityOnRealFiles(t *testing.T) {
	requireFFmpeg(t)
	dir := t.TempDir()
	sharp := filepath.Join(dir, "sharp.mp4")
	blur := filepath.Join(dir, "blur.mp4")
	tone := filepath.Join(dir, "tone.mp4")
	run := func(args ...string) {
		cmd := exec.Command("ffmpeg", append([]string{"-v", "error", "-y"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg %v: %v %s", args, err, out)
		}
	}
	run("-f", "lavfi", "-i", "testsrc=size=320x240:rate=25:duration=3", "-pix_fmt", "yuv420p", sharp)
	run("-f", "lavfi", "-i", "testsrc=size=320x240:rate=25:duration=3", "-vf", "boxblur=20:20", "-pix_fmt", "yuv420p", blur)
	run("-f", "lavfi", "-i", "sine=frequency=220:duration=4", "-f", "lavfi", "-i", "color=c=black:size=320x240:rate=10:duration=4", "-shortest", "-pix_fmt", "yuv420p", tone)

	ss, err := SampleVisualScore(sharp)
	if err != nil {
		t.Fatal(err)
	}
	bs, err := SampleVisualScore(blur)
	if err != nil {
		t.Fatal(err)
	}
	if ss <= bs {
		t.Fatalf("sharp=%f blurred=%f, sharp must win", ss, bs)
	}
	style, conf, err := SampleVoiceStyle(tone)
	if err != nil {
		t.Fatal(err)
	}
	if style != "tts" || conf <= 0 {
		t.Fatalf("steady tone = %q (%f), want tts", style, conf)
	}
	if _, err := SampleVisualScore(filepath.Join(dir, "missing.mp4")); err == nil {
		t.Fatal("a missing file must error")
	}
	_ = os.Remove(tone)
}
