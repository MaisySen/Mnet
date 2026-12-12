package control

import (
	"strings"
	"testing"

	"fintex.au/mnet/internal/invite"
)

// A phone camera finds a QR code by its three corner squares. Check the
// matrix the dashboard draws has them where a reader looks, is square, and
// is the same every time for the same link.
func TestInviteQRIsASquareCodeWithThreeFinders(t *testing.T) {
	link := invite.Link("https://control.example", "home", "mnet_"+strings.Repeat("A", 32))
	rows, err := inviteQR(link)
	if err != nil {
		t.Fatal(err)
	}
	size := len(rows)
	if size < 21 || (size-21)%4 != 0 {
		t.Fatalf("%d rows is not a QR code size", size)
	}
	for y, row := range rows {
		if len(row) != size {
			t.Fatalf("row %d has %d modules in a %d-row code", y, len(row), size)
		}
		if strings.Trim(row, "01") != "" {
			t.Fatalf("row %d holds something other than 0 and 1: %q", y, row)
		}
	}
	dark := func(x, y int) bool { return rows[y][x] == '1' }
	// A finder is a 7x7 dark square, a light ring inside it and a 3x3 dark
	// centre, with a light separator on the sides that face the code.
	finder := func(left, top int) bool {
		for y := -1; y <= 7; y++ {
			for x := -1; x <= 7; x++ {
				px, py := left+x, top+y
				if px < 0 || py < 0 || px >= size || py >= size {
					continue
				}
				ring := max(abs(x-3), abs(y-3))
				if dark(px, py) != (ring == 3 || ring <= 1) {
					return false
				}
			}
		}
		return true
	}
	for name, at := range map[string][2]int{"top left": {0, 0}, "top right": {size - 7, 0}, "bottom left": {0, size - 7}} {
		if !finder(at[0], at[1]) {
			t.Errorf("no finder pattern at the %s corner", name)
		}
	}
	if finder(size-7, size-7) {
		t.Error("a fourth finder at the bottom right would make the code unreadable")
	}
	// Timing lines run between the finders and alternate from dark.
	for i := 8; i < size-8; i++ {
		if dark(i, 6) != (i%2 == 0) || dark(6, i) != (i%2 == 0) {
			t.Fatalf("timing pattern broken at %d", i)
		}
	}
	// The one module every QR code has dark sits beside the bottom-left
	// finder. It pins rows to y and columns to x: a transposed matrix would
	// put a format bit there instead.
	if !dark(8, size-8) {
		t.Error("the fixed dark module is missing; rows and columns may be swapped")
	}
	again, err := inviteQR(link)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(rows, "\n") != strings.Join(again, "\n") {
		t.Error("the same link produced two different codes")
	}
	other, err := inviteQR(invite.Link("https://control.example", "home", "mnet_"+strings.Repeat("B", 32)))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(rows, "\n") == strings.Join(other, "\n") {
		t.Error("two different links produced the same code")
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
