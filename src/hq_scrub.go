package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// MP4 metadata scrub.
//
// A downloaded MP4 can carry a `udta` (user data) or `uuid` box with the recorder's
// location, device, encoder or a watermark payload. We drop those boxes before the file is
// PUT to the cold archive, so the permanent copy holds the drama and not the app that
// saved it.
//
// It is deliberately conservative: chunk offsets in `stbl` (stco/co64) point into the
// media data, so removing bytes in front of `mdat` would corrupt playback. The scrub only
// removes a box that starts after the last `mdat` box ends (typically `moov/udta` at the
// end of a faststart file). When that is not the case it removes nothing and reports 0:
// "where feasible" is a real rule, not a best effort that breaks a video.

// isMP4Content reports whether a fetched object is an MP4-shaped file worth scrubbing.
// The temp file has no useful extension, so the upstream content type is the main signal.
func isMP4Content(contentType, name string) bool {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if strings.Contains(ct, "mp4") || strings.Contains(ct, "quicktime") {
		return true
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp4", ".m4v", ".mov":
		return true
	}
	return false
}

// mp4Box is one box in the file: type, byte offset and total size including its header.
type mp4Box struct {
	typ   string
	start int64
	size  int64
	// header is the size of the box header (8 normally, 16 for a 64-bit size).
	header int64
}

// mp4Header reads one box header at off. It returns the box and the offset of its payload.
func mp4Header(r io.ReaderAt, off, end int64) (mp4Box, int64, error) {
	if end-off < 8 {
		return mp4Box{}, 0, io.ErrUnexpectedEOF
	}
	var hdr [8]byte
	if _, err := r.ReadAt(hdr[:], off); err != nil {
		return mp4Box{}, 0, err
	}
	size := int64(binary.BigEndian.Uint32(hdr[0:4]))
	typ := string(hdr[4:8])
	header := int64(8)
	switch size {
	case 1:
		// 64-bit size follows the type.
		var big [8]byte
		if _, err := r.ReadAt(big[:], off+8); err != nil {
			return mp4Box{}, 0, err
		}
		size = int64(binary.BigEndian.Uint64(big[:]))
		header = 16
	case 0:
		// Runs to the end of the file.
		size = end - off
	}
	if size < header || off+size > end {
		return mp4Box{}, 0, fmt.Errorf("mp4: bad box size %d at %d", size, off)
	}
	return mp4Box{typ: typ, start: off, size: size, header: header}, off + header, nil
}

// mp4Boxes walks the boxes in [start,end). Unknown boxes are kept and skipped by size.
func mp4Boxes(r io.ReaderAt, start, end int64) ([]mp4Box, error) {
	var out []mp4Box
	for off := start; off < end; {
		b, _, err := mp4Header(r, off, end)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
		off += b.size
	}
	return out, nil
}

// mp4Scrubbable reports whether a box type carries user metadata we remove.
func mp4Scrubbable(typ string) bool {
	return typ == "udta" || typ == "uuid"
}

// mp4Plan is what the scrub will remove, by parent.
type mp4Plan struct {
	size       int64
	top        []mp4Box
	removeTop  map[int64]bool
	moov       *mp4Box
	moovRemove []mp4Box
	removed    int64
}

// planMP4Scrub reads the box tree and decides. It removes top-level udta/uuid and a
// moov/udta (or moov/uuid), but only boxes that start after the last top-level mdat ends.
func planMP4Scrub(r io.ReaderAt, size int64) (mp4Plan, error) {
	plan := mp4Plan{size: size, removeTop: map[int64]bool{}}
	top, err := mp4Boxes(r, 0, size)
	if err != nil {
		return mp4Plan{}, err
	}
	if len(top) == 0 || top[0].typ != "ftyp" {
		first := ""
		if len(top) > 0 {
			first = top[0].typ
		}
		return mp4Plan{}, fmt.Errorf("not an mp4: first box is %q", first)
	}
	plan.top = top
	mdatEnd := int64(0)
	for _, b := range top {
		if b.typ == "mdat" && b.start+b.size > mdatEnd {
			mdatEnd = b.start + b.size
		}
	}
	for _, b := range top {
		if mp4Scrubbable(b.typ) && b.start >= mdatEnd {
			plan.removeTop[b.start] = true
			plan.removed += b.size
			continue
		}
		if b.typ != "moov" {
			continue
		}
		children, err := mp4Boxes(r, b.start+b.header, b.start+b.size)
		if err != nil {
			continue
		}
		m := b
		plan.moov = &m
		for _, c := range children {
			if mp4Scrubbable(c.typ) && c.start >= mdatEnd {
				plan.moovRemove = append(plan.moovRemove, c)
				plan.removed += c.size
			}
		}
	}
	return plan, nil
}

// patchedHeader returns the box header with a new size, keeping the original 32-bit or
// 64-bit form.
func patchedHeader(src io.ReaderAt, b mp4Box, newSize int64) ([]byte, error) {
	hdr := make([]byte, b.header)
	if _, err := src.ReadAt(hdr, b.start); err != nil {
		return nil, err
	}
	if b.header == 16 {
		binary.BigEndian.PutUint32(hdr[0:4], 1)
		binary.BigEndian.PutUint64(hdr[8:16], uint64(newSize))
	} else {
		binary.BigEndian.PutUint32(hdr[0:4], uint32(newSize))
	}
	return hdr, nil
}

// scrubMP4Metadata removes the metadata boxes from path in place and returns the number of
// bytes removed. It is a no-op (0, nil) for a file that is not an MP4 or has nothing safe
// to remove.
func scrubMP4Metadata(path string) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return 0, err
	}
	plan, err := planMP4Scrub(f, info.Size())
	f.Close()
	if err != nil {
		// Not an MP4 (or a damaged one): keep the bytes, this is not an error.
		return 0, nil
	}
	if plan.removed == 0 {
		return 0, nil
	}
	src, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer src.Close()
	tmp, err := os.CreateTemp(filepath.Dir(path), ".scrub-*")
	if err != nil {
		return 0, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	writeRange := func(start, end int64) error {
		if end <= start {
			return nil
		}
		_, err := io.Copy(tmp, io.NewSectionReader(src, start, end-start))
		return err
	}
	for _, b := range plan.top {
		if plan.removeTop[b.start] {
			continue
		}
		if plan.moov != nil && b.start == plan.moov.start && len(plan.moovRemove) > 0 {
			var drop int64
			for _, c := range plan.moovRemove {
				drop += c.size
			}
			hdr, err := patchedHeader(src, b, b.size-drop)
			if err != nil {
				tmp.Close()
				return 0, err
			}
			if _, err := tmp.Write(hdr); err != nil {
				tmp.Close()
				return 0, err
			}
			at := b.start + b.header
			for _, c := range plan.moovRemove {
				if err := writeRange(at, c.start); err != nil {
					tmp.Close()
					return 0, err
				}
				at = c.start + c.size
			}
			if err := writeRange(at, b.start+b.size); err != nil {
				tmp.Close()
				return 0, err
			}
			continue
		}
		if err := writeRange(b.start, b.start+b.size); err != nil {
			tmp.Close()
			return 0, err
		}
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return 0, err
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	if err := os.Chmod(tmpName, info.Mode().Perm()); err != nil {
		return 0, err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return 0, err
	}
	return plan.removed, nil
}
