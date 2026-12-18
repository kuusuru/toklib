package main

import (
	"bytes"
	"fmt"
	"image"
	_ "image/jpeg"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// QualityTier is a per-drama quality label. It is built from cheap metadata signals and,
// when the media is available locally, from sampled frames and a voice-style heuristic.
type QualityTier string

const (
	QualityHigh     QualityTier = "high"
	QualityStandard QualityTier = "standard"
	QualityLow      QualityTier = "low"
	QualityUnknown  QualityTier = "unknown"
)

// QualitySignals is what the scorer knows about one drama. Unknown numbers are zero and
// VisualScore -1 means "not sampled".
type QualitySignals struct {
	MaxHeight   int     // best known episode height in pixels
	Views       int64   // total drama views
	Likes       int64   // likes of the sampled episode, or summed episode likes
	Episodes    int     // episode count
	VisualScore float64 // 0..1 sampled-frame sharpness/exposure, -1 unknown
	VoiceStyle  string  // "voiceover", "tts" or "" unknown
	VoiceScore  float64 // 0..1, higher means more voiceover-like
}

// QualityResult is a scored drama. Score is 0..100 and Reasons names the signals used.
type QualityResult struct {
	Tier        QualityTier `json:"tier"`
	Score       int         `json:"score"`
	Reasons     []string    `json:"reasons,omitempty"`
	VisualScore float64     `json:"visual_score,omitempty"`
	VoiceStyle  string      `json:"voice_style,omitempty"`
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// resolutionScore maps the best known height to 0..1. Full HD is the top signal.
func resolutionScore(h int) float64 {
	switch {
	case h >= 1080:
		return 1
	case h >= 720:
		return 0.85
	case h >= 540:
		return 0.6
	case h >= 360:
		return 0.35
	case h > 0:
		return 0.15
	}
	return 0
}

// engagementScore maps the likes/views ratio to 0..1. A ratio under 1% is weak, 5% is
// strong, and 10% or more saturates.
func engagementScore(views, likes int64) float64 {
	if views <= 0 || likes <= 0 {
		return 0
	}
	r := float64(likes) / float64(views)
	return clamp01(r / 0.10)
}

// episodesScore rewards a real series over a one-off clip.
func episodesScore(n int) float64 {
	switch {
	case n >= 20:
		return 1
	case n >= 6:
		return 0.8
	case n >= 2:
		return 0.55
	case n == 1:
		return 0.3
	}
	return 0
}

// ScoreQuality combines the known signals, renormalising the weights over what is
// actually known, so a metadata-only drama is not punished for an unsampled frame score.
func ScoreQuality(sig QualitySignals) QualityResult {
	type part struct {
		weight float64
		score  float64
		reason string
	}
	var parts []part
	if sig.MaxHeight > 0 {
		sc := resolutionScore(sig.MaxHeight)
		parts = append(parts, part{0.25, sc, fmt.Sprintf("%dp source", sig.MaxHeight)})
	}
	if sig.Views > 0 && sig.Likes > 0 {
		sc := engagementScore(sig.Views, sig.Likes)
		parts = append(parts, part{0.30, sc, fmt.Sprintf("%.1f%% likes per view", 100*float64(sig.Likes)/float64(sig.Views))})
	}
	if sig.Episodes > 0 {
		parts = append(parts, part{0.15, episodesScore(sig.Episodes), fmt.Sprintf("%d episodes", sig.Episodes)})
	}
	if sig.VisualScore >= 0 {
		parts = append(parts, part{0.30, clamp01(sig.VisualScore), fmt.Sprintf("frame clarity %.2f", sig.VisualScore)})
	}
	if sig.VoiceStyle != "" {
		parts = append(parts, part{0.05, clamp01(sig.VoiceScore), "voice " + sig.VoiceStyle})
	}
	res := QualityResult{Tier: QualityUnknown, VisualScore: sig.VisualScore, VoiceStyle: sig.VoiceStyle}
	if len(parts) == 0 {
		return res
	}
	var sum, weight float64
	for _, p := range parts {
		sum += p.weight * p.score
		weight += p.weight
		res.Reasons = append(res.Reasons, p.reason)
	}
	res.Score = int(math.Round(100 * sum / weight))
	// One cheap signal alone is never enough to call a drama high quality.
	if len(parts) < 2 && res.Score >= 72 {
		res.Score = 71
	}
	switch {
	case res.Score >= 72:
		res.Tier = QualityHigh
	case res.Score >= 45:
		res.Tier = QualityStandard
	default:
		res.Tier = QualityLow
	}
	return res
}

// VisualScoreFromImage rates one decoded frame: sharp edges and a usable exposure score
// well; a blurred, flat or near-black frame scores low.
func VisualScoreFromImage(img image.Image) float64 {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 8 || h < 8 {
		return 0
	}
	gray := make([]float64, w*h)
	var mean float64
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			v := (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(bl)) / 257
			gray[y*w+x] = v
			mean += v
		}
	}
	mean /= float64(w * h)
	// Laplacian variance: the standard cheap blur measure.
	var lapMean, lapSq float64
	n := 0
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			i := y*w + x
			lap := 4*gray[i] - gray[i-1] - gray[i+1] - gray[i-w] - gray[i+w]
			lapMean += lap
			lapSq += lap * lap
			n++
		}
	}
	if n == 0 {
		return 0
	}
	lapMean /= float64(n)
	variance := lapSq/float64(n) - lapMean*lapMean
	sharp := clamp01(variance / 900) // ~900 is a crisp 720p frame
	exposure := 1 - math.Abs(mean-128)/128
	return clamp01(sharp * (0.85 + 0.15*clamp01(exposure)))
}

// SampleFrameTimes are the points sampled from an episode, as fractions of its duration.
var SampleFrameTimes = []float64{0.2, 0.5, 0.8}

// SampleVisualScore extracts a few frames with ffmpeg and averages their visual score.
// It returns -1 with an error when no frame can be decoded.
func SampleVisualScore(mediaPath string) (float64, error) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return -1, fmt.Errorf("ffmpeg not available: %w", err)
	}
	dur, err := probeDuration(mediaPath)
	if err != nil || dur <= 0 {
		return -1, fmt.Errorf("probe duration: %w", err)
	}
	dir, err := os.MkdirTemp("", "toklib-quality-")
	if err != nil {
		return -1, err
	}
	defer os.RemoveAll(dir)
	var sum float64
	n := 0
	for i, frac := range SampleFrameTimes {
		out := filepath.Join(dir, fmt.Sprintf("f%d.jpg", i))
		at := strconv.FormatFloat(dur*frac, 'f', 3, 64)
		cmd := exec.Command("ffmpeg", "-v", "error", "-ss", at, "-i", mediaPath, "-frames:v", "1", "-vf", "scale=320:-2", "-y", out)
		if err := cmd.Run(); err != nil {
			continue
		}
		f, err := os.Open(out)
		if err != nil {
			continue
		}
		img, _, err := image.Decode(f)
		f.Close()
		if err != nil {
			continue
		}
		sum += VisualScoreFromImage(img)
		n++
	}
	if n == 0 {
		return -1, fmt.Errorf("no frame decoded")
	}
	return sum / float64(n), nil
}

func probeDuration(path string) (float64, error) {
	cmd := exec.Command("ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "default=nw=1:nk=1", path)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return 0, err
	}
	return strconv.ParseFloat(strings.TrimSpace(out.String()), 64)
}

// voiceStyleHeuristic reads up to 10 seconds of audio and measures pitch stability.
// A synthesised voice (TTS) holds a very steady pitch with few pauses; a human voiceover
// drifts and pauses. It is a heuristic, not a detector, and says "unknown" when the clip
// has no usable voiced audio.
func voiceStyleHeuristic(samples []float64, rate int) (string, float64) {
	const frame = 640 // 40 ms at 16 kHz
	if rate <= 0 || len(samples) < frame*5 {
		return "", 0
	}
	var pitches []float64
	for start := 0; start+frame <= len(samples); start += frame {
		f := samples[start : start+frame]
		var energy float64
		for _, v := range f {
			energy += v * v
		}
		rms := math.Sqrt(energy / float64(len(f)))
		if rms < 0.01 {
			continue // silence
		}
		if p := autocorrelationPitch(f, float64(rate)); p > 0 {
			pitches = append(pitches, p)
		}
	}
	if len(pitches) < 5 {
		return "", 0
	}
	// Median-centred semitone spread, robust to octave errors in the pitch tracker.
	sorted := append([]float64(nil), pitches...)
	sort.Float64s(sorted)
	median := sorted[len(sorted)/2]
	deviations := make([]float64, len(pitches))
	for i, p := range pitches {
		deviations[i] = math.Abs(12 * math.Log2(p/median))
	}
	sort.Float64s(deviations)
	spread := deviations[len(deviations)/2] // median absolute deviation, semitones
	// Machine voices hold a very steady pitch; expressive voiceover drifts by semitones.
	if spread < 0.35 {
		return "tts", clamp01(0.5 + (0.35-spread)/0.35*0.5)
	}
	return "voiceover", clamp01(0.5 + (spread-0.35)/3*0.5)
}

// autocorrelationPitch returns the fundamental in Hz for one frame, or 0 when unvoiced.
func autocorrelationPitch(f []float64, rate float64) float64 {
	minLag, maxLag := int(rate/300), int(rate/100)
	if maxLag >= len(f) {
		maxLag = len(f) - 1
	}
	var best, bestLag float64
	for lag := minLag; lag <= maxLag; lag++ {
		var corr float64
		for i := 0; i+lag < len(f); i++ {
			corr += f[i] * f[i+lag]
		}
		corr /= float64(len(f) - lag)
		if corr > best {
			best, bestLag = corr, float64(lag)
		}
	}
	if bestLag == 0 || best < 0.001 {
		return 0
	}
	return rate / bestLag
}

// SampleVoiceStyle extracts mono 16 kHz audio with ffmpeg and runs the pitch heuristic.
func SampleVoiceStyle(mediaPath string) (string, float64, error) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return "", 0, fmt.Errorf("ffmpeg not available: %w", err)
	}
	cmd := exec.Command("ffmpeg", "-v", "error", "-t", "10", "-i", mediaPath, "-ac", "1", "-ar", "16000", "-f", "s16le", "-")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", 0, err
	}
	raw := out.Bytes()
	samples := make([]float64, len(raw)/2)
	for i := range samples {
		v := int16(uint16(raw[2*i]) | uint16(raw[2*i+1])<<8)
		samples[i] = float64(v) / 32768
	}
	style, conf := voiceStyleHeuristic(samples, 16000)
	return style, conf, nil
}
