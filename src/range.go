package main

import (
	"strconv"
	"strings"
)

// ByteRange is a parsed, syntactically valid HTTP byte-range spec.
type ByteRange struct {
	Start, End, SuffixLen int64
	HasEnd, Suffix, Open  bool
}

// ParseRangeHeader parses an HTTP Range header; ok=false means malformed or non-bytes (ignore per RFC 9110).
func ParseRangeHeader(header string) ([]ByteRange, bool) {
	h := strings.TrimSpace(header)
	if len(h) < 6 || !strings.EqualFold(h[:6], "bytes=") {
		return nil, false
	}
	specs := strings.Split(strings.TrimSpace(h[6:]), ",")
	if len(specs) == 0 || len(specs) > 16 {
		return nil, false
	}
	var out []ByteRange
	for _, spec := range specs {
		s := strings.TrimSpace(spec)
		a, b, cut := strings.Cut(s, "-")
		if !cut {
			return nil, false
		}
		a, b = strings.TrimSpace(a), strings.TrimSpace(b)
		switch {
		case a == "" && b == "":
			return nil, false
		case a == "":
			n, err := strconv.ParseInt(b, 10, 64)
			if err != nil || n <= 0 {
				return nil, false
			}
			out = append(out, ByteRange{Suffix: true, SuffixLen: n})
		case b == "":
			n, err := strconv.ParseInt(a, 10, 64)
			if err != nil || n < 0 {
				return nil, false
			}
			out = append(out, ByteRange{Start: n, Open: true})
		default:
			n1, e1 := strconv.ParseInt(a, 10, 64)
			n2, e2 := strconv.ParseInt(b, 10, 64)
			if e1 != nil || e2 != nil || n1 < 0 || n2 < n1 {
				return nil, false
			}
			out = append(out, ByteRange{Start: n1, End: n2, HasEnd: true})
		}
	}
	return out, true
}

// ResolveRange resolves a parsed range against a representation size; satisfiable=false means 416.
func ResolveRange(br ByteRange, size int64) (start, end int64, satisfiable bool) {
	if size <= 0 {
		return 0, 0, false
	}
	switch {
	case br.Suffix:
		if br.SuffixLen <= 0 {
			return 0, 0, false
		}
		if br.SuffixLen >= size {
			return 0, size - 1, true
		}
		return size - br.SuffixLen, size - 1, true
	case br.Open:
		if br.Start < 0 || br.Start >= size {
			return 0, 0, false
		}
		return br.Start, size - 1, true
	case br.HasEnd && br.Start >= 0 && br.Start < size && br.End >= br.Start:
		if br.End >= size {
			br.End = size - 1
		}
		return br.Start, br.End, true
	}
	return 0, 0, false
}

type RangeDecision struct {
	Forward string
	Full    bool
}

// DecideRange forwards one valid range zero-copy; multi/malformed ranges fall back to full 200.
func DecideRange(header string) RangeDecision {
	h := strings.TrimSpace(header)
	if h == "" {
		return RangeDecision{}
	}
	if ranges, ok := ParseRangeHeader(h); !ok || len(ranges) != 1 {
		return RangeDecision{Full: true}
	}
	return RangeDecision{Forward: h}
}
