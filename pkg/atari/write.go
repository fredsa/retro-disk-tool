package atari

import (
	"encoding/binary"
	"fmt"
	"path"
	"strings"
)

// FileToAdd describes a file to write into an Atari 8-bit ATR image.
type FileToAdd struct {
	Name string
	Data []byte
}

// CreateATR creates a blank 90 KiB single-density Atari DOS 2.0/2.5 ATR image
// (16-byte ATR header + 720 × 128-byte sectors = 92,176 bytes).
func CreateATR() []byte {
	const (
		hdrSize    = 16
		secSize    = 128
		numSectors = 720
	)
	data := make([]byte, hdrSize+numSectors*secSize)
	// ATR header: magic $0296, paragraphs = (720*128)/16 = 5760, secSize = 128
	data[0] = 0x96
	data[1] = 0x02
	binary.LittleEndian.PutUint16(data[2:4], uint16((numSectors*secSize)/16))
	binary.LittleEndian.PutUint16(data[4:6], secSize)

	// VTOC at sector 360 (1-indexed -> offset 16 + 359*128)
	vtoc := data[hdrSize+359*secSize : hdrSize+360*secSize]
	vtoc[0] = 2 // DOS 2.0
	binary.LittleEndian.PutUint16(vtoc[1:3], 707)
	binary.LittleEndian.PutUint16(vtoc[3:5], 707) // free sectors

	// Mark sectors 4..359 and 369..719 as free (bit = 1, MSB first per byte).
	for s := 4; s <= 719; s++ {
		if s >= 360 && s <= 368 {
			continue
		}
		vtoc[10+s/8] |= 1 << uint(7-(s%8))
	}
	return data
}

func atrFormat83(name string) [11]byte {
	base := strings.ToUpper(path.Base(strings.ReplaceAll(name, "\\", "/")))
	var out [11]byte
	for i := range out {
		out[i] = ' '
	}
	stem, ext, hasExt := strings.Cut(base, ".")
	if len(stem) > 8 {
		stem = stem[:8]
	}
	copy(out[0:8], stem)
	if hasExt {
		if len(ext) > 3 {
			ext = ext[:3]
		}
		copy(out[8:11], ext)
	}
	return out
}

// AddFilesATR adds files atomically to a 90 KiB single-density ATR image.
func AddFilesATR(raw []byte, files []FileToAdd) ([]byte, error) {
	const (
		hdrSize = 16
		secSize = 128
	)
	if len(raw) < hdrSize+720*secSize || raw[0] != 0x96 || raw[1] != 0x02 {
		return nil, fmt.Errorf("invalid single-density ATR image")
	}
	if len(files) == 0 {
		return raw, nil
	}
	data := append([]byte(nil), raw...)
	vtoc := data[hdrSize+359*secSize : hdrSize+360*secSize]

	isFree := func(s int) bool {
		return (vtoc[10+s/8] & (1 << uint(7-(s%8)))) != 0
	}
	setUsed := func(s int) {
		if isFree(s) {
			vtoc[10+s/8] &^= 1 << uint(7-(s%8))
			free := binary.LittleEndian.Uint16(vtoc[3:5])
			if free > 0 {
				binary.LittleEndian.PutUint16(vtoc[3:5], free-1)
			}
		}
	}

	freeCount := 0
	for s := 4; s <= 719; s++ {
		if isFree(s) {
			freeCount++
		}
	}
	needed := 0
	for _, f := range files {
		secs := (len(f.Data) + 124) / 125
		if secs == 0 {
			secs = 1
		}
		needed += secs
	}
	if needed > freeCount {
		return nil, fmt.Errorf("not enough space on ATR disk: need %d sectors, only %d free", needed, freeCount)
	}

	// Find free directory slots (sectors 361..368, 8 × 16-byte entries per sector = 64 max).
	var freeSlots []struct {
		idx int
		ent []byte
	}
	for i := 0; i < 64; i++ {
		secNum := 361 + i/8
		off := hdrSize + (secNum-1)*secSize + (i%8)*16
		ent := data[off : off+16]
		if ent[0] == 0x00 || (ent[0]&0x80) != 0 {
			freeSlots = append(freeSlots, struct {
				idx int
				ent []byte
			}{i, ent})
		}
	}
	if len(files) > len(freeSlots) {
		return nil, fmt.Errorf("not enough directory entries on ATR disk: need %d, only %d free", len(files), len(freeSlots))
	}

	allocSec := func() (int, error) {
		for s := 4; s <= 719; s++ {
			if isFree(s) {
				setUsed(s)
				return s, nil
			}
		}
		return 0, fmt.Errorf("no free sectors on ATR disk")
	}

	for i, f := range files {
		slot := freeSlots[i]
		secsNeeded := (len(f.Data) + 124) / 125
		if secsNeeded == 0 {
			secsNeeded = 1
		}
		var chain []int
		for j := 0; j < secsNeeded; j++ {
			s, err := allocSec()
			if err != nil {
				return nil, err
			}
			chain = append(chain, s)
		}
		for j, s := range chain {
			sec := data[hdrSize+(s-1)*secSize : hdrSize+s*secSize]
			for k := range sec {
				sec[k] = 0
			}
			start := j * 125
			end := start + 125
			if end > len(f.Data) {
				end = len(f.Data)
			}
			var part []byte
			if start < len(f.Data) {
				part = f.Data[start:end]
			}
			copy(sec[0:125], part)
			nextSec := 0
			if j+1 < len(chain) {
				nextSec = chain[j+1]
			}
			sec[125] = byte((slot.idx << 2) | ((nextSec >> 8) & 0x03))
			sec[126] = byte(nextSec & 0xFF)
			sec[127] = byte(len(part))
		}

		ent := slot.ent
		ent[0] = 0x42 // in use, DOS 2
		binary.LittleEndian.PutUint16(ent[1:3], uint16(len(chain)))
		binary.LittleEndian.PutUint16(ent[3:5], uint16(chain[0]))
		name83 := atrFormat83(f.Name)
		copy(ent[5:16], name83[:])
	}

	return data, nil
}
