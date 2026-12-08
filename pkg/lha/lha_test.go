package lha

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

func buildLevel0Entry(name string, data []byte) []byte {
	hdr := make([]byte, 22+len(name)+2)
	copy(hdr[2:7], "-lh0-")
	binary.LittleEndian.PutUint32(hdr[7:11], uint32(len(data)))
	binary.LittleEndian.PutUint32(hdr[11:15], uint32(len(data)))
	// MS-DOS date/time: 2026-12-07 10:20:30
	dosTime := uint32((10 << 11) | (20 << 5) | (30 / 2))
	dosDate := uint32(((2026 - 1980) << 9) | (12 << 5) | 7)
	binary.LittleEndian.PutUint32(hdr[15:19], (dosDate<<16)|dosTime)
	hdr[20] = 0 // level 0
	hdr[21] = byte(len(name))
	copy(hdr[22:22+len(name)], name)
	binary.LittleEndian.PutUint16(hdr[22+len(name):], crc16IBM(data))

	hdr[0] = byte(len(hdr) - 2)
	var sum byte
	for _, b := range hdr[2:] {
		sum += b
	}
	hdr[1] = sum
	return append(hdr, data...)
}

func buildLevel2Entry(dir, name string, data []byte) []byte {
	// Extended headers: filename (0x01), optional directory (0x02)
	var exts []byte
	addExt := func(typ byte, payload []byte) {
		ext := make([]byte, 1+len(payload)+2)
		ext[0] = typ
		copy(ext[1:], payload)
		// next ext size placeholder (filled below)
		exts = append(exts, ext...)
	}
	var extList [][]byte
	makeExt := func(typ byte, payload []byte) []byte {
		b := make([]byte, 1+len(payload)+2)
		b[0] = typ
		copy(b[1:], payload)
		return b
	}
	extList = append(extList, makeExt(0x01, []byte(name)))
	if dir != "" {
		extList = append(extList, makeExt(0x02, []byte(strings.ReplaceAll(dir, "/", "\xff"))))
	}
	_ = addExt

	// Link extended headers: firstExtSize is at hdr[24:26], each ext ends with nextExtSize
	for i := 0; i < len(extList); i++ {
		nextSize := uint16(0)
		if i+1 < len(extList) {
			nextSize = uint16(len(extList[i+1]))
		}
		binary.LittleEndian.PutUint16(extList[i][len(extList[i])-2:], nextSize)
		exts = append(exts, extList[i]...)
	}

	totalHdr := 26 + len(exts)
	hdr := make([]byte, 26)
	binary.LittleEndian.PutUint16(hdr[0:2], uint16(totalHdr))
	copy(hdr[2:7], "-lh0-")
	binary.LittleEndian.PutUint32(hdr[7:11], uint32(len(data)))
	binary.LittleEndian.PutUint32(hdr[11:15], uint32(len(data)))
	binary.LittleEndian.PutUint32(hdr[15:19], 1700000000)
	hdr[20] = 2 // level 2
	binary.LittleEndian.PutUint16(hdr[21:23], crc16IBM(data))
	hdr[23] = 'A' // Amiga OS ID
	binary.LittleEndian.PutUint16(hdr[24:26], uint16(len(extList[0])))

	out := append(hdr, exts...)
	return append(out, data...)
}

func TestOpenListReadAndDump(t *testing.T) {
	var raw []byte
	raw = append(raw, buildLevel0Entry("readme.txt", []byte("hello lha\n"))...)
	raw = append(raw, buildLevel2Entry("sub/dir", "prog.bin", []byte{1, 2, 3, 4, 5})...)
	raw = append(raw, 0x00) // EOF marker

	arc, err := Open(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if len(arc.Entries) != 2 {
		t.Fatalf("len(Entries) = %d, want 2", len(arc.Entries))
	}
	if f := arc.Format(); f.Platform != "Amiga" {
		t.Errorf("Platform = %q, want Amiga", f.Platform)
	}

	root, err := arc.ListDir("")
	if err != nil {
		t.Fatalf("ListDir('') failed: %v", err)
	}
	if len(root) != 2 || !root[0].IsDir || root[0].Path != "sub" || root[1].Path != "readme.txt" {
		t.Errorf("root entries = %+v, want [sub/, readme.txt]", root)
	}

	sub, err := arc.ListDir("sub/dir")
	if err != nil {
		t.Fatalf("ListDir('sub/dir') failed: %v", err)
	}
	if len(sub) != 1 || sub[0].Path != "prog.bin" || sub[0].OrigSize != 5 {
		t.Errorf("sub/dir entries = %+v, want [prog.bin (5)]", sub)
	}

	got, err := arc.ReadFile("readme.txt")
	if err != nil || string(got) != "hello lha\n" {
		t.Errorf("ReadFile(readme.txt) = %q, %v; want 'hello lha\\n'", string(got), err)
	}
	got2, err := arc.ReadFile("sub/dir/prog.bin")
	if err != nil || !bytes.Equal(got2, []byte{1, 2, 3, 4, 5}) {
		t.Errorf("ReadFile(sub/dir/prog.bin) = %v, %v", got2, err)
	}

	var buf bytes.Buffer
	if err := arc.Dump(&buf); err != nil {
		t.Fatalf("Dump failed: %v", err)
	}
	for _, want := range []string{"LHA Archive Dump", "-lh0-", "readme.txt", "sub/dir/prog.bin"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("Dump missing %q:\n%s", want, buf.String())
		}
	}
}
