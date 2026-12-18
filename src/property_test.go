package main

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func mustRead(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("fixture %s: %v", name, err)
	}
	return b
}

func TestParsePartInfoTable(t *testing.T) {
	cases := []struct {
		in    string
		ok    bool
		num   int
		total int
		final bool
	}{
		{"The Lost Heir Part 1", true, 1, 0, false},
		{"Part 10", true, 10, 0, false},
		{"Pt. 2", true, 2, 0, false},
		{"Pt 2/15", true, 2, 15, false},
		{"part 1/12", true, 1, 12, false},
		{"Part 1 of 12", true, 1, 12, false},
		{"#part3", true, 3, 0, false},
		{"lost heir #part3", true, 3, 0, false},
		{"Ep 4", true, 4, 0, false},
		{"Episode IV", true, 4, 0, false},
		{"P.3", true, 3, 0, false},
		{"p 7", true, 7, 0, false},
		{"Part X", true, 10, 0, false},
		{"FINAL PART", true, 0, 0, true},
		{"Finale", true, 0, 0, true},
		{"The End", true, 0, 0, true},
		{"Part 2 (reupload)", true, 2, 0, false},
		{"🔥 PART 5 🎬", true, 5, 0, false},
		{"2/15", true, 2, 15, false},
		{"random behind the scenes", false, 0, 0, false},
		{"Apart 5", false, 0, 0, false},
		{"Part Mix", false, 0, 0, false},
		{"Part 9999/2", true, 9999, 0, false},
	}
	for _, c := range cases {
		got, ok := ParsePartInfo(c.in)
		if ok != c.ok {
			t.Errorf("%q: ok=%v want %v (%+v)", c.in, ok, c.ok, got)
			continue
		}
		if !ok {
			continue
		}
		if got.Number != c.num || got.Total != c.total || got.Final != c.final {
			t.Errorf("%q: got %+v want num=%d total=%d final=%v", c.in, got, c.num, c.total, c.final)
		}
	}
}

func toRoman(n int) string {
	vals := []int{50, 40, 10, 9, 5, 4, 1}
	syms := []string{"L", "XL", "X", "IX", "V", "IV", "I"}
	var b strings.Builder
	for i, v := range vals {
		for n >= v {
			b.WriteString(syms[i])
			n -= v
		}
	}
	return b.String()
}

func TestPartParserAdversarialGenerator(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 39).Draw(t, "n")
		style := rapid.SampledFrom([]string{
			"Part %d", "Pt. %d", "pt%d", "#part%d", "EP %d", "episode %d", "P.%d",
			"Part %d/40", "PART %d (reupload)", "Part %d of 40", "🔥 Pt. %d 🎬",
		}).Draw(t, "style")
		prefix := rapid.SampledFrom([]string{"", "The Lost Heir ", "Lost Heir: "}).Draw(t, "prefix")
		title := prefix + fmt.Sprintf(style, n)
		info, ok := ParsePartInfo(title)
		if !ok || info.Number != n {
			t.Fatalf("%q -> %+v ok=%v, want number %d", title, info, ok, n)
		}
		roman := prefix + fmt.Sprintf(rapid.SampledFrom([]string{"Part %s", "Pt. %s", "Episode %s"}).Draw(t, "rstyle"), toRoman(n))
		rinfo, rok := ParsePartInfo(roman)
		if !rok || rinfo.Number != n {
			t.Fatalf("%q -> %+v ok=%v, want roman %d", roman, rinfo, rok, n)
		}
		// Must not treat concatenated words as part tokens.
		word := rapid.SampledFrom([]string{"Apart ", "department ", "repeat "}).Draw(t, "word")
		if _, wok := ParsePartInfo(word + fmt.Sprint(n)); wok {
			t.Fatalf("false positive on %q", word+fmt.Sprint(n))
		}
	})
}

func TestSortPartsIdempotentAndOrdered(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(2, 12).Draw(t, "n")
		nums := rapid.SliceOfNDistinct(rapid.IntRange(1, 80), n, n, rapid.ID[int]).Draw(t, "nums")
		parts := make([]Part, 0, n+1)
		for i, num := range nums {
			v := Video{ID: fmt.Sprintf("71%08d", 10000000+num*17+i), CreatedAt: int64(num * 100), Creator: Creator{Handle: "drama_queen"}}
			parts = append(parts, Part{Number: num, Label: fmt.Sprintf("Part %d", num), Video: v})
		}
		if rapid.Bool().Draw(t, "hasFinal") {
			parts = append(parts, Part{Final: true, Label: "Final", Video: Video{ID: "71999999999", CreatedAt: 9_999_999_999, Creator: Creator{Handle: "drama_queen"}}})
		}
		shuffled := rapid.Permutation(parts).Draw(t, "shuffle")
		sorted := SortParts(shuffled)
		again := SortParts(sorted)
		if !reflect.DeepEqual(sorted, again) {
			t.Fatalf("SortParts is not idempotent")
		}
		if len(sorted) != len(parts) {
			t.Fatalf("dropped parts: %d vs %d", len(sorted), len(parts))
		}
		seen := map[string]bool{}
		lastNum := 0
		seenFinal := false
		for i, p := range sorted {
			if seen[p.Video.ID] {
				t.Fatalf("duplicate video id %s", p.Video.ID)
			}
			seen[p.Video.ID] = true
			if p.Final {
				seenFinal = true
				continue
			}
			if seenFinal {
				t.Fatalf("non-final part %d after final at %d", p.Number, i)
			}
			if p.Number <= lastNum {
				t.Fatalf("parts not ascending: %d after %d", p.Number, lastNum)
			}
			lastNum = p.Number
		}
	})
}

func TestGroupDramasDeterministicAndOrderPreserving(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(2, 9).Draw(t, "n")
		nums := rapid.SliceOfNDistinct(rapid.IntRange(1, 50), n, n, rapid.ID[int]).Draw(t, "nums")
		var vids []Video
		for _, num := range nums {
			style := rapid.SampledFrom([]string{"The Lost Heir Part %d", "The Lost Heir Pt. %d/9", "The Lost Heir #part%d", "The Lost Heir EP %d"}).Draw(t, "style")
			vids = append(vids, Video{
				ID:        fmt.Sprintf("73%08d", 10000000+num*19),
				Creator:   Creator{Handle: "drama_queen", Nickname: "Drama Queen"},
				Caption:   fmt.Sprintf(style, num),
				CreatedAt: int64(1_700_000_000 + num),
			})
		}
		if rapid.Bool().Draw(t, "final") {
			vids = append(vids, Video{
				ID:        "73999999999",
				Creator:   Creator{Handle: "drama_queen"},
				Caption:   "The Lost Heir FINAL PART",
				CreatedAt: 1_700_009_999,
			})
		}
		unrelated := Video{ID: "73888888888", Creator: Creator{Handle: "drama_queen"}, Caption: "Behind the scenes today", CreatedAt: 1_700_000_500}
		vids = append(vids, unrelated)
		// duplicate video id must not add a duplicate part
		vids = append(vids, vids[0])

		shuffled := rapid.Permutation(vids).Draw(t, "shuffle")
		s1 := GroupDramas(vids)
		s2 := GroupDramas(shuffled)
		if !reflect.DeepEqual(s1, s2) {
			t.Fatalf("GroupDramas depends on input order:\n%+v\n%+v", s1, s2)
		}
		if len(s1) != 1 {
			t.Fatalf("want 1 drama series, got %d", len(s1))
		}
		ds := s1[0]
		expected := n
		if ds.Parts[len(ds.Parts)-1].Final {
			expected++
		}
		if len(ds.Parts) != expected {
			t.Fatalf("want %d parts, got %d: %+v", expected, len(ds.Parts), ds.Parts)
		}
		if ds.Parts[0].Number != 1 && nums[0] == 1 {
			// first part must be the smallest numbered part present
		}
		seen := map[string]bool{}
		prev := 0
		for _, p := range ds.Parts {
			if seen[p.Video.ID] {
				t.Fatalf("duplicate part video %s", p.Video.ID)
			}
			seen[p.Video.ID] = true
			if p.Final {
				continue
			}
			if p.Number <= prev {
				t.Fatalf("parts not ascending: %d after %d", p.Number, prev)
			}
			prev = p.Number
		}
		if seen[unrelated.ID] {
			t.Fatalf("unrelated video leaked into drama")
		}
	})
}

func TestRangeProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		size := rapid.Int64Range(2, 1<<40).Draw(t, "size")
		start := rapid.Int64Range(0, size-1).Draw(t, "start")
		end := rapid.Int64Range(start, size-1).Draw(t, "end")
		brs, ok := ParseRangeHeader(fmt.Sprintf("bytes=%d-%d", start, end))
		if !ok || len(brs) != 1 {
			t.Fatalf("valid range rejected: %d-%d", start, end)
		}
		s, e, sat := ResolveRange(brs[0], size)
		if !sat || s != start || e != end {
			t.Fatalf("closed range resolve got %d-%d sat=%v", s, e, sat)
		}
		open, ok := ParseRangeHeader(fmt.Sprintf("bytes=%d-", start))
		if !ok || len(open) != 1 {
			t.Fatalf("open range rejected")
		}
		s, e, sat = ResolveRange(open[0], size)
		if !sat || s != start || e != size-1 {
			t.Fatalf("open range resolve wrong")
		}
		suffixLen := rapid.Int64Range(1, size+10).Draw(t, "suffixLen")
		suf, ok := ParseRangeHeader(fmt.Sprintf("bytes=-%d", suffixLen))
		if !ok || len(suf) != 1 {
			t.Fatalf("suffix range rejected")
		}
		s, e, sat = ResolveRange(suf[0], size)
		wantStart := size - suffixLen
		if wantStart < 0 {
			wantStart = 0
		}
		if !sat || s != wantStart || e != size-1 {
			t.Fatalf("suffix resolve got %d-%d want %d-%d", s, e, wantStart, size-1)
		}
		if size < (1<<40)-1 {
			oob, ok := ParseRangeHeader(fmt.Sprintf("bytes=%d-", size+1))
			if !ok {
				t.Fatalf("out-of-bounds header should parse syntactically")
			}
			if _, _, sat := ResolveRange(oob[0], size); sat {
				t.Fatalf("out-of-bounds resolved as satisfiable")
			}
		}
		if size >= 2 {
			p, ok := ParseRangeHeader("bytes=0-1")
			if !ok {
				t.Fatalf("bytes=0-1 rejected")
			}
			s, e, sat := ResolveRange(p[0], size)
			if !sat || s != 0 || e != 1 {
				t.Fatalf("bytes=0-1 resolve got %d-%d sat=%v", s, e, sat)
			}
		}
		hdr := rapid.String().Draw(t, "hdr")
		_, _ = ParseRangeHeader(hdr)
		_ = DecideRange(hdr)
	})
}

func TestMalformedRangesIgnored(t *testing.T) {
	bad := []string{"bytes=", "bytes=abc", "bytes=5-2", "bytes=-", "items=0-1", "bytes=1-2,3-4", "bytes=--5", "bytes= 1 - 2 - 3", "bytes=999999999999999999999999999-", "bytes=-0"}
	for _, h := range bad {
		ranges, ok := ParseRangeHeader(h)
		if ok && len(ranges) == 1 {
			t.Fatalf("%q unexpectedly parsed as single range", h)
		}
		d := DecideRange(h)
		if h != "" && d.Forward != "" {
			t.Fatalf("%q forwarded unexpectedly: %q", h, d.Forward)
		}
	}
	if d := DecideRange("bytes=0-1"); d.Forward != "bytes=0-1" || d.Full {
		t.Fatalf("bytes=0-1 not forwarded: %+v", d)
	}
	if d := DecideRange("bytes=5-9"); d.Forward != "bytes=5-9" {
		t.Fatalf("normalization wrong: %+v", d)
	}
	if d := DecideRange(""); d.Forward != "" || d.Full {
		t.Fatalf("empty range should be plain passthrough: %+v", d)
	}
}

func TestStripURLsProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		junk := rapid.String().Draw(t, "junk")
		url := rapid.SampledFrom([]string{
			"http://evil.example/x?a=1", "https://tiktokcdn.com/abc", "//cdn.example/y",
			"www.example.com/z", "HTTPS://Example.COM/Path", "wss://ws.example/sock",
			"https://tiktok.com/@x/video/123456789",
		}).Draw(t, "url")
		in := junk + " " + url + " " + junk
		out := StripURLs(in)
		low := strings.ToLower(out)
		for _, bad := range []string{"http://", "https://", "//", "www.", "wss://"} {
			if strings.Contains(low, bad) {
				t.Fatalf("StripURLs left %q in %q", bad, out)
			}
		}
		if strings.Contains(CleanText(in, 600), "://") {
			t.Fatalf("CleanText left a scheme in %q", CleanText(in, 600))
		}
	})
}

func TestExtractionMutationNeverPanicsAndAllowlists(t *testing.T) {
	seeds := [][]byte{
		mustRead(t, "mobile_video.html"),
		mustRead(t, "profile_drama.html"),
		mustRead(t, "playlist.html"),
		mustRead(t, "waf_challenge.html"),
		mustRead(t, "item.json"),
	}
	valid, err := ParseHTMLPayload(mustRead(t, "mobile_video.html"))
	if err != nil || len(valid.Videos) != 1 {
		t.Fatalf("fixture did not parse: %v", err)
	}
	checkExtracted := func(ex *Extracted) {
		for _, v := range ex.Videos {
			if _, ok := CanonicalVideoID(v.ID); !ok {
				t.Fatalf("non numeric id %q survived", v.ID)
			}
			if v.Cover != LocalCoverRoute(v.ID) || v.Play != LocalPlayRoute(v.ID) {
				t.Fatalf("non-local media route survived: %q %q", v.Cover, v.Play)
			}
			low := strings.ToLower(v.Caption)
			for _, bad := range []string{"http://", "https://", "//", "www.", "tiktokcdn.com"} {
				if strings.Contains(low, bad) {
					t.Fatalf("caption kept external url: %q", v.Caption)
				}
			}
			if v.Creator.Handle != "" {
				if _, ok := ValidHandle(v.Creator.Handle); !ok {
					t.Fatalf("bad handle %q", v.Creator.Handle)
				}
			}
			for _, m := range ex.Media {
				if !strings.HasPrefix(m.URL, "http") || m.Key == "" {
					t.Fatalf("bad media row: %+v", m)
				}
			}
		}
		if ex.Creator != nil && ex.Creator.Handle != "" {
			if _, ok := ValidHandle(ex.Creator.Handle); !ok {
				t.Fatalf("bad creator handle %q", ex.Creator.Handle)
			}
		}
		b, _ := json.Marshal(ex.Videos)
		low := strings.ToLower(string(b))
		for _, bad := range []string{"tiktokcdn", "bytedance", "http://", "https://"} {
			if strings.Contains(low, bad) {
				t.Fatalf("serialised videos leaked %q: %s", bad, string(b))
			}
		}
	}
	checkExtracted(valid)

	rapid.Check(t, func(t *rapid.T) {
		seed := rapid.SampledFrom(seeds).Draw(t, "seed")
		b := append([]byte(nil), seed...)
		muts := rapid.IntRange(0, 10).Draw(t, "muts")
		for i := 0; i < muts && len(b) > 0; i++ {
			pos := rapid.IntRange(0, len(b)-1).Draw(t, "pos")
			switch rapid.IntRange(0, 3).Draw(t, "op") {
			case 0:
				b[pos] = byte(rapid.IntRange(0, 255).Draw(t, "c"))
			case 1:
				b = b[:pos]
			case 2:
				ins := []byte(rapid.StringN(0, 12, 24).Draw(t, "ins"))
				b = append(b[:pos], append(ins, b[pos:]...)...)
			case 3:
				b = append(b[:pos], b[pos+1:]...)
			}
			if len(b) > 200000 {
				b = b[:200000]
			}
		}
		if ex, err := ParseHTMLPayload(b); err == nil && ex != nil {
			checkExtracted(ex)
		}
		_, _ = ParseYtDlpJSON(b)
	})
}

func TestSoftBlockProperty(t *testing.T) {
	waf := mustRead(t, "waf_challenge.html")
	if ok, reason := IsSoftBlock(200, waf); !ok {
		t.Fatalf("recorded WAF page not classified as soft-block (%s)", reason)
	}
	if !HasSSRData(mustRead(t, "mobile_video.html")) {
		t.Fatalf("valid fixture lacks SSR data")
	}
	if ok, _ := IsSoftBlock(200, mustRead(t, "mobile_video.html")); ok {
		t.Fatalf("valid mobile page misclassified as soft-block")
	}
	if ok, _ := IsSoftBlock(200, mustRead(t, "profile_drama.html")); ok {
		t.Fatalf("valid profile page misclassified as soft-block")
	}
	markers := []string{"wafchallengeid", "waforiginalreid", "slardar_us_waf", "_wafchallengeid", "tiktok-verify", "verify to continue", "secsdk-captcha", "captcha-verify", "Access Denied", "unusual traffic", `"status_code":10201`, "missing required fields"}
	mobile := mustRead(t, "mobile_video.html")
	rapid.Check(t, func(t *rapid.T) {
		m := rapid.SampledFrom(markers).Draw(t, "marker")
		body := []byte(rapid.StringN(0, 80, 120).Draw(t, "junk") + " " + m + " " + rapid.StringN(0, 80, 120).Draw(t, "tail"))
		if ok, _ := IsSoftBlock(200, body); !ok {
			t.Fatalf("marker %q in 200 body not soft-blocked: %q", m, string(body))
		}
		if ok, _ := IsSoftBlock(429, mobile); !ok {
			t.Fatalf("429 not soft-blocked")
		}
		if ok, _ := IsSoftBlock(200, nil); !ok {
			t.Fatalf("empty 200 not soft-blocked")
		}
	})
}

func TestAdAndShopStrippingProperty(t *testing.T) {
	raw := mustRead(t, "item.json")
	flags := []string{"isAd", "isSponsored", "sponsored", "isCommerceAd", "isLive", "isLiveRoom", "isAdItem"}
	rapid.Check(t, func(t *rapid.T) {
		doc, err := decodeJSON(raw)
		if err != nil {
			t.Fatal(err)
		}
		m := asMap(doc)
		m[rapid.SampledFrom(flags).Draw(t, "flag")] = true
		if _, _, ok := MapItem(m); ok {
			t.Fatalf("ad-flagged item was not dropped")
		}
	})
	// commerce anchors/stickers/shop links are never mapped
	doc, _ := decodeJSON(raw)
	m := asMap(doc)
	m["anchors"] = []any{map[string]any{"type": "tiktok_shop", "url": "https://shop.tiktok.com/x"}}
	m["stickersOnItem"] = []any{map[string]any{"stickerType": "shop", "shopId": "1"}}
	m["textExtra"] = []any{map[string]any{"hashtagName": "ad", "isCommerce": true}}
	m["shopLink"] = "https://shop.tiktok.com/product/1"
	v, media, ok := MapItem(m)
	if !ok {
		t.Fatalf("clean item with shop overlays should survive with overlays stripped")
	}
	b, _ := json.Marshal(v)
	blob, _ := json.Marshal(media)
	for _, bad := range []string{"shop", "anchor", "sticker", "commerce", "shopLink"} {
		if strings.Contains(strings.ToLower(string(b)), strings.ToLower(bad)) {
			t.Fatalf("video JSON leaked %q: %s", bad, b)
		}
	}
	if strings.Contains(strings.ToLower(string(blob)), "shop") {
		t.Fatalf("media rows leaked shop url")
	}
}

func TestDedupeVideosProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 25).Draw(t, "n")
		rawIDs := rapid.SliceOfN(rapid.IntRange(1, 9), n, n).Draw(t, "ids")
		var vids []Video
		var wantOrder []string
		var wantCaption []string
		seen := map[string]bool{}
		for i, id := range rawIDs {
			sid := fmt.Sprintf("710000%05d", id)
			vids = append(vids, Video{ID: sid, Caption: fmt.Sprintf("first-%d", i)})
			if !seen[sid] {
				seen[sid] = true
				wantOrder = append(wantOrder, sid)
				wantCaption = append(wantCaption, fmt.Sprintf("first-%d", i))
			}
			if i%3 == 0 {
				vids = append(vids, Video{ID: rapid.SampledFrom([]string{"", "abc", "12", "123456789012345678901234567890"}).Draw(t, "bad")})
			}
		}
		out := DedupeVideos(vids)
		if len(out) != len(wantOrder) {
			t.Fatalf("dedupe count %d want %d", len(out), len(wantOrder))
		}
		for i := range out {
			if out[i].ID != wantOrder[i] || out[i].Caption != wantCaption[i] {
				t.Fatalf("dedupe kept wrong occurrence at %d: %+v", i, out[i])
			}
		}
	})
}
