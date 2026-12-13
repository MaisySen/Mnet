package control

import "rsc.io/qr"

// inviteQR returns the QR code for an invite link as one string of '0' and
// '1' per row, '1' for a dark module, with no quiet zone: the page that
// draws it adds the light border a camera needs.
//
// Level M recovers a code with about 15% of it unreadable. An invite is
// shown on a screen and scanned once, so that is enough, and it keeps the
// code small enough to scan from a phone held at arm's length.
func inviteQR(link string) ([]string, error) {
	code, err := qr.Encode(link, qr.M)
	if err != nil {
		return nil, err
	}
	rows := make([]string, code.Size)
	row := make([]byte, code.Size)
	for y := range rows {
		for x := range row {
			row[x] = '0'
			if code.Black(x, y) {
				row[x] = '1'
			}
		}
		rows[y] = string(row)
	}
	return rows, nil
}
