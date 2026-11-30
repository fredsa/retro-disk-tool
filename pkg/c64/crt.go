package c64

import (
	"encoding/binary"
	"fmt"
	"github.com/fredsa/retro-disk-tool/cmd/rdt/pkg/util"
	"io"
	"path/filepath"
	"strings"
)

type CRTChip struct {
	Bank       uint16
	LoadAddr   uint16
	RomSize    uint16
	ChipType   uint16
	DataOffset int
}

const (
	cartTypeEasyFlash = 32
	easyFSEntrySize   = 24
	easyFSMaxEntries  = 256
	easyFSFlagHidden  = 0x80
)

// EasyFSEntry represents one file entry in an EasyFlash EasyFS directory
// (stored in Bank 0 at $A000, 24 bytes per entry).
type EasyFSEntry struct {
	Name   string
	Flags  byte
	Bank   byte
	Offset uint16
	Size   uint32
}

type CRTFile struct {
	filename      string
	headerSize    uint32
	version       string
	cartridgeType uint16
	exrom         byte
	game          byte
	cartridgeName string
	chips         []CRTChip
	easyFS        []EasyFSEntry
	totalSize     int64
	data          []byte
}

func decodeEasyFSName(raw []byte) (string, bool) {
	end := len(raw)
	for end > 0 && raw[end-1] == 0x00 {
		end--
	}
	for end > 0 && raw[end-1] == ' ' {
		end--
	}
	if end == 0 {
		return "", false
	}
	var b strings.Builder
	b.Grow(end)
	for _, ch := range raw[:end] {
		switch {
		case ch >= 'A' && ch <= 'Z':
			b.WriteByte(ch + ('a' - 'A'))
		case ch >= 'a' && ch <= 'z':
			b.WriteByte(ch - ('a' - 'A'))
		case ch >= 0xC1 && ch <= 0xDA:
			b.WriteByte(ch - 0xC1 + 'A')
		case ch >= 0x20 && ch <= 0x7E:
			b.WriteByte(ch)
		default:
			return "", false
		}
	}
	return b.String(), true
}

// parseEasyFS detects and parses an EasyFS directory in Bank 0 $A000 of an
// EasyFlash (hardware type 32) cartridge.
func parseEasyFS(cartType uint16, chips []CRTChip, data []byte) []EasyFSEntry {
	if cartType != cartTypeEasyFlash {
		return nil
	}
	var dir []byte
	for _, ch := range chips {
		if ch.Bank == 0 && ch.LoadAddr == 0xA000 && ch.RomSize >= easyFSMaxEntries*easyFSEntrySize {
			if ch.DataOffset+int(ch.RomSize) <= len(data) {
				dir = data[ch.DataOffset : ch.DataOffset+int(ch.RomSize)]
				break
			}
		}
	}
	if dir == nil {
		return nil
	}

	var entries []EasyFSEntry
	terminated := false
	for i := 0; i < easyFSMaxEntries; i++ {
		ent := dir[i*easyFSEntrySize : (i+1)*easyFSEntrySize]
		flags := ent[16]
		if flags == 0xFF {
			terminated = true
			break
		}
		if flags == 0x00 || ent[17] >= 64 || ent[18] != 0x00 {
			return nil
		}
		size := uint32(ent[21]) | uint32(ent[22])<<8 | uint32(ent[23])<<16
		if size > 1024*1024 {
			return nil
		}
		name, ok := decodeEasyFSName(ent[:16])
		if !ok {
			return nil
		}
		entries = append(entries, EasyFSEntry{
			Name:   name,
			Flags:  flags,
			Bank:   ent[17],
			Offset: binary.LittleEndian.Uint16(ent[19:21]),
			Size:   size,
		})
	}
	if !terminated || len(entries) == 0 {
		return nil
	}
	return entries
}

func OpenCRT(filename string, r io.ReaderAt, size int64) (*CRTFile, error) {
	if size < 0x40 {
		return nil, fmt.Errorf("CRT file too small: %d bytes (minimum 64 byte header)", size)
	}

	data := make([]byte, size)
	if _, err := r.ReadAt(data, 0); err != nil {
		return nil, fmt.Errorf("failed to read CRT file: %w", err)
	}

	sig := string(data[0:16])
	if !strings.HasPrefix(sig, "C64 CARTRIDGE") {
		return nil, fmt.Errorf("invalid CRT signature: %q", sig)
	}

	headerSize := binary.BigEndian.Uint32(data[0x10:0x14])
	verMajor := data[0x14]
	verMinor := data[0x15]
	cartType := binary.BigEndian.Uint16(data[0x16:0x18])
	exrom := data[0x18]
	game := data[0x19]
	rawName := data[0x20:0x40]
	nameEnd := len(rawName)
	for nameEnd > 0 && (rawName[nameEnd-1] == 0x00 || rawName[nameEnd-1] == 0x20 || rawName[nameEnd-1] == 0xA0) {
		nameEnd--
	}
	cartName := DecodeBytes(rawName[:nameEnd])

	// Read CHIP packets, which must account for the rest of the file.
	if headerSize < 0x40 || int64(headerSize) > size {
		return nil, fmt.Errorf("invalid CRT header size: %d", headerSize)
	}
	var chips []CRTChip
	offset := int(headerSize)
	for offset < len(data) {
		if offset+16 > len(data) || string(data[offset:offset+4]) != "CHIP" {
			return nil, fmt.Errorf("invalid CHIP packet at offset %d", offset)
		}
		totalPacketLen := binary.BigEndian.Uint32(data[offset+4 : offset+8])
		if totalPacketLen < 16 || int64(offset)+int64(totalPacketLen) > size {
			return nil, fmt.Errorf("invalid CHIP packet length %d at offset %d", totalPacketLen, offset)
		}
		chipType := binary.BigEndian.Uint16(data[offset+8 : offset+10])
		bank := binary.BigEndian.Uint16(data[offset+10 : offset+12])
		loadAddr := binary.BigEndian.Uint16(data[offset+12 : offset+14])
		romSize := binary.BigEndian.Uint16(data[offset+14 : offset+16])

		chips = append(chips, CRTChip{
			Bank:       bank,
			LoadAddr:   loadAddr,
			RomSize:    romSize,
			ChipType:   chipType,
			DataOffset: offset + 16,
		})

		offset += int(totalPacketLen)
	}

	return &CRTFile{
		filename:      filename,
		headerSize:    headerSize,
		version:       fmt.Sprintf("%d.%d", verMajor, verMinor),
		cartridgeType: cartType,
		exrom:         exrom,
		game:          game,
		cartridgeName: cartName,
		chips:         chips,
		easyFS:        parseEasyFS(cartType, chips, data),
		totalSize:     size,
		data:          data,
	}, nil
}

func (c *CRTFile) List() ([]diskEntryCompat, error) {
	if len(c.easyFS) > 0 {
		var entries []diskEntryCompat
		for _, e := range c.easyFS {
			if e.Flags&easyFSFlagHidden != 0 {
				continue
			}
			entries = append(entries, diskEntryCompat{
				Name:    e.Name,
				IsDir:   false,
				Size:    e.Size,
				ModTime: nil,
			})
		}
		return entries, nil
	}
	name := c.cartridgeName
	if name == "" {
		name = filepath.Base(c.filename)
	}
	var totalRomSize uint32
	for _, chip := range c.chips {
		totalRomSize += uint32(chip.RomSize)
	}
	return []diskEntryCompat{
		{
			Name:    name,
			IsDir:   false,
			Size:    totalRomSize,
			ModTime: nil,
		},
	}, nil
}

func (c *CRTFile) Usage() (*DiskUsageInfo, error) {
	return &DiskUsageInfo{
		HasUsage: false,
	}, nil
}

func (c *CRTFile) bankData(bank, loadAddr uint16) []byte {
	for _, ch := range c.chips {
		if ch.Bank == bank && ch.LoadAddr == loadAddr && ch.DataOffset+int(ch.RomSize) <= len(c.data) {
			return c.data[ch.DataOffset : ch.DataOffset+int(ch.RomSize)]
		}
	}
	return nil
}

func buildCRT(name string, cartType uint16, exrom, game byte, chips []struct {
	bank     uint16
	loadAddr uint16
	data     []byte
}) []byte {
	var out []byte
	hdr := make([]byte, 64)
	copy(hdr[0:16], "C64 CARTRIDGE   ")
	binary.BigEndian.PutUint32(hdr[0x10:0x14], 64)
	hdr[0x14] = 1 // version 1.0
	hdr[0x15] = 0
	binary.BigEndian.PutUint16(hdr[0x16:0x18], cartType)
	hdr[0x18] = exrom
	hdr[0x19] = game
	copy(hdr[0x20:0x40], name)
	out = append(out, hdr...)

	for _, ch := range chips {
		pkt := make([]byte, 16)
		copy(pkt[0:4], "CHIP")
		binary.BigEndian.PutUint32(pkt[4:8], uint32(16+len(ch.data)))
		binary.BigEndian.PutUint16(pkt[8:10], 0) // ROM
		binary.BigEndian.PutUint16(pkt[10:12], ch.bank)
		binary.BigEndian.PutUint16(pkt[12:14], ch.loadAddr)
		binary.BigEndian.PutUint16(pkt[14:16], uint16(len(ch.data)))
		out = append(out, pkt...)
		out = append(out, ch.data...)
	}
	return out
}

func (c *CRTFile) readEasyFSEntry(e EasyFSEntry) ([]byte, error) {
	efsType := e.Flags & 0x1F
	type chipSpec struct {
		bank     uint16
		loadAddr uint16
		data     []byte
	}
	switch efsType {
	case 0x10: // 8K normal CRT
		roml := c.bankData(uint16(e.Bank), 0x8000)
		if len(roml) < 8192 {
			return nil, fmt.Errorf("missing 8K ROML bank %d for %q", e.Bank, e.Name)
		}
		return buildCRT(e.Name, 0, 0, 1, []struct {
			bank     uint16
			loadAddr uint16
			data     []byte
		}{{0, 0x8000, roml[:8192]}}), nil
	case 0x11: // 16K normal CRT
		roml := c.bankData(uint16(e.Bank), 0x8000)
		romh := c.bankData(uint16(e.Bank), 0xA000)
		if len(roml) < 8192 || len(romh) < 8192 {
			return nil, fmt.Errorf("missing 16K ROM bank %d for %q", e.Bank, e.Name)
		}
		rom := append(append([]byte(nil), roml[:8192]...), romh[:8192]...)
		return buildCRT(e.Name, 0, 0, 0, []struct {
			bank     uint16
			loadAddr uint16
			data     []byte
		}{{0, 0x8000, rom}}), nil
	case 0x12: // 8K Ultimax CRT
		romh := c.bankData(uint16(e.Bank), 0xA000)
		if len(romh) < 8192 {
			return nil, fmt.Errorf("missing 8K Ultimax ROMH bank %d for %q", e.Bank, e.Name)
		}
		return buildCRT(e.Name, 0, 1, 0, []struct {
			bank     uint16
			loadAddr uint16
			data     []byte
		}{{0, 0xE000, romh[:8192]}}), nil
	case 0x13: // Ocean / multi-bank 8K CRT
		nBanks := int(e.Size / 8192)
		var chips []struct {
			bank     uint16
			loadAddr uint16
			data     []byte
		}
		for i := 0; i < nBanks; i++ {
			b := uint16(e.Bank) + uint16(i/2)
			load := uint16(0x8000)
			if i%2 == 1 {
				load = 0xA000
			}
			d := c.bankData(b, load)
			if len(d) < 8192 {
				return nil, fmt.Errorf("missing Ocean bank %d ($%04X) for %q", b, load, e.Name)
			}
			chips = append(chips, struct {
				bank     uint16
				loadAddr uint16
				data     []byte
			}{uint16(i), 0x8000, d[:8192]})
		}
		return buildCRT(e.Name, 5, 0, 0, chips), nil
	default:
		// PRG / linear data across 16 KiB banks (ROML $8000 = 0x0000..0x1FFF, ROMH $A000 = 0x2000..0x3FFF).
		out := make([]byte, 0, e.Size)
		rem := int(e.Size)
		bank := uint16(e.Bank)
		off := int(e.Offset)
		if off >= 0x4000 {
			off &= 0x3FFF
		}
		for rem > 0 {
			var chunk []byte
			var chunkOff int
			if off < 0x2000 {
				chunk = c.bankData(bank, 0x8000)
				chunkOff = off
			} else {
				chunk = c.bankData(bank, 0xA000)
				chunkOff = off - 0x2000
			}
			if chunk == nil || chunkOff >= len(chunk) {
				return nil, fmt.Errorf("truncated EasyFS data for %q at bank %d offset 0x%04X", e.Name, bank, off)
			}
			n := len(chunk) - chunkOff
			if n > rem {
				n = rem
			}
			out = append(out, chunk[chunkOff:chunkOff+n]...)
			rem -= n
			off += n
			if off >= 0x4000 {
				off -= 0x4000
				bank++
			}
		}
		return out, nil
	}
}

func (c *CRTFile) ReadFile(targetName string) ([]byte, error) {
	if len(c.easyFS) > 0 {
		for _, e := range c.easyFS {
			if strings.EqualFold(e.Name, targetName) {
				return c.readEasyFSEntry(e)
			}
		}
	}
	name := c.cartridgeName
	if name == "" {
		name = filepath.Base(c.filename)
	}
	if strings.EqualFold(targetName, name) || strings.EqualFold(targetName, filepath.Base(c.filename)) || targetName == "" || targetName == "/" {
		var allROM []byte
		for _, chip := range c.chips {
			if chip.DataOffset+int(chip.RomSize) <= len(c.data) {
				allROM = append(allROM, c.data[chip.DataOffset:chip.DataOffset+int(chip.RomSize)]...)
			}
		}
		return allROM, nil
	}
	return nil, fmt.Errorf("file %q not found in CRT cartridge", targetName)
}

func (c *CRTFile) Dump(w io.Writer) error {
	baseName := filepath.Base(c.filename)
	fmt.Fprintf(w, "Commodore 64 Cartridge (CRT) Dump\n")
	fmt.Fprintf(w, "  File: %s\n", baseName)
	fmt.Fprintf(w, "  Cartridge Name: %q\n", c.cartridgeName)
	fmt.Fprintf(w, "  Header Version: %s, Header Size: %d bytes\n", c.version, c.headerSize)
	fmt.Fprintf(w, "  Cartridge Hardware Type ID: %d (0x%04X)\n", c.cartridgeType, c.cartridgeType)
	fmt.Fprintf(w, "  EXROM line: %d, GAME line: %d\n", c.exrom, c.game)
	if len(c.easyFS) > 0 {
		fmt.Fprintf(w, "  EasyFS Directory (%d entries):\n", len(c.easyFS))
		for i, e := range c.easyFS {
			hidden := ""
			if e.Flags&easyFSFlagHidden != 0 {
				hidden = " [hidden]"
			}
			fmt.Fprintf(w, "    #%d: %-16s %6d bytes  Bank %2d  Offset 0x%04X  Flags 0x%02X%s\n",
				i+1, e.Name, e.Size, e.Bank, e.Offset, e.Flags, hidden)
		}
	}
	fmt.Fprintf(w, "  CHIP Packets (%d):\n", len(c.chips))
	for i, ch := range c.chips {
		fmt.Fprintf(w, "    #%d: Bank %d, Load Address: 0x%04X, Size: %d bytes (Type: %d)\n",
			i+1, ch.Bank, ch.LoadAddr, ch.RomSize, ch.ChipType)
	}
	return nil
}

// Format describes the CRT cartridge image format.
func (c *CRTFile) Format() *util.FormatInfo {
	fs := ""
	if len(c.easyFS) > 0 {
		fs = "EasyFS"
	}
	return &util.FormatInfo{
		Platform:   "Commodore 64",
		Image:      fmt.Sprintf("CRT (cartridge image, version %s, hardware type %d, %d CHIP packets)", c.version, c.cartridgeType, len(c.chips)),
		Filesystem: fs,
	}
}
