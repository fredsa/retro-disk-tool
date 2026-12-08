package c64

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"path"
	"strings"
)

// FileToAdd describes a file to write into a C64 D64 or T64 image.
type FileToAdd struct {
	Name string
	Data []byte
}

// CreateD64 creates a new blank 35-track 1541 D64 disk image (174,848 bytes).
func CreateD64(diskName, diskID string) []byte {
	const d64Size = 174848
	data := make([]byte, d64Size)
	if diskName == "" {
		diskName = "EMPTY"
	}
	diskName = strings.ToUpper(diskName)
	if len(diskName) > 16 {
		diskName = diskName[:16]
	}
	if len(diskID) < 2 {
		diskID = "01"
	}

	// Track 18, Sector 0 = BAM (sector offset 357 * 256)
	bamOff := d64SectorOffset(18, 0)
	bam := data[bamOff : bamOff+256]
	bam[0] = 18   // first directory track
	bam[1] = 1    // first directory sector
	bam[2] = 0x41 // DOS version 'A'
	bam[3] = 0x00

	// Mark all sectors on tracks 1..35 as free, except track 18 sectors 0 and 1.
	for t := 1; t <= 35; t++ {
		spt := d64SPT(t)
		off := 4 + (t-1)*4
		free := spt
		var mask uint32 = (1 << uint(spt)) - 1
		if t == 18 {
			mask &^= (1 << 0) | (1 << 1)
			free -= 2
		}
		bam[off] = byte(free)
		bam[off+1] = byte(mask & 0xFF)
		bam[off+2] = byte((mask >> 8) & 0xFF)
		bam[off+3] = byte((mask >> 16) & 0xFF)
	}

	// Disk name (0x90..0x9F), shifted spaces (0xA0)
	for i := 0x90; i <= 0xAA; i++ {
		bam[i] = 0xA0
	}
	copy(bam[0x90:], diskName)
	bam[0xA2] = diskID[0]
	bam[0xA3] = diskID[1]
	bam[0xA5] = '2'
	bam[0xA6] = 'A'

	// Track 18, Sector 1 = first directory sector (next track=0, next sector=0xFF)
	dirOff := d64SectorOffset(18, 1)
	data[dirOff] = 0x00
	data[dirOff+1] = 0xFF
	return data
}

func d64SectorOffset(track, sector int) int {
	off := 0
	for t := 1; t < track; t++ {
		off += d64SPT(t)
	}
	return (off + sector) * 256
}

func d64IsFree(bam []byte, track, sector int) bool {
	off := 4 + (track-1)*4
	mask := uint32(bam[off+1]) | uint32(bam[off+2])<<8 | uint32(bam[off+3])<<16
	return (mask & (1 << uint(sector))) != 0
}

func d64SetUsed(bam []byte, track, sector int) {
	off := 4 + (track-1)*4
	mask := uint32(bam[off+1]) | uint32(bam[off+2])<<8 | uint32(bam[off+3])<<16
	if (mask & (1 << uint(sector))) != 0 {
		mask &^= 1 << uint(sector)
		bam[off]--
		bam[off+1] = byte(mask & 0xFF)
		bam[off+2] = byte((mask >> 8) & 0xFF)
		bam[off+3] = byte((mask >> 16) & 0xFF)
	}
}

// AddFilesD64 adds files atomically to a 35-track D64 image. If there is not
// enough space or directory slots, it returns an error without modifying data.
func AddFilesD64(raw []byte, files []FileToAdd) ([]byte, error) {
	if len(raw) < 174848 {
		return nil, fmt.Errorf("invalid D64 image size %d", len(raw))
	}
	if len(files) == 0 {
		return raw, nil
	}
	data := append([]byte(nil), raw...)
	bam := data[d64SectorOffset(18, 0) : d64SectorOffset(18, 0)+256]

	// Count free data sectors (tracks 1..17, 19..35).
	freeData := 0
	for t := 1; t <= 35; t++ {
		if t == 18 {
			continue
		}
		freeData += int(bam[4+(t-1)*4])
	}

	// Count total needed data sectors.
	neededSectors := 0
	for _, f := range files {
		name := strings.ToUpper(path.Base(strings.ReplaceAll(f.Name, "\\", "/")))
		if name == "" || name == "." {
			return nil, fmt.Errorf("invalid filename %q", f.Name)
		}
		secs := (len(f.Data) + 253) / 254
		if secs == 0 {
			secs = 1
		}
		neededSectors += secs
	}
	if neededSectors > freeData {
		return nil, fmt.Errorf("not enough space on D64 disk: need %d sectors, only %d free", neededSectors, freeData)
	}

	// Check directory capacity (max 144 entries across track 18 sectors 1..18).
	usedDirEntries := 0
	curT, curS := int(bam[0]), int(bam[1])
	var dirChain [][2]int
	visited := make(map[[2]int]bool)
	for curT != 0 && !visited[[2]int{curT, curS}] {
		visited[[2]int{curT, curS}] = true
		dirChain = append(dirChain, [2]int{curT, curS})
		sec := data[d64SectorOffset(curT, curS) : d64SectorOffset(curT, curS)+256]
		for i := 0; i < 8; i++ {
			if sec[i*32+2] != 0x00 {
				usedDirEntries++
			}
		}
		curT, curS = int(sec[0]), int(sec[1])
	}
	if usedDirEntries+len(files) > 144 {
		return nil, fmt.Errorf("not enough directory entries on D64 disk (max 144)")
	}

	allocDataSector := func() (int, int, error) {
		// Allocate outward from track 18 (17, 19, 16, 20, ...)
		for dist := 1; dist <= 17; dist++ {
			for _, t := range []int{18 - dist, 18 + dist} {
				if t < 1 || t > 35 {
					continue
				}
				spt := d64SPT(t)
				for s := 0; s < spt; s++ {
					if d64IsFree(bam, t, s) {
						d64SetUsed(bam, t, s)
						return t, s, nil
					}
				}
			}
		}
		return 0, 0, fmt.Errorf("no free data sectors on D64")
	}

	findOrAllocDirSlot := func() ([]byte, error) {
		for _, ds := range dirChain {
			sec := data[d64SectorOffset(ds[0], ds[1]) : d64SectorOffset(ds[0], ds[1])+256]
			for i := 0; i < 8; i++ {
				if sec[i*32+2] == 0x00 {
					return sec[i*32 : (i+1)*32], nil
				}
			}
		}
		// Allocate a new directory sector on track 18.
		for s := 1; s < d64SPT(18); s++ {
			if d64IsFree(bam, 18, s) {
				d64SetUsed(bam, 18, s)
				last := dirChain[len(dirChain)-1]
				lastSec := data[d64SectorOffset(last[0], last[1]) : d64SectorOffset(last[0], last[1])+256]
				lastSec[0] = 18
				lastSec[1] = byte(s)
				newSec := data[d64SectorOffset(18, s) : d64SectorOffset(18, s)+256]
				for i := range newSec {
					newSec[i] = 0
				}
				newSec[0] = 0x00
				newSec[1] = 0xFF
				dirChain = append(dirChain, [2]int{18, s})
				return newSec[0:32], nil
			}
		}
		return nil, fmt.Errorf("no free directory sectors on D64 track 18")
	}

	for _, f := range files {
		name := strings.ToUpper(path.Base(strings.ReplaceAll(f.Name, "\\", "/")))
		if len(name) > 16 {
			name = name[:16]
		}
		secsNeeded := (len(f.Data) + 253) / 254
		if secsNeeded == 0 {
			secsNeeded = 1
		}
		var chain [][2]int
		for i := 0; i < secsNeeded; i++ {
			t, s, err := allocDataSector()
			if err != nil {
				return nil, err
			}
			chain = append(chain, [2]int{t, s})
		}
		for i, ts := range chain {
			sec := data[d64SectorOffset(ts[0], ts[1]) : d64SectorOffset(ts[0], ts[1])+256]
			for j := range sec {
				sec[j] = 0
			}
			start := i * 254
			end := start + 254
			if end > len(f.Data) {
				end = len(f.Data)
			}
			var part []byte
			if start < len(f.Data) {
				part = f.Data[start:end]
			}
			copy(sec[2:], part)
			if i+1 < len(chain) {
				sec[0] = byte(chain[i+1][0])
				sec[1] = byte(chain[i+1][1])
			} else {
				sec[0] = 0x00
				sec[1] = byte(len(part) + 1)
			}
		}

		slot, err := findOrAllocDirSlot()
		if err != nil {
			return nil, err
		}
		slot[2] = 0x82 // closed PRG
		slot[3] = byte(chain[0][0])
		slot[4] = byte(chain[0][1])
		for i := 5; i < 21; i++ {
			slot[i] = 0xA0
		}
		copy(slot[5:], name)
		binary.LittleEndian.PutUint16(slot[30:32], uint16(len(chain)))
	}

	return data, nil
}

// CreateT64 creates a new T64 tape archive containing the given files.
func CreateT64(tapeName string, files []FileToAdd) []byte {
	if tapeName == "" {
		tapeName = "T64 TAPE"
	}
	tapeName = strings.ToUpper(tapeName)
	if len(tapeName) > 24 {
		tapeName = tapeName[:24]
	}
	maxEntries := len(files)
	if maxEntries < 1 {
		maxEntries = 1
	}

	hdr := make([]byte, 64)
	copy(hdr[0:32], "C64 tape image file")
	binary.LittleEndian.PutUint16(hdr[32:34], 0x0100) // version 1.0
	binary.LittleEndian.PutUint16(hdr[34:36], uint16(maxEntries))
	binary.LittleEndian.PutUint16(hdr[36:38], uint16(len(files)))
	for i := 40; i < 64; i++ {
		hdr[i] = ' '
	}
	copy(hdr[40:64], tapeName)

	dir := make([]byte, maxEntries*32)
	var payload bytes.Buffer
	dataBase := uint32(64 + len(dir))

	for i, f := range files {
		name := strings.ToUpper(path.Base(strings.ReplaceAll(f.Name, "\\", "/")))
		if len(name) > 16 {
			name = name[:16]
		}
		loadAddr := uint16(0x0801)
		body := f.Data
		if len(f.Data) >= 2 {
			loadAddr = binary.LittleEndian.Uint16(f.Data[:2])
			body = f.Data[2:]
		}
		ent := dir[i*32 : (i+1)*32]
		ent[0] = 1 // normal tape file
		ent[1] = 0x82
		binary.LittleEndian.PutUint16(ent[2:4], loadAddr)
		binary.LittleEndian.PutUint16(ent[4:6], loadAddr+uint16(len(body)))
		binary.LittleEndian.PutUint32(ent[8:12], dataBase+uint32(payload.Len()))
		for j := 16; j < 32; j++ {
			ent[j] = ' '
		}
		copy(ent[16:32], name)
		payload.Write(body)
	}

	out := append(hdr, dir...)
	return append(out, payload.Bytes()...)
}

// AddFilesT64 appends files to an existing T64 archive.
func AddFilesT64(raw []byte, files []FileToAdd) ([]byte, error) {
	t, err := OpenT64(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, err
	}
	entries, err := t.List()
	if err != nil {
		return nil, err
	}
	var all []FileToAdd
	for _, e := range entries {
		d, err := t.ReadFile(e.Name)
		if err != nil {
			return nil, err
		}
		all = append(all, FileToAdd{Name: e.Name, Data: d})
	}
	all = append(all, files...)
	return CreateT64(t.tapeName, all), nil
}
