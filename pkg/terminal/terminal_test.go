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

func TestIsCygwinPTYName(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{`\msys-1888ae32e00d56aa-pty0-to-master`, true},
		{`\cygwin-e022582115c10879-pty1-from-master`, true},
		{`\msys-1888ae32e00d56aa-1234-pipe-0x1`, false},
		{`\Users\fredsa\out.txt`, false},
		{"", false},
	}
	for _, tt := range tests {
		if got := isCygwinPTYName(tt.name); got != tt.want {
			t.Errorf("isCygwinPTYName(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
}
