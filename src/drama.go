package main

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

type PartInfo struct {
	Number int
	Final  bool
	Total  int
	Label  string
}

var (
	reFinal    = regexp.MustCompile(`(?i)\b(finale|final|the\s+end|last\s+part)\b`)
	reFrac     = regexp.MustCompile(`(?i)(\d{1,3})\s*/\s*(\d{1,3})`)
	reWordPart = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])(?:#\s*)?(?:part|pt|episode|ep)\.?\s*#?\s*(\d{1,4}|[ivxlcdm]{1,8})\b(?:\s+of\s+(\d{1,3})\b)?`)
	rePNum     = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])p\.?\s*(\d{1,3})(?:\s*/\s*(\d{1,3}))?\b`)
	reRoman    = regexp.MustCompile(`^[ivxlcdm]+$`)
	reStripTok = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])(?:#\s*)?(?:part|pt|episode|ep)\.?\s*#?\s*(?:\d{1,4}|[ivxlcdm]{1,8})\b(?:\s+of\s+\d{1,3}\b)?|(?:\d{1,3})\s*/\s*(?:\d{1,3})\b|(?:^|[^\p{L}\p{N}])p\.?\s*\d{1,3}(?:\s*/\s*\d{1,3})?\b|\b(?:finale|final|the\s+end|last\s+part)\b`)
)

var romanVals = [256]int{'i': 1, 'v': 5, 'x': 10, 'l': 50, 'c': 100, 'd': 500, 'm': 1000}

func romanToInt(s string) (int, bool) {
	s, total, prev := strings.ToLower(s), 0, 0
	if s == "" || len(s) > 15 {
		return 0, false
	}
	for i := len(s) - 1; i >= 0; i-- {
		v := romanVals[s[i]]
		if v == 0 {
			return 0, false
		}
		if v < prev {
			total -= v
		} else {
			total, prev = total+v, v
		}
	}
	return total, total > 0 && total <= 399
}

func parseNumToken(tok string) (int, bool) {
	tok = strings.ToLower(strings.TrimSpace(tok))
	if n, err := strconv.Atoi(tok); err == nil {
		return n, n >= 0 && n <= 9999
	}
	if reRoman.MatchString(tok) {
		return romanToInt(tok)
	}
	return 0, false
}

func atoiRange(s string, lo, hi int) (int, bool) {
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= lo && n <= hi
}

// ParsePartInfo extracts the part number, optional total and terminal marker from a title/caption.
func ParsePartInfo(title string) (p PartInfo, ok bool) {
	if strings.TrimSpace(title) == "" {
		return p, false
	}
	p.Final = reFinal.MatchString(title)
	n, total, has := 0, 0, false
	setTotal := func(s string) {
		if t, ok := atoiRange(s, 2, 999); ok {
			total = t
		}
	}
	if m := reWordPart.FindStringSubmatch(title); m != nil {
		if num, ok := parseNumToken(m[1]); ok {
			n, has = num, true
			if len(m) > 2 {
				setTotal(m[2])
			}
		}
	}
	if m := rePNum.FindStringSubmatch(title); m != nil && !has {
		if num, ok := atoiRange(m[1], 0, 999); ok {
			n, has = num, true
			if len(m) > 2 {
				setTotal(m[2])
			}
		}
	}
	if m := reFrac.FindStringSubmatch(title); m != nil {
		a, okA := atoiRange(m[1], 1, 999)
		b, okB := atoiRange(m[2], 2, 999)
		if okA && okB && a <= b {
			if !has {
				n, has = a, true
			}
			total = b
		}
	}
	if !has && !p.Final {
		return p, false
	}
	p.Number, p.Total, p.Label = n, total, "Part "+strconv.Itoa(n)
	if p.Final {
		p.Label = "Final"
	}
	return p, true
}

func partLess(a, b Part) bool {
	if a.Final != b.Final {
		return !a.Final
	}
	if a.Number != b.Number {
		if a.Number == 0 {
			return false
		}
		if b.Number == 0 {
			return true
		}
		return a.Number < b.Number
	}
	if a.Video.CreatedAt != b.Video.CreatedAt {
		return a.Video.CreatedAt < b.Video.CreatedAt
	}
	return a.Video.ID < b.Video.ID
}

func creatorKey(c Creator) string {
	if c.Handle != "" {
		return strings.ToLower(c.Handle)
	}
	if c.ID != "" {
		return "id:" + c.ID
	}
	return "anon"
}

func SortParts(parts []Part) []Part {
	out := append([]Part(nil), parts...)
	sort.SliceStable(out, func(i, j int) bool { return partLess(out[i], out[j]) })
	return out
}

func signatureTokens(caption string) (out []string) {
	var b strings.Builder
	for _, r := range strings.ToLower(reStripTok.ReplaceAllString(caption, " ")) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	for _, w := range strings.Fields(b.String()) {
		if _, err := strconv.Atoi(w); err != nil || len(w) > 4 {
			out = append(out, w)
		}
	}
	return out
}

func jaccard(a, b []string) float64 {
	sa := map[string]bool{}
	for _, x := range a {
		sa[x] = true
	}
	inter := 0
	sb := map[string]bool{}
	for _, x := range b {
		sb[x] = true
	}
	for x := range sa {
		if sb[x] {
			inter++
		}
	}
	if union := len(sa) + len(sb) - inter; union > 0 {
		return float64(inter) / float64(union)
	}
	return 1
}

func dedupeParts(parts []Part) []Part {
	seen := map[string]bool{}
	out := parts[:0]
	for _, p := range parts {
		if !seen[p.Video.ID] {
			seen[p.Video.ID] = true
			out = append(out, p)
		}
	}
	return out
}

// GroupDramas detects multi-part dramas from a creator's videos without playlists.
func GroupDramas(videos []Video) []DramaSeries {
	vids := append([]Video(nil), videos...)
	sort.SliceStable(vids, func(i, j int) bool { return vids[i].ID < vids[j].ID })
	type cand struct {
		v    Video
		info PartInfo
		sig  []string
	}
	groups := map[string][]cand{}
	for _, v := range vids {
		if info, ok := ParsePartInfo(v.Caption); ok {
			k := creatorKey(v.Creator)
			groups[k] = append(groups[k], cand{v, info, signatureTokens(v.Caption)})
		}
	}
	var out []DramaSeries
	for _, cs := range groups {
		var clusters [][]cand
		for _, c := range cs {
			placed := false
			for i := range clusters {
				rep := clusters[i][0]
				if strings.Join(rep.sig, " ") == strings.Join(c.sig, " ") || jaccard(rep.sig, c.sig) >= 0.75 {
					clusters[i] = append(clusters[i], c)
					placed = true
					break
				}
			}
			if !placed {
				clusters = append(clusters, []cand{c})
			}
		}
		for _, cl := range clusters {
			if len(cl) < 2 {
				continue
			}
			parts := make([]Part, 0, len(cl))
			for _, c := range cl {
				parts = append(parts, Part{Number: c.info.Number, Final: c.info.Final, Total: c.info.Total, Label: c.info.Label, Video: AttachLocalRoutes(c.v)})
			}
			if parts = dedupeParts(SortParts(parts)); len(parts) < 2 {
				continue
			}
			title := CleanText(reStripTok.ReplaceAllString(cl[0].v.Caption, " "), 80)
			if strings.TrimSpace(title) == "" {
				title = "Untitled drama"
			}
			total := 0
			for _, p := range parts {
				total = max(total, p.Total)
			}
			handle := cl[0].v.Creator.Handle
			out = append(out, DramaSeries{ID: seriesID(handle, title+"|"+strings.Join(cl[0].sig, " ")), Handle: handle, Title: title, Total: total, Source: "detected", Parts: parts})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].ID != out[j].ID {
			return out[i].ID < out[j].ID
		}
		return out[i].Title < out[j].Title
	})
	return out
}

// BuildDramaSeries turns a signed-in drama episode list into an ordered series. Only items from
// that drama with a real EpisodeNumber are used; missing or repeated entries are skipped, never invented.
func BuildDramaSeries(dramaID, title, handle string, total int, videos []Video) *DramaSeries {
	if dramaID == "" || len(videos) == 0 {
		return nil
	}
	parts := make([]Part, 0, len(videos))
	seenID, seenNum := map[string]bool{}, map[int]bool{}
	for _, v := range videos {
		if v.DramaID != dramaID || v.EpisodeNumber <= 0 || v.ID == "" || seenID[v.ID] || seenNum[v.EpisodeNumber] {
			continue
		}
		seenID[v.ID], seenNum[v.EpisodeNumber] = true, true
		if v.EpisodeNumber > total {
			total = v.EpisodeNumber
		}
		parts = append(parts, Part{Number: v.EpisodeNumber, Label: "Episode " + strconv.Itoa(v.EpisodeNumber), Video: AttachLocalRoutes(v)})
	}
	if len(parts) == 0 {
		return nil
	}
	sort.SliceStable(parts, func(i, j int) bool {
		if parts[i].Number != parts[j].Number {
			return parts[i].Number < parts[j].Number
		}
		return parts[i].Video.ID < parts[j].Video.ID
	})
	if title == "" {
		title = parts[0].Video.DramaTitle
	}
	if title == "" {
		title = "Drama"
	}
	if handle == "" {
		handle = parts[0].Video.Creator.Handle
	}
	return &DramaSeries{ID: dramaSeriesID(dramaID), Handle: handle, Title: CleanText(title, 80), Total: total, Source: "drama", Parts: parts}
}

// BuildPlaylistSeries turns an explicit playlist/collection into an ordered series.
func BuildPlaylistSeries(title, handle string, videos []Video) *DramaSeries {
	vids := DedupeVideos(videos)
	if len(vids) == 0 {
		return nil
	}
	parts, allNumbered := make([]Part, 0, len(vids)), true
	for i, v := range vids {
		info, ok := ParsePartInfo(v.Caption)
		if !ok {
			allNumbered = false
			info = PartInfo{Number: i + 1, Label: "Part " + strconv.Itoa(i+1)}
		}
		parts = append(parts, Part{Number: info.Number, Final: info.Final, Total: info.Total, Label: info.Label, Video: AttachLocalRoutes(v)})
	}
	if allNumbered {
		parts = SortParts(parts)
	}
	parts = dedupeParts(parts)
	if title == "" {
		title = CleanText(parts[0].Video.Caption, 60)
	}
	if title == "" {
		title = "Playlist"
	}
	total := 0
	for _, p := range parts {
		total = max(total, p.Total)
	}
	return &DramaSeries{ID: seriesID(handle, title), Handle: handle, Title: CleanText(title, 80), Total: total, Source: "playlist", Parts: parts}
}
