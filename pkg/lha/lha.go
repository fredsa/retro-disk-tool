// Package lha parses and extracts LHA / LZH archives (Level 0, 1, and 2 headers)
// commonly used on Amiga and other retro platforms.
package lha

import (
	"encoding/binary"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/fredsa/retro-disk-tool/cmd/rdt/pkg/util"
)

// Entry represents a single file or directory in an LHA archive.
type Entry struct {
	Path       string
	IsDir      bool
	Method     string
	PackedSize uint32
	OrigSize   uint32
	ModTime    time.Time
	HasCRC     bool
	CRC16      uint16
	Level      byte
	OSID       byte
	dataOffset int
}

// Archive is a parsed LHA / LZH archive.
type Archive struct {
	Size    int64
	Entries []Entry
	data    []byte
}

func u16(b []byte, off int) uint16 { return binary.LittleEndian.Uint16(b[off : off+2]) }
func u32(b []byte, off int) uint32 { return binary.LittleEndian.Uint32(b[off : off+4]) }

func parseMSDOSDateTime(v uint32) time.Time {
	sec := int((v & 0x1F) * 2)
	min := int((v >> 5) & 0x3F)
	hour := int((v >> 11) & 0x1F)
	day := int((v >> 16) & 0x1F)
	month := int((v >> 21) & 0x0F)
	year := int((v>>25)&0x7F) + 1980
	if month < 1 || month > 12 || day < 1 || day > 31 {
		return time.Time{}
	}
	return time.Date(year, time.Month(month), day, hour, min, sec, 0, time.UTC)
}

func normalizeLHAPath(dir, name string) string {
	dir = strings.ReplaceAll(dir, "\xff", "/")
	dir = strings.ReplaceAll(dir, "\\", "/")
	name = strings.ReplaceAll(name, "\xff", "/")
	name = strings.ReplaceAll(name, "\\", "/")
	dir = strings.Trim(dir, "/")
	name = strings.Trim(name, "/")
	if dir != "" && name != "" {
		return dir + "/" + name
	}
	if dir != "" {
		return dir
	}
	return name
}

func isMethod(b []byte) bool {
	return len(b) == 5 && b[0] == '-' && b[4] == '-'
}

// Open parses an LHA/LZH archive.
func Open(r io.ReaderAt, size int64) (*Archive, error) {
	if size < 2 {
		return nil, fmt.Errorf("LHA archive too small: %d bytes", size)
	}
	raw := make([]byte, size)
	if _, err := r.ReadAt(raw, 0); err != nil {
		return nil, fmt.Errorf("failed to read LHA archive: %w", err)
	}

	arc := &Archive{Size: size, data: raw}
	off := 0
	for off < len(raw) {
		if raw[off] == 0x00 {
			// Standard EOF marker (0x00); remaining bytes may be zero padding.
			break
		}
		if off+21 > len(raw) {
			return nil, fmt.Errorf("truncated LHA header at offset %d", off)
		}
		method := string(raw[off+2 : off+7])
		if !isMethod(raw[off+2 : off+7]) {
			return nil, fmt.Errorf("invalid LHA compression method %q at offset %d", method, off)
		}

		level := raw[off+20]
		var e Entry
		e.Method = method
		e.Level = level

		switch level {
		case 0:
			hdrSize := int(raw[off])
			hdrSum := raw[off+1]
			totalHdr := hdrSize + 2
			if hdrSize < 22 || off+totalHdr > len(raw) {
				return nil, fmt.Errorf("invalid LHA level 0 header size %d at offset %d", hdrSize, off)
			}
			var sum byte
			for _, b := range raw[off+2 : off+totalHdr] {
				sum += b
			}
			if sum != hdrSum {
				return nil, fmt.Errorf("LHA level 0 header checksum mismatch at offset %d", off)
			}
			e.PackedSize = u32(raw, off+7)
			e.OrigSize = u32(raw, off+11)
			e.ModTime = parseMSDOSDateTime(u32(raw, off+15))
			nameLen := int(raw[off+21])
			if 22+nameLen > totalHdr {
				return nil, fmt.Errorf("invalid LHA level 0 filename length %d at offset %d", nameLen, off)
			}
			name := string(raw[off+22 : off+22+nameLen])
			e.Path = normalizeLHAPath("", name)
			if 22+nameLen+2 <= totalHdr {
				e.CRC16 = u16(raw, off+22+nameLen)
				e.HasCRC = true
			}
			e.dataOffset = off + totalHdr
			if e.dataOffset+int(e.PackedSize) > len(raw) {
				return nil, fmt.Errorf("truncated LHA data for %q at offset %d", e.Path, off)
			}
			off = e.dataOffset + int(e.PackedSize)

		case 1:
			hdrSize := int(raw[off])
			hdrSum := raw[off+1]
			baseHdr := hdrSize + 2
			if hdrSize < 25 || off+baseHdr > len(raw) {
				return nil, fmt.Errorf("invalid LHA level 1 header size %d at offset %d", hdrSize, off)
			}
			var sum byte
			for _, b := range raw[off+2 : off+baseHdr] {
				sum += b
			}
			if sum != hdrSum {
				return nil, fmt.Errorf("LHA level 1 header checksum mismatch at offset %d", off)
			}
			skipSize := u32(raw, off+7)
			e.OrigSize = u32(raw, off+11)
			e.ModTime = parseMSDOSDateTime(u32(raw, off+15))
			nameLen := int(raw[off+21])
			if 22+nameLen+5 > baseHdr {
				return nil, fmt.Errorf("invalid LHA level 1 filename length %d at offset %d", nameLen, off)
			}
			name := string(raw[off+22 : off+22+nameLen])
			e.CRC16 = u16(raw, off+22+nameLen)
			e.HasCRC = true
			e.OSID = raw[off+22+nameLen+2]
			nextExt := int(u16(raw, off+baseHdr-2))

			dirName := ""
			extPos := off + baseHdr
			extTotal := 0
			for nextExt > 0 {
				if nextExt < 3 || extPos+nextExt > len(raw) {
					return nil, fmt.Errorf("truncated LHA level 1 extended header at offset %d", extPos)
				}
				extType := raw[extPos]
				payload := raw[extPos+1 : extPos+nextExt-2]
				switch extType {
				case 0x01:
					name = string(payload)
				case 0x02:
					dirName = string(payload)
				case 0x54:
					if len(payload) >= 4 {
						e.ModTime = time.Unix(int64(u32(payload, 0)), 0).UTC()
					}
				}
				extTotal += nextExt
				extPos += nextExt
				nextExt = int(u16(raw, extPos-2))
			}
			if uint32(extTotal) > skipSize {
				return nil, fmt.Errorf("invalid LHA level 1 extended header size at offset %d", off)
			}
			e.PackedSize = skipSize - uint32(extTotal)
			e.Path = normalizeLHAPath(dirName, name)
			e.dataOffset = extPos
			if e.dataOffset+int(e.PackedSize) > len(raw) {
				return nil, fmt.Errorf("truncated LHA data for %q at offset %d", e.Path, off)
			}
			off = e.dataOffset + int(e.PackedSize)

		case 2:
			totalHdr := int(u16(raw, off))
			if totalHdr < 26 || off+totalHdr > len(raw) {
				return nil, fmt.Errorf("invalid LHA level 2 header size %d at offset %d", totalHdr, off)
			}
			e.PackedSize = u32(raw, off+7)
			e.OrigSize = u32(raw, off+11)
			e.ModTime = time.Unix(int64(u32(raw, off+15)), 0).UTC()
			e.CRC16 = u16(raw, off+21)
			e.HasCRC = true
			e.OSID = raw[off+23]

			name := ""
			dirName := ""
			nextExt := int(u16(raw, off+24))
			extPos := off + 26
			for nextExt > 0 {
				if nextExt < 3 || extPos+nextExt > off+totalHdr {
					return nil, fmt.Errorf("truncated LHA level 2 extended header at offset %d", extPos)
				}
				extType := raw[extPos]
				payload := raw[extPos+1 : extPos+nextExt-2]
				switch extType {
				case 0x01:
					name = string(payload)
				case 0x02:
					dirName = string(payload)
				case 0x54:
					if len(payload) >= 4 {
						e.ModTime = time.Unix(int64(u32(payload, 0)), 0).UTC()
					}
				}
				extPos += nextExt
				nextExt = int(u16(raw, extPos-2))
			}
			e.Path = normalizeLHAPath(dirName, name)
			e.dataOffset = off + totalHdr
			if e.dataOffset+int(e.PackedSize) > len(raw) {
				return nil, fmt.Errorf("truncated LHA data for %q at offset %d", e.Path, off)
			}
			off = e.dataOffset + int(e.PackedSize)

		default:
			return nil, fmt.Errorf("unsupported LHA header level %d at offset %d", level, off)
		}

		if e.Method == "-lhd-" {
			e.IsDir = true
		}
		arc.Entries = append(arc.Entries, e)
	}

	if len(arc.Entries) == 0 {
		return nil, fmt.Errorf("not a valid LHA archive: no entries found")
	}
	return arc, nil
}

// ListDir returns the direct children of dir ("" for root).
func (a *Archive) ListDir(dir string) ([]Entry, error) {
	dir = strings.Trim(strings.ReplaceAll(dir, "\\", "/"), "/")
	prefix := ""
	if dir != "" {
		prefix = dir + "/"
	}

	seenDirs := make(map[string]bool)
	var out []Entry
	foundDir := dir == ""

	for _, e := range a.Entries {
		if dir != "" && strings.EqualFold(e.Path, dir) && e.IsDir {
			foundDir = true
			continue
		}
		if prefix != "" {
			if len(e.Path) <= len(prefix) || !strings.EqualFold(e.Path[:len(prefix)], prefix) {
				continue
			}
			foundDir = true
		}
		rest := e.Path[len(prefix):]
		if idx := strings.IndexByte(rest, '/'); idx >= 0 {
			subDir := rest[:idx]
			key := strings.ToLower(subDir)
			if !seenDirs[key] {
				seenDirs[key] = true
				out = append(out, Entry{
					Path:  subDir,
					IsDir: true,
				})
			}
			continue
		}
		if e.IsDir {
			key := strings.ToLower(rest)
			if seenDirs[key] {
				continue
			}
			seenDirs[key] = true
		}
		child := e
		child.Path = rest
		out = append(out, child)
	}

	if !foundDir {
		return nil, fmt.Errorf("directory %q not found in LHA archive", dir)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Path) < strings.ToLower(out[j].Path)
	})
	return out, nil
}

// ReadFile extracts and decompresses the named file from the archive.
func (a *Archive) ReadFile(targetPath string) ([]byte, error) {
	target := strings.Trim(strings.ReplaceAll(targetPath, "\\", "/"), "/")
	for _, e := range a.Entries {
		if !e.IsDir && strings.EqualFold(e.Path, target) {
			packed := a.data[e.dataOffset : e.dataOffset+int(e.PackedSize)]
			var out []byte
			var err error
			switch e.Method {
			case "-lh0-":
				out = append([]byte(nil), packed...)
			case "-lh4-":
				out, err = decodeLH(packed, int(e.OrigSize), 12, 4)
			case "-lh5-":
				out, err = decodeLH(packed, int(e.OrigSize), 13, 4)
			case "-lh6-":
				out, err = decodeLH(packed, int(e.OrigSize), 15, 5)
			case "-lh7-":
				out, err = decodeLH(packed, int(e.OrigSize), 16, 5)
			default:
				return nil, fmt.Errorf("unsupported LHA compression method %q for %q", e.Method, e.Path)
			}
			if err != nil {
				return nil, fmt.Errorf("failed to decompress %q (%s): %w", e.Path, e.Method, err)
			}
			if e.HasCRC {
				if got := crc16IBM(out); got != e.CRC16 {
					return nil, fmt.Errorf("CRC16 mismatch for %q: expected 0x%04x, got 0x%04x", e.Path, e.CRC16, got)
				}
			}
			return out, nil
		}
	}
	return nil, fmt.Errorf("file %q not found in LHA archive", targetPath)
}

// Format describes the LHA archive format.
func (a *Archive) Format() *util.FormatInfo {
	platform := "Multi-platform"
	for _, e := range a.Entries {
		if e.OSID == 'A' {
			platform = "Amiga"
			break
		}
	}
	return &util.FormatInfo{
		Platform: platform,
		Image:    fmt.Sprintf("LHA (archive, %d entries)", len(a.Entries)),
	}
}

// Dump writes a detailed human-readable summary of the LHA archive.
func (a *Archive) Dump(w io.Writer) error {
	fmt.Fprintf(w, "LHA Archive Dump\n")
	fmt.Fprintf(w, "  Total size: %d bytes\n", a.Size)
	fmt.Fprintf(w, "  Entries (%d):\n", len(a.Entries))
	fmt.Fprintf(w, "    %-6s %3s %9s %9s  %-19s  %s\n", "Method", "Lvl", "Packed", "Original", "Modified", "Path")
	for _, e := range a.Entries {
		ts := "                   "
		if !e.ModTime.IsZero() {
			ts = e.ModTime.Format("2006-01-02 15:04:05")
		}
		name := e.Path
		if e.IsDir {
			name += "/"
		}
		fmt.Fprintf(w, "    %-6s %3d %9d %9d  %s  %s\n", e.Method, e.Level, e.PackedSize, e.OrigSize, ts, name)
	}
	return nil
}
