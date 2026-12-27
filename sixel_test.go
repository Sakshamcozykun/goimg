package goimg

import "testing"

func TestEncodeSixelOverlaysColorsInOneBand(t *testing.T) {
	// Two columns: red on the left, blue on the right.
	rgb := []byte{
		255, 0, 0, 0, 0, 255,
		255, 0, 0, 0, 0, 255,
	}
	want := `"1;1;2;2#0;2;100;0;0#1;2;0;0;100#0B$#1?B-`
	if got := encodeSixel(rgb, 2, 2, 16); got != want {
		t.Fatalf("encodeSixel() = %q, want %q", got, want)
	}
}

func TestEncodeSixelAdvancesBandsInOrder(t *testing.T) {
	// One column: six red pixels in the first band and one blue below.
	rgb := []byte{
		255, 0, 0,
		255, 0, 0,
		255, 0, 0,
		255, 0, 0,
		255, 0, 0,
		255, 0, 0,
		0, 0, 255,
	}
	want := `"1;1;1;7#0;2;100;0;0#1;2;0;0;100#0~-#1@-`
	if got := encodeSixel(rgb, 1, 7, 16); got != want {
		t.Fatalf("encodeSixel() = %q, want %q", got, want)
	}
}
