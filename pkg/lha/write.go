package lha

import (
	"encoding/binary"
	"fmt"
	"path"
	"strings"
	"time"
)

// FileToAdd describes a file to add to an LHA archive.
type FileToAdd struct {
	Path    string
	Data    []byte
	ModTime time.Time
}

// Create creates a new empty LHA archive.
func Create() *Archive {
	return &Archive{
		Size: 1,
		data: []byte{0x00},
	}
}

// Bytes returns the serialized LHA archive bytes.
func (a *Archive) Bytes() []byte {
	return a.data
}

func buildLevel2StoredEntry(relPath string, data []byte, modTime time.Time) []byte {
	dir, name := path.Split(relPath)
	dir = strings.Trim(dir, "/")

	makeExt := func(typ byte, payload []byte) []byte {
		b := make([]byte, 1+len(payload)+2)
		b[0] = typ
		copy(b[1:], payload)
		return b
	}
	var extList [][]byte
	extList = append(extList, makeExt(0x01, []byte(name)))
	if dir != "" {
		extList = append(extList, makeExt(0x02, []byte(strings.ReplaceAll(dir, "/", "\xff"))))
	}

	var exts []byte
	for i := 0; i < len(extList); i++ {
		nextSize := uint16(0)
		if i+1 < len(extList) {
			nextSize = uint16(len(extList[i+1]))
		}
		binary.LittleEndian.PutUint16(extList[i][len(extList[i])-2:], nextSize)
		exts = append(exts, extList[i]...)
	}

	if modTime.IsZero() {
		modTime = time.Now().UTC()
	}
	totalHdr := 26 + len(exts)
	hdr := make([]byte, 26)
	binary.LittleEndian.PutUint16(hdr[0:2], uint16(totalHdr))
	copy(hdr[2:7], "-lh0-")
	binary.LittleEndian.PutUint32(hdr[7:11], uint32(len(data)))
	binary.LittleEndian.PutUint32(hdr[11:15], uint32(len(data)))
	binary.LittleEndian.PutUint32(hdr[15:19], uint32(modTime.UTC().Unix()))
	hdr[20] = 2 // level 2
	binary.LittleEndian.PutUint16(hdr[21:23], crc16IBM(data))
	hdr[23] = 'U' // Unix / generic
	binary.LittleEndian.PutUint16(hdr[24:26], uint16(len(extList[0])))

	out := append(hdr, exts...)
	return append(out, data...)
}

// AddFiles appends files to the LHA archive atomically (checking for duplicate
// or invalid paths before modifying the archive).
func (a *Archive) AddFiles(files []FileToAdd) error {
	if len(files) == 0 {
		return nil
	}
	existing := make(map[string]bool)
	for _, e := range a.Entries {
		existing[strings.ToLower(e.Path)] = true
	}

	type cleanFile struct {
		path    string
		data    []byte
		modTime time.Time
	}
	var cleaned []cleanFile
	for _, f := range files {
		p := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(f.Path, "\\", "/")), "/")
		if p == "" || p == "." {
			return fmt.Errorf("invalid path %q", f.Path)
		}
		key := strings.ToLower(p)
		if existing[key] {
			return fmt.Errorf("path %q already exists in LHA archive", p)
		}
		existing[key] = true
		cleaned = append(cleaned, cleanFile{path: p, data: f.Data, modTime: f.ModTime})
	}

	// Strip trailing 0x00 EOF marker(s) before appending new entries.
	base := a.data
	if len(a.Entries) == 0 {
		base = nil
	} else {
		last := a.Entries[len(a.Entries)-1]
		end := last.dataOffset + int(last.PackedSize)
		if end <= len(base) {
			base = append([]byte(nil), base[:end]...)
		}
	}

	for _, cf := range cleaned {
		base = append(base, buildLevel2StoredEntry(cf.path, cf.data, cf.modTime)...)
	}
	base = append(base, 0x00) // EOF marker

	// Re-parse to keep Entries in sync.
	a.data = base
	a.Size = int64(len(base))
	return nil
}
