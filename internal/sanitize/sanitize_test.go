package sanitize

import "testing"

func TestStripsCSIAndOSC(t *testing.T) {
	in := "hello\x1b[2J\x1b[31mworld\x1b[0m"
	if got := Line(in); got != "helloworld" {
		t.Fatalf("CSI not stripped: %q", got)
	}
	osc := "a\x1b]52;c;ZXZpbA==\x07b\x1b]8;;http://x\x1b\\c"
	if got := Line(osc); got != "abc" {
		t.Fatalf("OSC not stripped: %q", got)
	}
	// OSC 52 clipboard with ST terminator
	if got := Line("x\x1b]52;c;AAAA\x1b\\y"); got != "xy" {
		t.Fatalf("OSC52 not stripped: %q", got)
	}
}

func TestStripsC0C1(t *testing.T) {
	if got := Line("a\x07b\x00c\u0085d"); got != "abcd" {
		t.Fatalf("controls not stripped: %q", got)
	}
	if got := Text("a\x07b\r\nc\rd\te"); got != "ab\nc\nd\te" {
		t.Fatalf("text ws handling: %q", got)
	}
}

func TestFlattensMultilineNames(t *testing.T) {
	if got := Line("evil\nname\r\n  injected"); got != "evil name injected" {
		t.Fatalf("not flattened: %q", got)
	}
}

func TestKeepsBodyNewlines(t *testing.T) {
	body := "# title\n\npara\ntext\n\x1b[2Jevil"
	got := Text(body)
	if got != "# title\n\npara\ntext\nevil" {
		t.Fatalf("body mangled: %q", got)
	}
}

func TestEscScreenClearDoesNothing(t *testing.T) {
	if got := Line("\x1b[2J\x1b[Hclear"); got != "clear" {
		t.Fatalf("screen clear survived: %q", got)
	}
}
