package apple2

import (
	"encoding/binary"
	"fmt"
	"path"
	"strings"
)

// FileToAdd describes a file to write into an Apple II DOS 3.3 image.
type FileToAdd struct {
	Name string
	Data []byte
}

// CreateDOS33 creates a blank 140 KiB (35 tracks × 16 sectors) Apple DOS 3.3
// disk image in DOS sector order.
func CreateDOS33(volNum byte) []byte {
	const diskSize = 35 * 16 * 256 // 143,360 bytes
	if volNum == 0 {
		volNum = 254
	}
	data := make([]byte, diskSize)

	// VTOC at Track 17, Sector 0
	vtoc := data[17*16*256 : (17*16+1)*256]
	vtoc[0x01] = 17  // first catalog track
	vtoc[0x02] = 15  // first catalog sector
	vtoc[0x03] = 3   // DOS 3.3
	vtoc[0x06] = volNum
	vtoc[0x27] = 122 // max T/S pairs per sector
	vtoc[0x30] = 18  // last allocated track
	vtoc[0x31] = 1   // allocation direction
	vtoc[0x34] = 35  // tracks per disk
	vtoc[0x35] = 16  // sectors per track
	vtoc[0x36] = 0x00
	vtoc[0x37] = 0x01 // 256 bytes/sector

	// Mark tracks 1..16 and 18..34 as all free (0xFFFF); tracks 0 and 17 as used (0x0000).
	for t := 0; t < 35; t++ {
		off := 0x38 + t*4
		if t == 0 || t == 17 {
			vtoc[off] = 0x00
			vtoc[off+1] = 0x00
		} else {
			vtoc[off] = 0xFF
			vtoc[off+1] = 0xFF
		}
	}

	// Link catalog sectors: Track 17, Sector 15 -> 14 -> ... -> 1 -> 0
	for s := 15; s >= 1; s-- {
		sec := data[(17*16+s)*256 : (17*16+s+1)*256]
		if s > 1 {
			sec[1] = 17
			sec[2] = byte(s - 1)
		}
	}
	return data
}

func dos33IsFree(vtoc []byte, track, sector int) bool {
	off := 0x38 + track*4
	bm := (uint16(vtoc[off]) << 8) | uint16(vtoc[off+1])
	return (bm & (1 << uint(sector))) != 0
}

func dos33SetUsed(vtoc []byte, track, sector int) {
	off := 0x38 + track*4
	bm := (uint16(vtoc[off]) << 8) | uint16(vtoc[off+1])
	bm &^= 1 << uint(sector)
	vtoc[off] = byte(bm >> 8)
	vtoc[off+1] = byte(bm & 0xFF)
}

// AddFilesDOS33 adds files atomically to a 16-sector Apple DOS 3.3 image (DOS
// sector order). Files are stored as Binary ('B') with a 4-byte addr+len header.
func AddFilesDOS33(raw []byte, files []FileToAdd) ([]byte, error) {
	if len(raw) != 35*16*256 {
		return nil, fmt.Errorf("invalid DOS 3.3 disk size: %d bytes", len(raw))
	}
	if len(files) == 0 {
		return raw, nil
	}
	data := append([]byte(nil), raw...)
	vtoc := data[17*16*256 : (17*16+1)*256]

	freeSectors := 0
	for t := 0; t < 35; t++ {
		for s := 0; s < 16; s++ {
			if dos33IsFree(vtoc, t, s) {
				freeSectors++
			}
		}
	}

	// Calculate total sectors needed (data + T/S list sectors).
	needed := 0
	for _, f := range files {
		payloadLen := 4 + len(f.Data) // 4-byte Binary header (loadAddr + length)
		dataSecs := (payloadLen + 255) / 256
		tsSecs := (dataSecs + 121) / 122
		if tsSecs == 0 {
			tsSecs = 1
		}
		needed += dataSecs + tsSecs
	}
	if needed > freeSectors {
		return nil, fmt.Errorf("not enough space on DOS 3.3 disk: need %d sectors, only %d free", needed, freeSectors)
	}

	// Count available catalog slots.
	var freeSlots [][]byte
	curT, curS := int(vtoc[1]), int(vtoc[2])
	visited := make(map[[2]int]bool)
	for curT != 0 && !visited[[2]int{curT, curS}] {
		visited[[2]int{curT, curS}] = true
		sec := data[(curT*16+curS)*256 : (curT*16+curS+1)*256]
		for i := 0; i < 7; i++ {
			ent := sec[0x0B+i*35 : 0x0B+(i+1)*35]
			if ent[0] == 0x00 || ent[0] == 0xFF {
				freeSlots = append(freeSlots, ent)
			}
		}
		curT, curS = int(sec[1]), int(sec[2])
	}
	if len(files) > len(freeSlots) {
		return nil, fmt.Errorf("not enough catalog entries on DOS 3.3 disk: need %d, only %d free", len(files), len(freeSlots))
	}

	allocSector := func() (int, int, error) {
		for t := 18; t < 35; t++ {
			for s := 0; s < 16; s++ {
				if dos33IsFree(vtoc, t, s) {
					dos33SetUsed(vtoc, t, s)
					return t, s, nil
				}
			}
		}
		for t := 16; t >= 1; t-- {
			for s := 0; s < 16; s++ {
				if dos33IsFree(vtoc, t, s) {
					dos33SetUsed(vtoc, t, s)
					return t, s, nil
				}
			}
		}
		return 0, 0, fmt.Errorf("no free sectors on DOS 3.3 disk")
	}

	for idx, f := range files {
		name := strings.ToUpper(path.Base(strings.ReplaceAll(f.Name, "\\", "/")))
		if len(name) > 30 {
			name = name[:30]
		}
		// Prepend 4-byte Binary header (loadAddr=0x0800, length=len(f.Data)).
		payload := make([]byte, 4+len(f.Data))
		binary.LittleEndian.PutUint16(payload[0:2], 0x0800)
		binary.LittleEndian.PutUint16(payload[2:4], uint16(len(f.Data)))
		copy(payload[4:], f.Data)

		dataSecs := (len(payload) + 255) / 256
		var dataTS [][2]int
		for i := 0; i < dataSecs; i++ {
			t, s, err := allocSector()
			if err != nil {
				return nil, err
			}
			sec := data[(t*16+s)*256 : (t*16+s+1)*256]
			for j := range sec {
				sec[j] = 0
			}
			end := (i + 1) * 256
			if end > len(payload) {
				end = len(payload)
			}
			copy(sec, payload[i*256:end])
			dataTS = append(dataTS, [2]int{t, s})
		}

		// Allocate T/S list sector(s)
		tsCount := (len(dataTS) + 121) / 122
		if tsCount == 0 {
			tsCount = 1
		}
		var tsList [][2]int
		for i := 0; i < tsCount; i++ {
			t, s, err := allocSector()
			if err != nil {
				return nil, err
			}
			tsList = append(tsList, [2]int{t, s})
		}
		for i, ts := range tsList {
			sec := data[(ts[0]*16+ts[1])*256 : (ts[0]*16+ts[1]+1)*256]
			for j := range sec {
				sec[j] = 0
			}
			if i+1 < len(tsList) {
				sec[1] = byte(tsList[i+1][0])
				sec[2] = byte(tsList[i+1][1])
			}
			binary.LittleEndian.PutUint16(sec[5:7], uint16(i*122))
			start := i * 122
			end := start + 122
			if end > len(dataTS) {
				end = len(dataTS)
			}
			for j := start; j < end; j++ {
				off := 0x0C + (j-start)*2
				sec[off] = byte(dataTS[j][0])
				sec[off+1] = byte(dataTS[j][1])
			}
		}

		ent := freeSlots[idx]
		ent[0] = byte(tsList[0][0])
		ent[1] = byte(tsList[0][1])
		ent[2] = 0x04 // Binary ('B')
		for j := 3; j < 33; j++ {
			ent[j] = 0xA0 // high-ASCII space
		}
		for j := 0; j < len(name); j++ {
			ent[3+j] = name[j] | 0x80
		}
		binary.LittleEndian.PutUint16(ent[33:35], uint16(len(dataTS)+len(tsList)))
	}

	return data, nil
}
