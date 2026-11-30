// Package ipf parses Interchangeable Preservation Format (IPF) disk images
// as documented in KryoFlux IPF Documentation v1.6.
package ipf

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"sort"
	"strings"

	"github.com/fredsa/retro-disk-tool/cmd/rdt/pkg/util"
)

const (
	recordHeaderSize = 12
	infoRecordSize   = 96
	imgeRecordSize   = 80
	dataRecordSize   = 28
	blockDescSize    = 32
)

// Encoder types in INFO.EncoderType.
const (
	EncoderUnknown uint32 = 0
	EncoderCAPS    uint32 = 1
	EncoderSPS     uint32 = 2
)

// Track flags in IMGE.TrackFlags.
const (
	TrackFlagFuzzy uint32 = 1 << 0
)

// Block flags in BlockDescriptor.BlockFlags.
const (
	BlockFlagFwGap     uint32 = 1 << 0
	BlockFlagBwGap     uint32 = 1 << 1
	BlockFlagDataInBit uint32 = 1 << 2
)

// InfoRecord holds the parsed IPF INFO record.
type InfoRecord struct {
	MediaType    uint32
	EncoderType  uint32
	EncoderRev   uint32
	FileKey      uint32
	FileRev      uint32
	Origin       uint32
	MinTrack     uint32
	MaxTrack     uint32
	MinSide      uint32
	MaxSide      uint32
	CreationDate uint32 // YYYYMMDD
	CreationTime uint32 // HHMMSSmmm
	Platforms    [4]uint32
	DiskNumber   uint32
	CreatorID    uint32
	Reserved     [3]uint32
}

// ImageRecord holds a parsed IPF IMGE record (one per track/side).
type ImageRecord struct {
	Track          uint32
	Side           uint32
	Density        uint32
	SignalType     uint32
	TrackBytes     uint32
	StartBytePos   uint32
	StartBitPos    uint32
	DataBits       uint32
	GapBits        uint32
	TrackBits      uint32
	BlockCount     uint32
	EncoderProcess uint32
	TrackFlags     uint32
	DataKey        uint32
	Reserved       [3]uint32
}

// BlockDescriptor describes one encoded block inside a DATA record's extra data area.
type BlockDescriptor struct {
	DataBits    uint32
	GapBits     uint32
	DataBytes   uint32 // CAPS encoder: DataBytes; SPS encoder: GapOffset
	GapBytes    uint32 // CAPS encoder: GapBytes; SPS encoder: CellType
	EncoderType uint32 // 1=MFM, 2=Raw
	BlockFlags  uint32
	GapDefault  uint32
	DataOffset  uint32
}

// DataRecord holds a parsed IPF DATA record header and its extra data area.
type DataRecord struct {
	Length  uint32
	BitSize uint32
	CRC     uint32
	DataKey uint32
	Extra   []byte
	Blocks  []BlockDescriptor
}

// Image is a parsed IPF disk image.
type Image struct {
	Size         int64
	Info         InfoRecord
	Tracks       []ImageRecord
	DataByKey    map[uint32]*DataRecord
	RecordCounts map[string]int
}

func u32(b []byte, off int) uint32 {
	return binary.BigEndian.Uint32(b[off : off+4])
}

// verifyRecordCRC verifies the IEEE CRC-32 of an IPF record (with bytes 8..11 zeroed).
func verifyRecordCRC(rec []byte, expected uint32) error {
	buf := make([]byte, len(rec))
	copy(buf, rec)
	buf[8], buf[9], buf[10], buf[11] = 0, 0, 0, 0
	actual := crc32.ChecksumIEEE(buf)
	if actual != expected {
		return fmt.Errorf("CRC32 mismatch: expected 0x%08x, got 0x%08x", expected, actual)
	}
	return nil
}

// Open parses and validates an IPF disk image. Every byte of the file must be
// accounted for and all record and data CRCs are verified.
func Open(r io.ReaderAt, size int64) (*Image, error) {
	if size < recordHeaderSize {
		return nil, fmt.Errorf("IPF file too small: %d bytes", size)
	}
	raw := make([]byte, size)
	if _, err := r.ReadAt(raw, 0); err != nil {
		return nil, fmt.Errorf("failed to read IPF file: %w", err)
	}

	img := &Image{
		Size:         size,
		DataByKey:    make(map[uint32]*DataRecord),
		RecordCounts: make(map[string]int),
	}

	var hasCAPS, hasINFO bool
	off := 0
	for off < len(raw) {
		if off+recordHeaderSize > len(raw) {
			return nil, fmt.Errorf("truncated IPF record header at offset %d", off)
		}
		id := string(raw[off : off+4])
		length := int(u32(raw, off+4))
		crc := u32(raw, off+8)

		if off == 0 && id != "CAPS" {
			return nil, fmt.Errorf("not an IPF file: expected \"CAPS\" header, got %q", id)
		}
		if length < recordHeaderSize || off+length > len(raw) {
			return nil, fmt.Errorf("invalid %q record length %d at offset %d", id, length, off)
		}

		rec := raw[off : off+length]
		if err := verifyRecordCRC(rec, crc); err != nil {
			return nil, fmt.Errorf("IPF %q record at offset %d: %w", id, off, err)
		}
		img.RecordCounts[id]++

		switch id {
		case "CAPS":
			if length != recordHeaderSize {
				return nil, fmt.Errorf("invalid CAPS record length %d (expected %d)", length, recordHeaderSize)
			}
			hasCAPS = true
			off += length

		case "INFO":
			if length != infoRecordSize {
				return nil, fmt.Errorf("invalid INFO record length %d (expected %d)", length, infoRecordSize)
			}
			img.Info = InfoRecord{
				MediaType:    u32(rec, 12),
				EncoderType:  u32(rec, 16),
				EncoderRev:   u32(rec, 20),
				FileKey:      u32(rec, 24),
				FileRev:      u32(rec, 28),
				Origin:       u32(rec, 32),
				MinTrack:     u32(rec, 36),
				MaxTrack:     u32(rec, 40),
				MinSide:      u32(rec, 44),
				MaxSide:      u32(rec, 48),
				CreationDate: u32(rec, 52),
				CreationTime: u32(rec, 56),
				Platforms:    [4]uint32{u32(rec, 60), u32(rec, 64), u32(rec, 68), u32(rec, 72)},
				DiskNumber:   u32(rec, 76),
				CreatorID:    u32(rec, 80),
				Reserved:     [3]uint32{u32(rec, 84), u32(rec, 88), u32(rec, 92)},
			}
			hasINFO = true
			off += length

		case "IMGE":
			if length != imgeRecordSize {
				return nil, fmt.Errorf("invalid IMGE record length %d (expected %d)", length, imgeRecordSize)
			}
			img.Tracks = append(img.Tracks, ImageRecord{
				Track:          u32(rec, 12),
				Side:           u32(rec, 16),
				Density:        u32(rec, 20),
				SignalType:     u32(rec, 24),
				TrackBytes:     u32(rec, 28),
				StartBytePos:   u32(rec, 32),
				StartBitPos:    u32(rec, 36),
				DataBits:       u32(rec, 40),
				GapBits:        u32(rec, 44),
				TrackBits:      u32(rec, 48),
				BlockCount:     u32(rec, 52),
				EncoderProcess: u32(rec, 56),
				TrackFlags:     u32(rec, 60),
				DataKey:        u32(rec, 64),
				Reserved:       [3]uint32{u32(rec, 68), u32(rec, 72), u32(rec, 76)},
			})
			off += length

		case "DATA":
			if length != dataRecordSize {
				return nil, fmt.Errorf("invalid DATA record length %d (expected %d)", length, dataRecordSize)
			}
			dlen := u32(rec, 12)
			bitSize := u32(rec, 16)
			dcrc := u32(rec, 20)
			dataKey := u32(rec, 24)
			extraStart := off + length
			extraEnd := extraStart + int(dlen)
			if extraEnd > len(raw) {
				return nil, fmt.Errorf("truncated DATA extra area (key %d) at offset %d", dataKey, off)
			}
			extra := raw[extraStart:extraEnd]
			if dlen > 0 {
				actualCRC := crc32.ChecksumIEEE(extra)
				if actualCRC != dcrc {
					return nil, fmt.Errorf("DATA extra area (key %d) CRC32 mismatch: expected 0x%08x, got 0x%08x", dataKey, dcrc, actualCRC)
				}
			}
			img.DataByKey[dataKey] = &DataRecord{
				Length:  dlen,
				BitSize: bitSize,
				CRC:     dcrc,
				DataKey: dataKey,
				Extra:   extra,
			}
			off = extraEnd

		default:
			// Unknown or extension records (e.g. CTEI, CTEX) are validated by CRC and skipped.
			off += length
		}
	}

	if !hasCAPS || !hasINFO {
		return nil, fmt.Errorf("incomplete IPF file: missing required CAPS or INFO record")
	}

	// Parse block descriptors for each track's associated DATA record.
	for _, trk := range img.Tracks {
		dr, ok := img.DataByKey[trk.DataKey]
		if !ok || trk.BlockCount == 0 || len(dr.Extra) == 0 {
			continue
		}
		need := int(trk.BlockCount) * blockDescSize
		if need > len(dr.Extra) {
			return nil, fmt.Errorf("track %d.%d: %d block descriptors exceed DATA extra size %d",
				trk.Track, trk.Side, trk.BlockCount, len(dr.Extra))
		}
		blocks := make([]BlockDescriptor, trk.BlockCount)
		for i := 0; i < int(trk.BlockCount); i++ {
			b := dr.Extra[i*blockDescSize : (i+1)*blockDescSize]
			blocks[i] = BlockDescriptor{
				DataBits:    u32(b, 0),
				GapBits:     u32(b, 4),
				DataBytes:   u32(b, 8),
				GapBytes:    u32(b, 12),
				EncoderType: u32(b, 16),
				BlockFlags:  u32(b, 20),
				GapDefault:  u32(b, 24),
				DataOffset:  u32(b, 28),
			}
		}
		dr.Blocks = blocks
	}

	return img, nil
}

func mediaTypeName(t uint32) string {
	switch t {
	case 0:
		return "Unknown"
	case 1:
		return "Floppy Disk"
	default:
		return fmt.Sprintf("Unknown (%d)", t)
	}
}

func encoderTypeName(t uint32) string {
	switch t {
	case EncoderUnknown:
		return "Unknown"
	case EncoderCAPS:
		return "CAPS"
	case EncoderSPS:
		return "SPS"
	default:
		return fmt.Sprintf("Unknown (%d)", t)
	}
}

func platformName(p uint32) string {
	switch p {
	case 1:
		return "Amiga"
	case 2:
		return "Atari ST"
	case 3:
		return "PC"
	case 4:
		return "Amstrad CPC"
	case 5:
		return "Spectrum"
	case 6:
		return "Sam Coupe"
	case 7:
		return "Archimedes"
	case 8:
		return "C64"
	case 9:
		return "Atari 8-bit"
	default:
		return fmt.Sprintf("Unknown (%d)", p)
	}
}

func densityName(d uint32) string {
	switch d {
	case 0:
		return "Unknown"
	case 1:
		return "Noise"
	case 2:
		return "Auto"
	case 3:
		return "Copylock Amiga"
	case 4:
		return "Copylock Amiga New"
	case 5:
		return "Copylock ST"
	case 6:
		return "Speedlock Amiga"
	case 7:
		return "Speedlock Amiga Old"
	case 8:
		return "Adam Brierley Amiga"
	case 9:
		return "Adam Brierley Density Key"
	default:
		return fmt.Sprintf("Unknown (%d)", d)
	}
}

func signalTypeName(s uint32) string {
	switch s {
	case 0:
		return "Unknown"
	case 1:
		return "2us"
	default:
		return fmt.Sprintf("Unknown (%d)", s)
	}
}

func trackFlagsString(f uint32) string {
	if f == 0 {
		return "-"
	}
	var parts []string
	if f&TrackFlagFuzzy != 0 {
		parts = append(parts, "FUZZY")
	}
	if rem := f &^ TrackFlagFuzzy; rem != 0 {
		parts = append(parts, fmt.Sprintf("0x%x", rem))
	}
	return strings.Join(parts, ",")
}

func formatCreationDateTime(date, tm uint32) string {
	year := date / 10000
	month := (date / 100) % 100
	day := date % 100
	hour := tm / 10000000
	minute := (tm / 100000) % 100
	sec := (tm / 1000) % 100
	ms := tm % 1000
	return fmt.Sprintf("%04d-%02d-%02d %02d:%02d:%02d.%03d", year, month, day, hour, minute, sec, ms)
}

// Platforms returns the list of non-zero platform names in the INFO record.
func (img *Image) Platforms() []string {
	var out []string
	for _, p := range img.Info.Platforms {
		if p != 0 {
			out = append(out, platformName(p))
		}
	}
	return out
}

// Format describes the IPF image format and geometry.
func (img *Image) Format() *util.FormatInfo {
	platform := "Unknown"
	if ps := img.Platforms(); len(ps) > 0 {
		platform = strings.Join(ps, ", ")
	}
	return &util.FormatInfo{
		Platform: platform,
		Image:    "IPF (Interchangeable Preservation Format)",
		Tracks:   int(img.Info.MaxTrack - img.Info.MinTrack + 1),
		Heads:    int(img.Info.MaxSide - img.Info.MinSide + 1),
	}
}

// Dump writes a detailed human-readable summary of the IPF container and its tracks.
func (img *Image) Dump(w io.Writer) error {
	info := img.Info
	fmt.Fprintf(w, "IPF (Interchangeable Preservation Format) Disk Image Dump\n")
	fmt.Fprintf(w, "  Total size:    %d bytes\n", img.Size)
	fmt.Fprintf(w, "  Media Type:    %s (%d)\n", mediaTypeName(info.MediaType), info.MediaType)
	fmt.Fprintf(w, "  Encoder:       %s rev %d\n", encoderTypeName(info.EncoderType), info.EncoderRev)
	fmt.Fprintf(w, "  File Key:      %d (rev %d)\n", info.FileKey, info.FileRev)
	fmt.Fprintf(w, "  Origin:        0x%08x\n", info.Origin)
	fmt.Fprintf(w, "  Disk Number:   %d\n", info.DiskNumber)
	fmt.Fprintf(w, "  Creator ID:    %d\n", info.CreatorID)
	fmt.Fprintf(w, "  Created:       %s\n", formatCreationDateTime(info.CreationDate, info.CreationTime))
	if ps := img.Platforms(); len(ps) > 0 {
		fmt.Fprintf(w, "  Platforms:     %s\n", strings.Join(ps, ", "))
	} else {
		fmt.Fprintf(w, "  Platforms:     None\n")
	}
	fmt.Fprintf(w, "  Tracks:        %d..%d (%d cylinders)\n", info.MinTrack, info.MaxTrack, info.MaxTrack-info.MinTrack+1)
	fmt.Fprintf(w, "  Sides:         %d..%d (%d heads)\n", info.MinSide, info.MaxSide, info.MaxSide-info.MinSide+1)

	// Record counts in canonical order, then any extras.
	var recParts []string
	seen := map[string]bool{}
	for _, k := range []string{"CAPS", "INFO", "IMGE", "DATA"} {
		if c, ok := img.RecordCounts[k]; ok {
			recParts = append(recParts, fmt.Sprintf("%s=%d", k, c))
			seen[k] = true
		}
	}
	var extraKeys []string
	for k := range img.RecordCounts {
		if !seen[k] {
			extraKeys = append(extraKeys, k)
		}
	}
	sort.Strings(extraKeys)
	for _, k := range extraKeys {
		recParts = append(recParts, fmt.Sprintf("%s=%d", k, img.RecordCounts[k]))
	}
	fmt.Fprintf(w, "  Records:       %s\n", strings.Join(recParts, ", "))

	// Density summary.
	densCounts := map[uint32]int{}
	for _, trk := range img.Tracks {
		densCounts[trk.Density]++
	}
	var densKeys []uint32
	for d := range densCounts {
		densKeys = append(densKeys, d)
	}
	sort.Slice(densKeys, func(i, j int) bool { return densKeys[i] < densKeys[j] })
	var densParts []string
	for _, d := range densKeys {
		densParts = append(densParts, fmt.Sprintf("%s (%d)", densityName(d), densCounts[d]))
	}
	fmt.Fprintf(w, "  Densities:     %s\n", strings.Join(densParts, ", "))

	// Track table sorted by (Track, Side).
	tracks := make([]ImageRecord, len(img.Tracks))
	copy(tracks, img.Tracks)
	sort.Slice(tracks, func(i, j int) bool {
		if tracks[i].Track != tracks[j].Track {
			return tracks[i].Track < tracks[j].Track
		}
		return tracks[i].Side < tracks[j].Side
	})

	fmt.Fprintf(w, "\n  Tracks (%d):\n", len(tracks))
	fmt.Fprintf(w, "    %3s %4s  %-18s %-6s %7s %8s %8s %7s %6s %6s %-5s %7s\n",
		"Trk", "Side", "Density", "Signal", "Bytes", "TrkBits", "DataBits", "GapBits", "Start", "Blocks", "Flags", "DataLen")
	for _, trk := range tracks {
		var dataLen uint32
		if dr, ok := img.DataByKey[trk.DataKey]; ok {
			dataLen = dr.Length
		}
		fmt.Fprintf(w, "    %3d %4d  %-18s %-6s %7d %8d %8d %7d %6d %6d %-5s %7d\n",
			trk.Track, trk.Side, densityName(trk.Density), signalTypeName(trk.SignalType),
			trk.TrackBytes, trk.TrackBits, trk.DataBits, trk.GapBits,
			trk.StartBitPos, trk.BlockCount, trackFlagsString(trk.TrackFlags), dataLen)
	}
	return nil
}
