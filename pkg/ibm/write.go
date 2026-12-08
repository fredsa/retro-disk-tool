package ibm

import (
	"encoding/binary"
	"fmt"
	"path"
	"strings"
	"time"
)

// FileToAdd describes a file to write into an IBM PC FAT12 image.
type FileToAdd struct {
	Path    string
	Data    []byte
	ModTime time.Time
}

// CreateFAT12 creates a blank 1.44 MiB (1,474,560 bytes) FAT12 floppy image.
func CreateFAT12(label string) []byte {
	const (
		totalSectors = 2880
		sectorSize   = 512
	)
	data := make([]byte, totalSectors*sectorSize)

	// Boot sector BPB for 1.44 MiB 3.5" floppy
	data[0] = 0xEB
	data[1] = 0x3C
	data[2] = 0x90
	copy(data[3:11], "RDT     ")
	binary.LittleEndian.PutUint16(data[11:13], sectorSize) // bytes/sector
	data[13] = 1                                           // sectors/cluster
	binary.LittleEndian.PutUint16(data[14:16], 1)          // reserved sectors
	data[16] = 2                                           // num FATs
	binary.LittleEndian.PutUint16(data[17:19], 224)        // root entries
	binary.LittleEndian.PutUint16(data[19:21], totalSectors)
	data[21] = 0xF0                               // media descriptor
	binary.LittleEndian.PutUint16(data[22:24], 9) // sectors/FAT
	binary.LittleEndian.PutUint16(data[24:26], 18)
	binary.LittleEndian.PutUint16(data[26:28], 2)
	data[38] = 0x29 // extended boot signature
	if label == "" {
		label = "NO NAME"
	}
	label = strings.ToUpper(label)
	if len(label) > 11 {
		label = label[:11]
	}
	for i := 43; i < 54; i++ {
		data[i] = ' '
	}
	copy(data[43:54], label)
	copy(data[54:62], "FAT12   ")
	data[510] = 0x55
	data[511] = 0xAA

	// Initialize FAT1 (sector 1) and FAT2 (sector 10) with media descriptor F0 FF FF
	for _, fatSec := range []int{1, 10} {
		off := fatSec * sectorSize
		data[off] = 0xF0
		data[off+1] = 0xFF
		data[off+2] = 0xFF
	}
	return data
}

func fat12Get(fat []byte, cluster int) uint16 {
	off := cluster + cluster/2
	v := binary.LittleEndian.Uint16(fat[off : off+2])
	if cluster%2 == 1 {
		return v >> 4
	}
	return v & 0x0FFF
}

func fat12Set(fat []byte, cluster int, val uint16) {
	off := cluster + cluster/2
	v := binary.LittleEndian.Uint16(fat[off : off+2])
	if cluster%2 == 1 {
		v = (v & 0x000F) | ((val & 0x0FFF) << 4)
	} else {
		v = (v & 0xF000) | (val & 0x0FFF)
	}
	binary.LittleEndian.PutUint16(fat[off:off+2], v)
}

func fatFormat83(name string) [11]byte {
	upper := strings.ToUpper(name)
	var out [11]byte
	for i := range out {
		out[i] = ' '
	}
	stem, ext, hasExt := strings.Cut(upper, ".")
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

func encodeFATDateTime(t time.Time) (date, tm uint16) {
	if t.IsZero() {
		t = time.Now().UTC()
	}
	t = t.UTC()
	year := t.Year()
	if year < 1980 {
		year = 1980
	}
	date = uint16(((year - 1980) << 9) | (int(t.Month()) << 5) | t.Day())
	tm = uint16((t.Hour() << 11) | (t.Minute() << 5) | (t.Second() / 2))
	return date, tm
}

// AddFilesFAT12 adds files atomically to a 1.44 MiB FAT12 image, creating
// intermediate subdirectories as needed.
func AddFilesFAT12(raw []byte, files []FileToAdd) ([]byte, error) {
	const (
		sectorSize   = 512
		fat1Off      = 1 * sectorSize
		fat2Off      = 10 * sectorSize
		fatBytes     = 9 * sectorSize
		rootOff      = 19 * sectorSize
		rootEntries  = 224
		dataStartSec = 33
		maxCluster   = 2848 // clusters 2..2848
	)
	if len(raw) != 2880*sectorSize {
		return nil, fmt.Errorf("add is currently supported for 1.44 MiB FAT12 images (got %d bytes)", len(raw))
	}
	if len(files) == 0 {
		return raw, nil
	}
	data := append([]byte(nil), raw...)
	fat := data[fat1Off : fat1Off+fatBytes]

	freeClusters := 0
	for c := 2; c <= maxCluster; c++ {
		if fat12Get(fat, c) == 0 {
			freeClusters++
		}
	}

	// Pre-flight: count needed clusters (files + new subdirs).
	needed := 0
	plannedDirs := make(map[string]bool)
	for _, f := range files {
		p := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(f.Path, "\\", "/")), "/")
		if p == "" || p == "." {
			return nil, fmt.Errorf("invalid path %q", f.Path)
		}
		parts := strings.Split(p, "/")
		for i := 0; i < len(parts)-1; i++ {
			dk := strings.ToLower(strings.Join(parts[:i+1], "/"))
			if !plannedDirs[dk] {
				plannedDirs[dk] = true
				needed++ // conservative upper bound: 1 cluster per new dir
			}
		}
		needed += (len(f.Data) + sectorSize - 1) / sectorSize
	}
	if needed > freeClusters {
		return nil, fmt.Errorf("not enough space on FAT12 disk: need %d clusters, only %d free", needed, freeClusters)
	}

	clusterOff := func(c int) int {
		return (dataStartSec + c - 2) * sectorSize
	}
	allocCluster := func() (int, error) {
		for c := 2; c <= maxCluster; c++ {
			if fat12Get(fat, c) == 0 {
				fat12Set(fat, c, 0x0FFF)
				off := clusterOff(c)
				for i := off; i < off+sectorSize; i++ {
					data[i] = 0
				}
				return c, nil
			}
		}
		return 0, fmt.Errorf("no free clusters on FAT12 disk")
	}

	// dirEntries returns the slice of 32-byte entries for root (dirCluster==0) or a subdir cluster.
	findInDir := func(dirCluster int, name83 [11]byte) ([]byte, bool) {
		if dirCluster == 0 {
			for i := 0; i < rootEntries; i++ {
				ent := data[rootOff+i*32 : rootOff+(i+1)*32]
				if ent[0] == 0x00 {
					break
				}
				if ent[0] == 0xE5 {
					continue
				}
				if string(ent[0:11]) == string(name83[:]) {
					return ent, true
				}
			}
			return nil, false
		}
		off := clusterOff(dirCluster)
		for i := 0; i < sectorSize/32; i++ {
			ent := data[off+i*32 : off+(i+1)*32]
			if ent[0] == 0x00 {
				break
			}
			if ent[0] == 0xE5 {
				continue
			}
			if string(ent[0:11]) == string(name83[:]) {
				return ent, true
			}
		}
		return nil, false
	}

	allocDirSlot := func(dirCluster int) ([]byte, error) {
		if dirCluster == 0 {
			for i := 0; i < rootEntries; i++ {
				ent := data[rootOff+i*32 : rootOff+(i+1)*32]
				if ent[0] == 0x00 || ent[0] == 0xE5 {
					return ent, nil
				}
			}
			return nil, fmt.Errorf("root directory full")
		}
		off := clusterOff(dirCluster)
		for i := 0; i < sectorSize/32; i++ {
			ent := data[off+i*32 : off+(i+1)*32]
			if ent[0] == 0x00 || ent[0] == 0xE5 {
				return ent, nil
			}
		}
		return nil, fmt.Errorf("subdirectory full")
	}

	for _, f := range files {
		p := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(f.Path, "\\", "/")), "/")
		parts := strings.Split(p, "/")
		dDate, dTime := encodeFATDateTime(f.ModTime)

		curDir := 0
		for i := 0; i < len(parts)-1; i++ {
			n83 := fatFormat83(parts[i])
			if ent, ok := findInDir(curDir, n83); ok {
				curDir = int(binary.LittleEndian.Uint16(ent[26:28]))
				continue
			}
			subC, err := allocCluster()
			if err != nil {
				return nil, err
			}
			slot, err := allocDirSlot(curDir)
			if err != nil {
				return nil, err
			}
			copy(slot[0:11], n83[:])
			slot[11] = 0x10 // directory
			binary.LittleEndian.PutUint16(slot[22:24], dTime)
			binary.LittleEndian.PutUint16(slot[24:26], dDate)
			binary.LittleEndian.PutUint16(slot[26:28], uint16(subC))

			// Write "." and ".." entries in new subdirectory cluster.
			subOff := clusterOff(subC)
			copy(data[subOff:subOff+11], ".          ")
			data[subOff+11] = 0x10
			binary.LittleEndian.PutUint16(data[subOff+26:subOff+28], uint16(subC))
			copy(data[subOff+32:subOff+43], "..         ")
			data[subOff+43] = 0x10
			binary.LittleEndian.PutUint16(data[subOff+58:subOff+60], uint16(curDir))
			curDir = subC
		}

		// Allocate clusters for file data.
		var chain []int
		for off := 0; off < len(f.Data); off += sectorSize {
			c, err := allocCluster()
			if err != nil {
				return nil, err
			}
			chain = append(chain, c)
		}
		for i, c := range chain {
			if i+1 < len(chain) {
				fat12Set(fat, c, uint16(chain[i+1]))
			}
			end := (i + 1) * sectorSize
			if end > len(f.Data) {
				end = len(f.Data)
			}
			copy(data[clusterOff(c):], f.Data[i*sectorSize:end])
		}

		slot, err := allocDirSlot(curDir)
		if err != nil {
			return nil, err
		}
		n83 := fatFormat83(parts[len(parts)-1])
		copy(slot[0:11], n83[:])
		slot[11] = 0x20 // archive
		binary.LittleEndian.PutUint16(slot[22:24], dTime)
		binary.LittleEndian.PutUint16(slot[24:26], dDate)
		if len(chain) > 0 {
			binary.LittleEndian.PutUint16(slot[26:28], uint16(chain[0]))
		}
		binary.LittleEndian.PutUint32(slot[28:32], uint32(len(f.Data)))
	}

	// Sync FAT2 from FAT1.
	copy(data[fat2Off:fat2Off+fatBytes], fat)
	return data, nil
}
