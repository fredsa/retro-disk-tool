package ipf

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestOpenAndDumpRuffNTumble(t *testing.T) {
	path := "../../images/amiga/RuffNTumble_Disk1.ipf"
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("failed to open %s: %v", path, err)
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		t.Fatalf("stat failed: %v", err)
	}

	img, err := Open(f, fi.Size())
	if err != nil {
		t.Fatalf("Open(%s) failed: %v", path, err)
	}

	if img.Info.MediaType != 1 {
		t.Errorf("MediaType = %d, want 1", img.Info.MediaType)
	}
	if img.Info.EncoderType != EncoderCAPS || img.Info.EncoderRev != 1 {
		t.Errorf("Encoder = (%d, rev %d), want (1, rev 1)", img.Info.EncoderType, img.Info.EncoderRev)
	}
	if img.Info.MinTrack != 0 || img.Info.MaxTrack != 81 {
		t.Errorf("Tracks = %d..%d, want 0..81", img.Info.MinTrack, img.Info.MaxTrack)
	}
	if img.Info.MinSide != 0 || img.Info.MaxSide != 1 {
		t.Errorf("Sides = %d..%d, want 0..1", img.Info.MinSide, img.Info.MaxSide)
	}
	if got := img.Platforms(); len(got) != 1 || got[0] != "Amiga" {
		t.Errorf("Platforms = %v, want [Amiga]", got)
	}
	if len(img.Tracks) != 164 {
		t.Fatalf("len(Tracks) = %d, want 164", len(img.Tracks))
	}

	// Verify Track 0 Side 1 is Copylock Amiga with 11 block descriptors.
	var foundCopylock bool
	for _, trk := range img.Tracks {
		if trk.Track == 0 && trk.Side == 1 {
			foundCopylock = true
			if trk.Density != 3 {
				t.Errorf("Track 0.1 Density = %d, want 3 (Copylock Amiga)", trk.Density)
			}
			dr := img.DataByKey[trk.DataKey]
			if dr == nil || len(dr.Blocks) != 11 {
				t.Errorf("Track 0.1 DataRecord blocks = %v, want 11", dr)
			}
		}
	}
	if !foundCopylock {
		t.Errorf("Track 0.1 not found")
	}

	var buf bytes.Buffer
	if err := img.Dump(&buf); err != nil {
		t.Fatalf("Dump failed: %v", err)
	}
	out := buf.String()
	for _, want := range []string{
		"IPF (Interchangeable Preservation Format) Disk Image Dump",
		"Encoder:       CAPS rev 1",
		"Created:       2003-06-09 23:37:12.217",
		"Platforms:     Amiga",
		"Records:       CAPS=1, INFO=1, IMGE=164, DATA=164",
		"Copylock Amiga",
		"Noise (4)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("Dump output missing %q", want)
		}
	}
}

func TestOpenErrors(t *testing.T) {
	t.Run("too small", func(t *testing.T) {
		if _, err := Open(bytes.NewReader([]byte("CAPS")), 4); err == nil {
			t.Fatal("expected error for small input")
		}
	})

	t.Run("bad signature", func(t *testing.T) {
		b := make([]byte, 12)
		copy(b, "NOPE")
		if _, err := Open(bytes.NewReader(b), int64(len(b))); err == nil {
			t.Fatal("expected error for bad signature")
		}
	})

	t.Run("corrupted CRC", func(t *testing.T) {
		data, err := os.ReadFile("../../images/amiga/RuffNTumble_Disk1.ipf")
		if err != nil {
			t.Fatalf("read failed: %v", err)
		}
		// Flip a byte in the INFO record payload.
		data[20] ^= 0xFF
		if _, err := Open(bytes.NewReader(data), int64(len(data))); err == nil {
			t.Fatal("expected CRC error for corrupted INFO record")
		}
	})
}
