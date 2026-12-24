package ping

import "golang.org/x/sys/windows"

// Moved is how many bytes an adapter, Route.Card, has received and sent since
// it was turned on. Windows counts them anyway, so asking sends nothing.
func Moved(card uint32) (in, out uint64, ok bool) {
	if card == 0 {
		return 0, 0, false
	}
	row := windows.MibIfRow2{InterfaceIndex: card}
	if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormal, &row); err != nil {
		return 0, 0, false
	}
	return row.InOctets, row.OutOctets, true
}
