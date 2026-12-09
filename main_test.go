package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fredsa/retro-disk-tool/cmd/rdt/internal/testimages"
	"github.com/fredsa/retro-disk-tool/cmd/rdt/pkg/disk"
)

func TestRunVersion(t *testing.T) {
	for _, arg := range []string{"-v", "--version"} {
		var stdout, stderr bytes.Buffer
		code := run([]string{arg}, &stdout, &stderr)
		if code != 0 {
			t.Errorf("run(%q) exited with %d, want 0", arg, code)
		}
		if !strings.Contains(stdout.String(), version) {
			t.Errorf("run(%q) stdout = %q, want version %q", arg, stdout.String(), version)
		}
	}
}

func TestRunHelp(t *testing.T) {
	for _, arg := range []string{"-h", "--help"} {
		var stdout, stderr bytes.Buffer
		code := run([]string{arg}, &stdout, &stderr)
		if code != 0 {
			t.Errorf("run(%q) exited with %d, want 0", arg, code)
		}
		if !strings.Contains(stdout.String(), "Usage:") {
			t.Errorf("run(%q) stdout = %q, want usage info", arg, stdout.String())
		}
	}
}

func TestRunTerminal(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"terminal"}, &stdout, &stderr); code != 0 {
		t.Fatalf("run(terminal) = %d, want 0", code)
	}
	for _, w := range []string{"Terminal:", "Platform:", "ANSI supported:   false", "Normal:", "Inverse:", "Flashing:"} {
		if !strings.Contains(stdout.String(), w) {
			t.Errorf("terminal output missing %q; got:\n%s", w, stdout.String())
		}
	}
}

func TestRunLsFormat(t *testing.T) {
	tests := []struct {
		file        string
		wantContain []string
	}{
		{"images/amiga/ofs.adf", []string{"Platform:   Amiga", "Amiga OFS", "80 tracks, 2 heads, 11 sectors/track, 512 bytes/sector"}},
		{"images/ibm/144mb.img", []string{"Platform:   IBM PC", "IMG (raw sector image)", "Filesystem: FAT12", "80 tracks, 2 heads, 18 sectors/track, 512 bytes/sector"}},
		{"images/ibm/720kb.img", []string{"Platform:   IBM PC", "IMG (raw sector image)", "Filesystem: FAT12", "80 tracks, 2 heads, 9 sectors/track, 512 bytes/sector"}},
	}
	for _, tt := range tests {
		var stdout, stderr bytes.Buffer
		if code := run([]string{tt.file}, &stdout, &stderr); code != 0 {
			t.Errorf("run(ls %s) = %d (stderr: %s)", tt.file, code, stderr.String())
			continue
		}
		if !strings.HasPrefix(stdout.String(), "Format:\n") {
			t.Errorf("ls %s output should start with Format:, got:\n%s", tt.file, stdout.String())
		}
		for _, w := range tt.wantContain {
			if !strings.Contains(stdout.String(), w) {
				t.Errorf("ls %s stdout missing %q; got:\n%s", tt.file, w, stdout.String())
			}
		}
	}
}

func TestRunCat(t *testing.T) {
	path := testimages.Path(t, "c64", "m.u.l.e.d64")
	var stdout, stderr bytes.Buffer
	if code := run([]string{path, "cat", "M.U.L.E."}, &stdout, &stderr); code != 0 {
		t.Fatalf("run(cat m.u.l.e.d64 M.U.L.E.) returned %d, want 0 (stderr: %s)", code, stderr.String())
	}
	if stdout.Len() != 82 || !bytes.HasPrefix(stdout.Bytes(), []byte{0x01, 0x08}) {
		t.Errorf("stdout = %d bytes, want 82 bytes loading at $0801", stdout.Len())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{path, "cat", "nonexistent"}, &stdout, &stderr); code != 1 {
		t.Errorf("run(cat nonexistent) returned %d, want 1", code)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{path, "cat"}, &stdout, &stderr); code != 1 {
		t.Errorf("run(cat without path) returned %d, want 1", code)
	}
}

func TestRunLsIMG(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"images/ibm/144mb.img"}, &stdout, &stderr); code != 0 {
		t.Fatalf("run(ls -l 144mb.img) = %d (stderr: %s)", code, stderr.String())
	}
	for _, w := range []string{
		"Label:\n  FLOPPY\n",
		"  -    2026-11-07 15:29:06        6 \"README.TXT\"\n",
		"  d    2026-11-07 15:30:38        0 \"DIR1/\"\n",
		"Formatted:   1440 KiB (1,474,560 bytes)",
		"Unformatted:     2 MB (2,000,000 bytes)",
		"In-use:   1.9%     56 sectors",
		"Free:    98.1%  2,824 sectors",
	} {
		if !strings.Contains(stdout.String(), w) {
			t.Errorf("stdout missing %q; got:\n%s", w, stdout.String())
		}
	}

	stdout.Reset()
	if code := run([]string{"images/ibm/144mb.img", "cat", "DIR1/FOO.TXT"}, &stdout, &stderr); code != 0 || stdout.String() != "foo was here\n" {
		t.Errorf("cat DIR1/FOO.TXT = code %d, %q", code, stdout.String())
	}
}

func TestRunLsSubdir(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"images/ibm/720kb.img", "DIR1"}, &stdout, &stderr); code != 0 {
		t.Fatalf("run(ls -l 720kb.img DIR1) = %d (stderr: %s)", code, stderr.String())
	}
	want := "Contents of DIR1/:\n  Type Modified                Size Name\n  -    2026-11-07 15:35:50       13 \"FOO.TXT\"\n"
	if !strings.Contains(stdout.String(), want) {
		t.Errorf("stdout missing %q; got:\n%s", want, stdout.String())
	}

	stdout.Reset()
	if code := run([]string{"images/ibm/720kb.img", "/.fseventsd/"}, &stdout, &stderr); code != 0 ||
		!strings.Contains(stdout.String(), "Contents of .fseventsd/:\n  Type Modified                Size Name\n  -    2026-11-07 15:35:28       36 \"fseventsd-uuid\"\n") {
		t.Errorf("ls 720kb.img /.fseventsd/ = code %d; got:\n%s", code, stdout.String())
	}

	for _, dir := range []string{"DIR1/FOO.TXT", "NOPE"} {
		stderr.Reset()
		if code := run([]string{"images/ibm/720kb.img", dir}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), dir) {
			t.Errorf("ls 720kb.img %s = code %d, stderr %q; want error", dir, code, stderr.String())
		}
	}
}

func TestRunLsRecursive(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"images/ibm/720kb.img"}, &stdout, &stderr); code != 0 {
		t.Fatalf("run(ls -l -r 720kb.img) = %d (stderr: %s)", code, stderr.String())
	}
	want := "Contents:\n  Type Modified                Size Name\n" +
		"  d    2026-11-07 15:35:28        0 \".fseventsd/\"\n" +
		"  -    2026-11-07 15:35:28       36 \".fseventsd/fseventsd-uuid\"\n" +
		"  -    2026-11-07 15:35:34       12 \"HELLO.TXT\"\n" +
		"  d    2026-11-07 15:35:42        0 \"DIR1/\"\n" +
		"  -    2026-11-07 15:35:50       13 \"DIR1/FOO.TXT\"\n" +
		"  d    2026-11-07 15:35:44        0 \"DIR2/\"\n"
	if !strings.Contains(stdout.String(), want) {
		t.Errorf("stdout missing %q; got:\n%s", want, stdout.String())
	}
}

// fakeDirs is a DirLister over an in-memory directory tree.
type fakeDirs map[string][]disk.Entry

func (f fakeDirs) ListDir(path string) ([]disk.Entry, error) {
	if e, ok := f[path]; ok {
		return e, nil
	}
	return nil, fmt.Errorf("%q not found", path)
}

func TestListRecursive(t *testing.T) {
	dirs := fakeDirs{
		"A":   {{Name: "B", IsDir: true}, {Name: "f2"}},
		"A/B": {{Name: "f3"}},
		"X/A": {{Name: "f4"}},
	}
	got, err := listRecursive(dirs, "", []disk.Entry{{Name: "A", IsDir: true}, {Name: "f1"}}, 0)
	if err != nil {
		t.Fatalf("listRecursive error: %v", err)
	}
	var names []string
	for _, e := range got {
		names = append(names, e.Name)
	}
	if w := "A A/B A/B/f3 A/f2 f1"; strings.Join(names, " ") != w {
		t.Errorf("names = %v, want %s", names, w)
	}

	// Paths passed to ListDir are relative to the starting directory.
	got, err = listRecursive(dirs, "X", []disk.Entry{{Name: "A", IsDir: true}}, 0)
	if err != nil || len(got) != 2 || got[1].Name != "A/f4" {
		t.Errorf("listRecursive(X) = %+v, %v; want A, A/f4", got, err)
	}

	// A directory containing itself must not recurse forever.
	cyclic := fakeDirs{}
	path := "d"
	for i := 0; i < maxDirDepth+2; i++ {
		cyclic[path] = []disk.Entry{{Name: "d", IsDir: true}}
		path += "/d"
	}
	if _, err := listRecursive(cyclic, "", []disk.Entry{{Name: "d", IsDir: true}}, 0); err == nil || !strings.Contains(err.Error(), "too deeply") {
		t.Errorf("listRecursive(cyclic) error = %v, want nested too deeply", err)
	}
}

func TestRunLsWarnings(t *testing.T) {
	raw, err := os.ReadFile("images/ibm/720kb.img")
	if err != nil {
		t.Fatal(err)
	}
	bad := bytes.Repeat([]byte("-=[BAD SECTOR]=-"), 32)
	write := func(name string, data []byte) string {
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}

	// A 720 KiB filesystem in a 1.44 MiB image whose other sectors are
	// unreadable, with one unreadable sector in HELLO.TXT (sector 45).
	img := append(append([]byte{}, raw...), bytes.Repeat(bad, 1440)...)
	copy(img[45*512:], bad)
	var stdout, stderr bytes.Buffer
	if code := run([]string{write("bad.img", img)}, &stdout, &stderr); code != 0 {
		t.Fatalf("run(ls bad.img) = %d (stderr: %s)", code, stderr.String())
	}
	for _, w := range []string{
		"\nWarning: the FAT12 filesystem covers only the first 1440 of 2880 sectors; the other 1440 sectors are unreadable\n",
		"Warning: 1 unreadable sectors in the filesystem (filled with \"-=[BAD SECTOR]=-\" by the imaging tool)\n",
		"Formatted:   1440 KiB (1,474,560 bytes)",
		"  Extra:   50.0%  1,440 sectors (737,280 bytes)\n",
		"  Total:  100.0%  2,880 sectors (1,474,560 bytes)\n",
	} {
		if !strings.Contains(stdout.String(), w) {
			t.Errorf("stdout missing %q; got:\n%s", w, stdout.String())
		}
	}

	// Readable data after the filesystem is rejected.
	copy(img[2000*512:2001*512], make([]byte, 512))
	stderr.Reset()
	if code := run([]string{write("partial.img", img)}, &stdout, &stderr); code != 1 ||
		!strings.Contains(stderr.String(), "unrecognized disk image:\n  IBM PC: image size 1474560 does not match the FAT filesystem size 737280\n  TRS-80: ") {
		t.Errorf("ls partial.img = code %d, stderr %q; want size mismatch error", code, stderr.String())
	}

	stdout.Reset()
	if code := run([]string{"images/ibm/720kb.img"}, &stdout, &stderr); code != 0 || strings.Contains(stdout.String(), "Warning") || strings.Contains(stdout.String(), "Extra:") {
		t.Errorf("ls 720kb.img = code %d, want no warnings or extra sectors; got:\n%s", code, stdout.String())
	}
}

func TestRunLsC64Containers(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{testimages.Path(t, "c64", "error info/0905.d64.d81")}, &stdout, &stderr); code != 0 {
		t.Fatalf("ls -l -r 0905.d64.d81 = %d (stderr: %s)", code, stderr.String())
	}
	for _, w := range []string{
		"  d                           61440 \"CODING TOOLS/\"",
		"  ?                            7112 \"COPIES 1541+1581/BURSTNIBBLER 1.9\"",
		"Warning: broken directory on disk",
		"Warning: 20 sectors have read errors in the error table (66/20,",
	} {
		if !strings.Contains(stdout.String(), w) {
			t.Errorf("stdout missing %q; got:\n%s", w, stdout.String())
		}
	}

	// A failed download (an HTML page) saved as .d64 is rejected.
	html := filepath.Join(t.TempDir(), "lotus.d64")
	if err := os.WriteFile(html, []byte("<!DOCTYPE html>\n<title>404 Not Found</title>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	if code := run([]string{html}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "invalid D64 disk size") {
		t.Errorf("ls of an HTML page saved as .d64 = code %d, stderr %q", code, stderr.String())
	}

	// Local images without a download source.
	t.Run("smashtv.g64", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if code := run([]string{testimages.Path(t, "c64", "smashtv.g64")}, &stdout, &stderr); code != 0 {
			t.Fatalf("ls smashtv.g64 = %d (stderr: %s)", code, stderr.String())
		}
		for _, w := range []string{
			"Warning: 2 sectors could not be decoded from the GCR data (1/5, 6/18)",
			"  Extra:   14.8%    119 sectors (30,464 bytes)",
			"  Total:  100.0%    802 sectors (205,312 bytes)",
		} {
			if !strings.Contains(stdout.String(), w) {
				t.Errorf("stdout missing %q; got:\n%s", w, stdout.String())
			}
		}
	})
	t.Run("war64.tcrt", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if code := run([]string{testimages.Path(t, "c64", "war64.tcrt"), "cat", "Arkanoid"}, &stdout, &stderr); code != 0 || stdout.Len() != 34242 {
			t.Errorf("cat war64.tcrt Arkanoid = code %d, %d bytes", code, stdout.Len())
		}
	})
}

// TestRunLsApple lists Apple II images from images/apple, downloading them
// first if needed.
func TestRunLsApple(t *testing.T) {
	tests := []struct {
		name        string
		wantContain []string
	}{
		{"Apple DOS 3.1 Master.d13", []string{"D13 (raw sector image, 13-sector)", "Filesystem: Apple DOS 3.1", "35 tracks, 1 head, 13 sectors/track, 256 bytes/sector",
			"Label:\n  \"DISK VOLUME 254\"\n", "Contents:\n  Type Modified                Size Name", "Native\n", `"\\x08\\x05\\x0C\\x0C\\x0F" HELLO`,
			"  -                           10704 \"APPLESOFT\"", "113 KiB (116,480 bytes)", "In-use:  39.3%    179 sectors", "Free:    60.7%    276 sectors"}},
		{"Apple DOS 3.1 Master.nib", []string{"NIB (nibblized image", "Filesystem: Apple DOS 3.1",
			"Label:\n  \"DISK VOLUME 254\"\n", `"\\x08\\x05\\x0C\\x0C\\x0F" HELLO`, "  -                           10704 \"APPLESOFT\"",
			"113 KiB (116,480 bytes)", "In-use:  39.3%    179 sectors", "Free:    60.7%    276 sectors"}},
		{"Apple DOS 3.3 August 1980.dsk", []string{"Format:\n  Platform:   Apple II\n", "DSK (raw sector image, DOS 3.3 sector order)", "Filesystem: Apple DOS 3.3",
			"35 tracks, 1 head, 16 sectors/track, 256 bytes/sector", "  -                            1139 \"HELLO\"", "  -                             333 \"RETRIEVE TEXT\"",
			"Formatted:   140 KiB (143,360 bytes)", "In-use:  91.2%    511 sectors", "Free:     8.8%     49 sectors"}},
		{"DOS 3.2 System Master.woz", []string{`WOZ2 (bitstream image, created by "Applesauce v1.1")`, "Filesystem: Apple DOS 3.2",
			"35 tracks, 1 head, 13 sectors/track, 256 bytes/sector", "Label:\n  \"DISK VOLUME 254\"\n", "  -                             138 \"HELLO\"",
			"  -                           13175 \"APPLE-TREK\"", "  -                            6629 \"PINBALL\"", "113 KiB (116,480 bytes)",
			"In-use:  99.3%    452 sectors", "Free:     0.7%      3 sectors"}},
		{"ProDOS 2.4.2.dsk", []string{"DSK (raw sector image, DOS 3.3 sector order)", "Filesystem: ProDOS", "16 sectors/track",
			"Label:\n  /PRODOS.2.4.2\n", "  -    2018-01-18 07:00:00    17128 \"PRODOS\"", "  -    2018-01-18 06:54:00      497 \"README\"",
			"Formatted:   140 KiB (143,360 bytes)", "In-use: 100.0%    560 sectors"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := testimages.Path(t, "apple", tt.name)
			var stdout, stderr bytes.Buffer
			if code := run([]string{path}, &stdout, &stderr); code != 0 {
				t.Fatalf("ls -l %s = %d (stderr: %s)", tt.name, code, stderr.String())
			}
			for _, w := range tt.wantContain {
				if !strings.Contains(stdout.String(), w) {
					t.Errorf("ls -l %s stdout missing %q; got:\n%s", tt.name, w, stdout.String())
				}
			}
		})
	}

	// Not supported yet: Apple Pascal and CP/AM (800 KiB) disks.
	for name, want := range map[string]string{
		"Apple Pascal - Disk 0.po": "unrecognized Apple II 140K disk filesystem",
		"CPAM 3.5.po":              "invalid Apple II disk size: 819200 bytes",
	} {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run([]string{testimages.Path(t, "apple", name)}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), want) {
				t.Errorf("ls %s = code %d, stderr %q; want error %q", name, code, stderr.String(), want)
			}
		})
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{testimages.Path(t, "apple", "Apple DOS 3.1 Master.d13"), "cat", "COPY"}, &stdout, &stderr); code != 0 || stdout.Len() != 1407 {
		t.Errorf("cat COPY = code %d, %d bytes; want 1407", code, stdout.Len())
	}

	// Deleted file in dos33.dsk is displayed with "del" in ls -l, "(deleted)" in ls, and "[deleted]" in dump.
	dos33Path := testimages.Path(t, "apple", "dos33.dsk")
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{dos33Path}, &stdout, &stderr); code != 0 ||
		!strings.Contains(stdout.String(), "  del                          8195 \"GIRL2\"\n") {
		t.Errorf("ls dos33.dsk missing deleted GIRL2; got:\n%s", stdout.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{dos33Path, "dump"}, &stdout, &stderr); code != 0 ||
		!strings.Contains(stdout.String(), "B 034 GIRL2                          (8195 bytes) [deleted]\n") {
		t.Errorf("dump dos33.dsk missing GIRL2 [deleted]; got:\n%s", stdout.String())
	}
}

// TestRunCRT uses an EasyFlash cartridge image downloaded into images/c64.
func TestRunCRT(t *testing.T) {
	path := testimages.Path(t, "c64", "EF3 Adrian Toolset.crt")
	for _, tc := range []struct {
		args        []string
		wantContain []string
	}{
		{[]string{path}, []string{"Format:\n  Platform:   Commodore 64\n", "CRT (cartridge image, version 1.0, hardware type 32, 76 CHIP packets)",
			"  Filesystem: EasyFS\n", "Contents:\n  Type Modified                Size Name\n",
			"  -                            8192 \"C64 Diag 586220\"", "  -                           11633 \"D: Paradise Lost\""}},
		{[]string{path, "dump"}, []string{"Commodore 64 Cartridge (CRT) Dump", "ndefpack 1.0.1", "EasyFS Directory (35 entries)", "CHIP Packets (76)"}},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(tc.args, &stdout, &stderr); code != 0 {
			t.Fatalf("run(%s) = %d (stderr: %s)", strings.Join(tc.args, " "), code, stderr.String())
		}
		for _, w := range tc.wantContain {
			if !strings.Contains(stdout.String(), w) {
				t.Errorf("run(%s) stdout missing %q; got:\n%s", strings.Join(tc.args, " "), w, stdout.String())
			}
		}
	}
}

// TestRunLsC64 lists C64 images from images/c64, downloading them first if
// they have a download source (others are skipped when absent).
func TestRunLsC64(t *testing.T) {
	tests := []struct {
		name        string
		args        []string // ls flags
		wantContain []string
	}{
		{"m.u.l.e.d64", nil, []string{"Platform:   Commodore 64", "D64 (1541 disk image, 35 tracks)", "35 tracks, 1 head, 17-21 sectors/track, 256 bytes/sector",
			"Label:\n  M.U.L.E. 88,2A\n", "Contents:\n  Type Modified                Size Name       Native\n", "  -                              82 \"M.U.L.E.\" \"M.U.L.E.\"",
			"170 KiB (174,848 bytes)", "250 KB (250,000 bytes)", "BAM:      2.8%     19 sectors", "Free:    57.8%    395 sectors"}},
		{"m.u.l.e.d64", nil, []string{"  -                              82 \"M.U.L.E.\" \"M.U.L.E.\""}},
		{"42 tracks/scan42.d64", nil, []string{"D64 (1541 disk image, 42 tracks)", "Filesystem: CBM DOS (SpeedDOS 40 track BAM)",
			"  Extra:    4.2%     34 sectors (8,704 bytes)", "  Total:  100.0%    802 sectors (205,312 bytes)"}},
		{"error info/0006x.d64", nil, []string{"D64 (1541 disk image, 35 tracks, with error table)",
			"Warning: broken directory on disk (track 13, sector 15: 23, READ ERROR (checksum error in data block))",
			"Warning: 1 sectors have read errors in the error table (13/15)"}},
		{"bam message/06-expert_v41.d64", nil, []string{"  Comment:    BETA VERSION EXPERT V4.1                  SN 66151122354\n"}},
		{"ultima v.d81", nil, []string{"D81 (1581 disk image, 80 tracks)", "80 tracks, 2 heads, 20 sectors/track, 256 bytes/sector", "Label:\n  \"ULTIMA V\" 65,3D\n"}},
		{"lemmings.dfi", nil, []string{"DFI (DreamLoad file archive, version 1.0, 14 tracks of 256 sectors)", "Filesystem: DreamLoad"}},
		{"choppin_mall.t64", nil, []string{"T64 (tape archive, version 1.0, 1 of 30 entries used)"}},
		{"1942.tap", nil, []string{"TAP (raw tape image, version 1, C64, PAL, 718070 pulses)"}},
		// Local images without a download source.
		{"40 tracks/the_sun.d64", nil, []string{"D64 (1541 disk image, 40 tracks)", "Filesystem: CBM DOS (SpeedDOS 40 track BAM)"}},
		{"force.g64", nil, []string{"G64 (GCR-1541 bitstream image, 84 half-tracks)", "35 tracks, 1 head, 17-21 sectors/track"}},
		{"war64.tcrt", nil, []string{"TCRT (tapecart image, version 1, 2012 KiB flash)", "Filesystem: TapcrtFileSys"}},
	}
	for _, tt := range tests {
		t.Run(strings.Join(append(tt.args, tt.name), " "), func(t *testing.T) {
			args := append([]string{testimages.Path(t, "c64", tt.name)}, tt.args...)
			var stdout, stderr bytes.Buffer
			if code := run(args, &stdout, &stderr); code != 0 {
				t.Fatalf("ls %s = %d (stderr: %s)", tt.name, code, stderr.String())
			}
			for _, w := range tt.wantContain {
				if !strings.Contains(stdout.String(), w) {
					t.Errorf("ls %s stdout missing %q; got:\n%s", tt.name, w, stdout.String())
				}
			}
		})
	}

	// A PRG file, extracted from a disk image.
	var prg, stderr bytes.Buffer
	if code := run([]string{testimages.Path(t, "c64", "m.u.l.e.d64"), "cat", "M.U.L.E."}, &prg, &stderr); code != 0 {
		t.Fatalf("cat M.U.L.E. = %d (stderr: %s)", code, stderr.String())
	}
	path := filepath.Join(t.TempDir(), "mule.prg")
	if err := os.WriteFile(path, prg.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		cmd  string
		want []string
	}{
		{"", []string{"PRG (program file, load address $0801)", "  -                              80 \"mule.prg\"\n"}},
		{"dump", []string{"Commodore 64 PRG File Dump", "Load Address: 0x0801", "80 bytes"}},
	} {
		var stdout bytes.Buffer
		args := []string{path}; if tc.cmd != "" { args = append(args, tc.cmd) }; if code := run(args, &stdout, &stderr); code != 0 {
			t.Fatalf("%s mule.prg = %d (stderr: %s)", tc.cmd, code, stderr.String())
		}
		for _, w := range tc.want {
			if !strings.Contains(stdout.String(), w) {
				t.Errorf("%s mule.prg stdout missing %q; got:\n%s", tc.cmd, w, stdout.String())
			}
		}
	}
}

func TestRunLsADF(t *testing.T) {
	const path = "images/amiga/ofs.adf"
	var stdout, stderr bytes.Buffer
	if code := run([]string{path}, &stdout, &stderr); code != 0 {
		t.Fatalf("ls -l ofs.adf = %d (stderr: %s)", code, stderr.String())
	}
	for _, w := range []string{
		"Platform:   Amiga\n  Image:      ADF (Amiga Disk File, raw sector image)\n  Filesystem: Amiga OFS\n",
		"Label:\n  Amiga\n",
		"Contents:\n  Type Modified                Size Name\n  -    2026-11-07 14:26:58       42 \".info\"\n",
		"  d    2026-11-07 14:27:59        0 \"level1/\"\n",
		"  -    2026-11-07 14:23:59       21 \"note\"\n",
		"Formatted:   880 KiB (901,120 bytes)",
		"In-use:   1.6%     28 sectors (14,336 bytes)",
		"Free:    98.4%  1,732 sectors (886,784 bytes)",
	} {
		if !strings.Contains(stdout.String(), w) {
			t.Errorf("stdout missing %q; got:\n%s", w, stdout.String())
		}
	}

	stdout.Reset()
	if code := run([]string{path}, &stdout, &stderr); code != 0 {
		t.Fatalf("ls -l -r ofs.adf = %d (stderr: %s)", code, stderr.String())
	}
	for _, w := range []string{
		"  d    2026-11-07 14:27:25        0 \"level1/level2/\"\n",
		"  -    2026-11-07 14:26:53       21 \"Trashcan/note2\"\n",
	} {
		if !strings.Contains(stdout.String(), w) {
			t.Errorf("ls -r stdout missing %q; got:\n%s", w, stdout.String())
		}
	}
	stdout.Reset()
	if code := run([]string{path, "cat", "Trashcan/note2"}, &stdout, &stderr); code != 0 || stdout.Len() != 21 {
		t.Errorf("cat Trashcan/note2 = code %d, %d bytes", code, stdout.Len())
	}

	stdout.Reset()
	if code := run([]string{path, "cat", "note"}, &stdout, &stderr); code != 0 || stdout.String() != "test\x1a\x00d\x00\n\x01,\x00dnote-cat" {
		t.Errorf("cat note = code %d, %q", code, stdout.String())
	}
	stdout.Reset()
	if code := run([]string{path, "dump"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "Root Entries (9):") {
		t.Errorf("dump = code %d; got:\n%s", code, stdout.String())
	}
}

// A file name without a command is the same as ls -l -r.
func TestRunDefaultLs(t *testing.T) {
	for _, args := range [][]string{
		{"images/ibm/720kb.img"},
		{"images/ibm/720kb.img", "DIR1"},
	} {
		var got, want, stderr bytes.Buffer
		if code := run(args, &got, &stderr); code != 0 {
			t.Fatalf("run(%q) = %d (stderr: %s)", args, code, stderr.String())
		}
		lsArgs := append([]string{args[0]}, args[1:]...)
		run(lsArgs, &want, &stderr)
		if got.String() != want.String() || !strings.Contains(got.String(), "Type Modified                Size Name") {
			t.Errorf("run(%q) output differs from ls -l -r:\n%s", args, got.String())
		}
	}

	// Sub-directories are listed recursively.
	var out, stderr0 bytes.Buffer
	run([]string{"images/ibm/720kb.img"}, &out, &stderr0)
	if !strings.Contains(out.String(), "  -    2026-11-07 15:35:50       13 \"DIR1/FOO.TXT\"\n") {
		t.Errorf("default listing is not recursive:\n%s", out.String())
	}

	// Missing files and directories fail when opened as disk images.
	for _, arg := range []string{"nosuchcommand", "images", "images/nope.img"} {
		var stdout, stderr bytes.Buffer
		if code := run([]string{arg}, &stdout, &stderr); code != 1 {
			t.Errorf("run(%q) = %d, stderr %q; want exit code 1", arg, code, stderr.String())
		}
	}

	// Unknown global options fail with Unknown option.
	{
		var stdout, stderr bytes.Buffer
		if code := run([]string{"--bogus"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "Unknown option: --bogus") {
			t.Errorf("run(--bogus) = %d, stderr %q; want unknown option error", code, stderr.String())
		}
	}

	var stdout, stderr bytes.Buffer
	run([]string{"--help"}, &stdout, &stderr)
	if !strings.Contains(stdout.String(), "rdt <file> [<dir>]                (list contents)") {
		t.Errorf("help missing the default ls usage:\n%s", stdout.String())
	}
}

func TestRunCPM86(t *testing.T) {
	path := testimages.Path(t, "cpm", "cpm86-1-2x40x8x512-ibm.320.img")
	var stdout, stderr bytes.Buffer
	if code := run([]string{path}, &stdout, &stderr); code != 0 {
		t.Fatalf("run(ls -l %s) = %d (stderr: %s)", path, code, stderr.String())
	}
	for _, w := range []string{
		"Platform:   IBM PC",
		"Filesystem: CP/M-86",
		"40 tracks, 2 heads, 8 sectors/track, 512 bytes/sector",
		"  -                           12416 \"15:CPM.SYS\"\n",
		"  -                            1408 \"DMEXTR.BAS\"\n",
		"Formatted:   320 KiB (327,680 bytes)",
	} {
		if !strings.Contains(stdout.String(), w) {
			t.Errorf("ls -l stdout missing %q; got:\n%s", w, stdout.String())
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{path, "cat", "DMEXTR.BAS"}, &stdout, &stderr); code != 0 ||
		!strings.Contains(stdout.String(), "DISPLAY MANAGER EXTERNAL FUNCTIONS") {
		t.Errorf("cat DMEXTR.BAS = code %d, stderr %q", code, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{path, "dump"}, &stdout, &stderr); code != 0 ||
		!strings.Contains(stdout.String(), "CP/M-86 Disk Image Dump") {
		t.Errorf("dump = code %d, stderr %q", code, stderr.String())
	}
}

func TestRunBootAppleDOS33(t *testing.T) {
	path := testimages.Path(t, "apple", "dos33.dsk")
	var stdout, stderr bytes.Buffer
	if code := run([]string{path, "boot"}, &stdout, &stderr); code != 0 {
		t.Fatalf("run(boot %s) = %d (stderr: %s)", path, code, stderr.String())
	}
	for _, w := range []string{
		"Platform:   Apple II",
		"Boot Sector (Track 0, Sector 0, 256 bytes):",
		"Load address:  $0800 (entry point $0801)",
		"Sector count:  1 (ROM loads 1 sector(s) to $0800)",
		"Boot loader:   Apple DOS 3.3 Boot1",
		"Stage 2 load:  $3600 (9 additional sectors from Track 0)",
		"Special bytes:",
		"$0800: $01 - ROM boot sector count",
		"$084D..$085C: sector skew table",
		"$08FD..$08FE: $00 $36 - Stage 2 base load address ($3600)",
		"$08FF: $09 - Stage 2 sector count",
		"  0800: 01 A5 27 C9 09 D0 18 A5  2B 4A 4A 4A 4A 09 C0 85",
		"  08F0: 00 00 00 00 00 00 00 00  00 00 00 00 00 00 36 09",
		"Boot Sector (Track 0, Sector 1, 256 bytes, load address $3700):",
		"Boot Sector (Track 0, Sector 9, 256 bytes, load address $3F00):",
	} {
		if !strings.Contains(stdout.String(), w) {
			t.Errorf("boot stdout missing %q; got:\n%s", w, stdout.String())
		}
	}
	if strings.Contains(stdout.String(), "Disassembly") {
		t.Errorf("boot without -d should not include Disassembly; got:\n%s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{path, "boot", "-d"}, &stdout, &stderr); code != 0 {
		t.Fatalf("run(boot -d %s) = %d (stderr: %s)", path, code, stderr.String())
	}
	for _, w := range []string{
		"Disassembly ($0800):",
		"  0800- 01        .BYTE $01        ; ROM boot sector count",
		"  0801- A5 27     LDA   $27",
		"  0803- C9 09     CMP   #$09",
		"  0805- D0 18     BNE   $081F",
		"  0836- 6C 3E 00  JMP   ($003E)",
		"  084A- 6C FD 08  JMP   ($08FD)",
		"  084D- 00 0D 0B 09 07 05 03 01  ; Sector skew table",
		"  08FD- 00        .BYTE $00        ; Stage 2 jump vector low byte",
		"  08FE- 36        .BYTE $36        ; Stage 2 base load page ($3600)",
		"  08FF- 09        .BYTE $09        ; Stage 2 sector count (9 additional sectors)",
		"Disassembly ($3700):",
		"  3700- 8E E9 37  STX   $37E9",
		"Disassembly ($3F00):",
	} {
		if !strings.Contains(stdout.String(), w) {
			t.Errorf("boot -d stdout missing %q; got:\n%s", w, stdout.String())
		}
	}
}

func TestRunDumpIPF(t *testing.T) {
	var stdout, stderr bytes.Buffer
	path := "images/amiga/RuffNTumble_Disk1.ipf"
	if code := run([]string{path, "dump"}, &stdout, &stderr); code != 0 {
		t.Fatalf("run(dump %s) = %d (stderr: %s)", path, code, stderr.String())
	}
	for _, w := range []string{
		"IPF (Interchangeable Preservation Format) Disk Image Dump",
		"Total size:    1048872 bytes",
		"Encoder:       CAPS rev 1",
		"Platforms:     Amiga",
		"Records:       CAPS=1, INFO=1, IMGE=164, DATA=164",
		"Copylock Amiga",
	} {
		if !strings.Contains(stdout.String(), w) {
			t.Errorf("dump stdout missing %q", w)
		}
	}
}

func TestRunEmbedded(t *testing.T) {
	ef3 := "images/c64/EF3 Adrian Toolset.crt"
	mule := testimages.Path(t, "c64", "m.u.l.e.d64")

	tests := []struct {
		name        string
		args        []string
		wantContain []string
	}{
		{
			"EF3 embedded CRT",
			[]string{ef3, "C64 Diag 586220"},
			[]string{"CRT (cartridge image, version 1.0, hardware type 0, 1 CHIP packets)", "\"C64 Diag 586220\""},
		},
		{
			"EF3 embedded CRT dump",
			[]string{ef3, "C64 Diag 586220", "dump"},
			[]string{"Commodore 64 Cartridge (CRT) Dump", "Cartridge Name: \"C64 Diag 586220\"", "Load Address: 0x8000, Size: 8192 bytes"},
		},
		{
			"EF3 embedded PRG",
			[]string{ef3, "Test Patterns"},
			[]string{"PRG (program file, load address $0801)", "1052"},
		},
		{
			"D64 embedded PRG",
			[]string{mule, "M.U.L.E."},
			[]string{"PRG (program file, load address $0801)", "80"},
		},
		{
			"D64 embedded PRG dump",
			[]string{mule, "M.U.L.E.", "dump"},
			[]string{"Commodore 64 PRG File Dump", "Load Address: 0x0801", "80 bytes"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(tt.args, &stdout, &stderr); code != 0 {
				t.Fatalf("run(%q) = %d (stderr: %s)", tt.args, code, stderr.String())
			}
			for _, w := range tt.wantContain {
				if !strings.Contains(stdout.String(), w) {
					t.Errorf("run(%q) stdout missing %q; got:\n%s", tt.args, w, stdout.String())
				}
			}
		})
	}
}

func TestMSYSPathToWindows(t *testing.T) {
	tests := []struct {
		in   string
		want string
		ok   bool
	}{
		{"/c/Users/fredsa/Downloads/cr' .dsk", "C:/Users/fredsa/Downloads/cr' .dsk", true},
		{"/D/images/test.d64", "D:/images/test.d64", true},
		{"C:/Users/fredsa/test.dsk", "", false},
		{"/usr/local/bin", "", false},
		{"images/apple/dos33.dsk", "", false},
	}
	for _, tt := range tests {
		got, ok := msysPathToWindows(tt.in)
		if ok != tt.ok || got != tt.want {
			t.Errorf("msysPathToWindows(%q) = (%q, %v), want (%q, %v)", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

func TestRunCreateAndAddADF(t *testing.T) {
	tmp := t.TempDir()
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(origWD)

	// Create test input files: bar, boo/baz, and a large file (>72 OFS blocks = >35136 bytes).
	if err := os.WriteFile("bar", []byte("hello bar\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll("boo", 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("boo/baz", []byte("hello baz\n"), 0644); err != nil {
		t.Fatal(err)
	}
	large := bytes.Repeat([]byte("ABCDEFGH"), 6000) // 48,000 bytes (> 72 OFS blocks)
	if err := os.WriteFile("large.bin", large, 0644); err != nil {
		t.Fatal(err)
	}

	// 1. Shortcut: rdt foo.adf create bar boo/baz
	var stdout, stderr bytes.Buffer
	if code := run([]string{"foo.adf", "create", "bar", "boo/baz"}, &stdout, &stderr); code != 0 {
		t.Fatalf("create foo.adf = %d (stderr: %s)", code, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"foo.adf"}, &stdout, &stderr); code != 0 {
		t.Fatalf("ls foo.adf = %d (stderr: %s)", code, stderr.String())
	}
	for _, want := range []string{"\"bar\"", "\"boo/\"", "\"boo/baz\""} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("foo.adf listing missing %s:\n%s", want, stdout.String())
		}
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"foo.adf", "cat", "boo/baz"}, &stdout, &stderr); code != 0 || stdout.String() != "hello baz\n" {
		t.Errorf("cat boo/baz = %d, %q; want 0, %q", code, stdout.String(), "hello baz\n")
	}

	// 2. Two-step: rdt two.adf create && rdt two.adf add bar boo/baz && rdt two.adf add large.bin
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"two.adf", "create"}, &stdout, &stderr); code != 0 {
		t.Fatalf("create two.adf = %d (stderr: %s)", code, stderr.String())
	}
	if code := run([]string{"two.adf", "add", "bar", "boo/baz"}, &stdout, &stderr); code != 0 {
		t.Fatalf("add bar boo/baz = %d (stderr: %s)", code, stderr.String())
	}
	if code := run([]string{"two.adf", "add", "large.bin"}, &stdout, &stderr); code != 0 {
		t.Fatalf("add large.bin = %d (stderr: %s)", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"two.adf", "cat", "large.bin"}, &stdout, &stderr); code != 0 || !bytes.Equal(stdout.Bytes(), large) {
		t.Errorf("cat large.bin = %d (%d bytes); want 0 (%d bytes)", code, stdout.Len(), len(large))
	}

	// 3. Atomic out-of-space abort: adding a file that fits + a huge file that doesn't
	// must abort without adding ANY files to two.adf.
	if err := os.WriteFile("small.txt", []byte("small"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("huge.bin", make([]byte, 900000), 0644); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile("two.adf")
	if err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"two.adf", "add", "small.txt", "huge.bin"}, &stdout, &stderr); code != 1 {
		t.Fatalf("add overflowing files = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "not enough space") {
		t.Errorf("stderr = %q, want 'not enough space'", stderr.String())
	}
	after, err := os.ReadFile("two.adf")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("two.adf was modified despite out-of-space abort")
	}

	// 4. Out-of-space on create must not create the file.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"fail.adf", "create", "small.txt", "huge.bin"}, &stdout, &stderr); code != 1 {
		t.Fatalf("create overflowing = %d, want 1", code)
	}
	if _, err := os.Stat("fail.adf"); !os.IsNotExist(err) {
		t.Errorf("fail.adf should not exist after out-of-space abort")
	}

	// 5. rm: missing path aborts atomically without modifying two.adf.
	beforeRm, err := os.ReadFile("two.adf")
	if err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"two.adf", "rm", "bar", "nonexistent"}, &stdout, &stderr); code != 1 {
		t.Fatalf("rm with nonexistent = %d, want 1", code)
	}
	afterRm, err := os.ReadFile("two.adf")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeRm, afterRm) {
		t.Errorf("two.adf was modified despite missing path in rm")
	}

	// 6. rm: remove file, large file (freeing extension blocks), and directory.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"two.adf", "rm", "large.bin", "boo"}, &stdout, &stderr); code != 0 {
		t.Fatalf("rm large.bin boo = %d (stderr: %s)", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"two.adf"}, &stdout, &stderr); code != 0 {
		t.Fatalf("ls two.adf after rm = %d (stderr: %s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "\"bar\"") {
		t.Errorf("two.adf missing remaining file bar:\n%s", stdout.String())
	}
	for _, gone := range []string{"\"large.bin\"", "\"boo/\"", "\"boo/baz\""} {
		if strings.Contains(stdout.String(), gone) {
			t.Errorf("two.adf still contains removed %s:\n%s", gone, stdout.String())
		}
	}

	// 7. mv: rename file in root and verify contents are preserved.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"two.adf", "mv", "bar", "renamed.txt"}, &stdout, &stderr); code != 0 {
		t.Fatalf("mv bar renamed.txt = %d (stderr: %s)", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"two.adf", "cat", "renamed.txt"}, &stdout, &stderr); code != 0 || stdout.String() != "hello bar\n" {
		t.Errorf("cat renamed.txt = %d, %q; want 0, %q", code, stdout.String(), "hello bar\n")
	}

	// 8. mv: move file into existing directory on foo.adf.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"foo.adf", "mv", "bar", "boo"}, &stdout, &stderr); code != 0 {
		t.Fatalf("mv bar boo = %d (stderr: %s)", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"foo.adf", "cat", "boo/bar"}, &stdout, &stderr); code != 0 || stdout.String() != "hello bar\n" {
		t.Errorf("cat boo/bar = %d, %q; want 0, %q", code, stdout.String(), "hello bar\n")
	}

	// 9. rm with RE2 regex: remove all files under boo/ matching "boo/b.*".
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"foo.adf", "rm", "boo/b.*"}, &stdout, &stderr); code != 0 {
		t.Fatalf("rm boo/b.* = %d (stderr: %s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "boo/bar\n") || !strings.Contains(stdout.String(), "boo/baz\n") {
		t.Errorf("rm stdout = %q, want boo/bar and boo/baz on separate lines", stdout.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"foo.adf"}, &stdout, &stderr); code != 0 {
		t.Fatalf("ls foo.adf after regex rm = %d (stderr: %s)", code, stderr.String())
	}
	for _, gone := range []string{"\"boo/bar\"", "\"boo/baz\""} {
		if strings.Contains(stdout.String(), gone) {
			t.Errorf("foo.adf still contains regex-removed %s:\n%s", gone, stdout.String())
		}
	}
	if !strings.Contains(stdout.String(), "\"boo/\"") {
		t.Errorf("foo.adf should still contain empty directory boo/:\n%s", stdout.String())
	}
}

func TestRunCreateAndAddMultiFormat(t *testing.T) {
	tmp := t.TempDir()
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(origWD)

	if err := os.WriteFile("hello.txt", []byte("hello world\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll("sub", 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("sub/note.txt", []byte("nested note\n"), 0644); err != nil {
		t.Fatal(err)
	}
	prgData := []byte{0x01, 0x08, 0x0B, 0x08, 0x0A, 0x00, 0x99, 0x22, 0x48, 0x49, 0x22, 0x00, 0x00, 0x00}
	if err := os.WriteFile("prog.prg", prgData, 0644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		img       string
		initFiles []string
		addFiles  []string
		catTarget string
		wantBody  []byte
	}{
		{"test.lha", []string{"hello.txt"}, []string{"sub/note.txt"}, "sub/note.txt", []byte("nested note\n")},
		{"test.d64", []string{"prog.prg"}, []string{"hello.txt"}, "PROG.PRG", prgData},
		{"test.t64", []string{"prog.prg"}, []string{"hello.txt"}, "PROG.PRG", prgData},
		{"test.img", []string{"ibm", "hello.txt"}, []string{"sub/note.txt"}, "sub/note.txt", []byte("nested note\n")},
		{"test.dsk", []string{"dos33", "hello.txt"}, []string{"prog.prg"}, "HELLO.TXT", append([]byte{0x00, 0x08, 0x0C, 0x00}, []byte("hello world\n")...)},
		{"test.atr", []string{"hello.txt"}, []string{"prog.prg"}, "HELLO.TXT", []byte("hello world\n")},
	}

	// Ambiguous extensions must error when format disambiguator is omitted.
	for _, amb := range []string{"ambig.img", "ambig.ima", "ambig.vfd", "ambig.dsk"} {
		var stdout, stderr bytes.Buffer
		if code := run([]string{amb, "create", "hello.txt"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "ambiguous extension") {
			t.Errorf("create %s without format = %d, stderr %q; want ambiguous extension error", amb, code, stderr.String())
		}
	}

	for _, tt := range tests {
		t.Run(tt.img, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(append([]string{tt.img, "create"}, tt.initFiles...), &stdout, &stderr); code != 0 {
				t.Fatalf("create %s = %d (stderr: %s)", tt.img, code, stderr.String())
			}
			stdout.Reset()
			stderr.Reset()
			if code := run(append([]string{tt.img, "add"}, tt.addFiles...), &stdout, &stderr); code != 0 {
				t.Fatalf("add %s = %d (stderr: %s)", tt.img, code, stderr.String())
			}
			stdout.Reset()
			stderr.Reset()
			if code := run([]string{tt.img}, &stdout, &stderr); code != 0 {
				t.Fatalf("ls %s = %d (stderr: %s)", tt.img, code, stderr.String())
			}
			stdout.Reset()
			stderr.Reset()
			if code := run([]string{tt.img, "cat", tt.catTarget}, &stdout, &stderr); code != 0 {
				t.Fatalf("cat %s %s = %d (stderr: %s)", tt.img, tt.catTarget, code, stderr.String())
			}
			if !bytes.Equal(stdout.Bytes(), tt.wantBody) {
				t.Errorf("cat %s %s = %x, want %x", tt.img, tt.catTarget, stdout.Bytes(), tt.wantBody)
			}
		})
	}
}





