package terminal

import (
	"bytes"
	"testing"
)

func TestColorize(t *testing.T) {
	if got := Colorize(false, BoldCyan, "Format:"); got != "Format:" {
		t.Errorf("Colorize(false) = %q, want %q", got, "Format:")
	}
	if got := Colorize(true, BoldCyan, "Format:"); got != BoldCyan+"Format:"+Normal {
		t.Errorf("Colorize(true) = %q, want %q", got, BoldCyan+"Format:"+Normal)
	}
	if got := Colorize(true, BoldCyan, ""); got != "" {
		t.Errorf("Colorize(true, empty) = %q, want empty", got)
	}
}

func TestDetectBufferNoANSI(t *testing.T) {
	var buf bytes.Buffer
	info := Detect(&buf)
	if info.ANSI {
		t.Errorf("Detect(bytes.Buffer).ANSI = true, want false")
	}
}
