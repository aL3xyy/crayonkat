// Package elevate starts a copy of CrayonKat with admin rights. CrayonKat
// itself runs without them, because it serves a web page.
package elevate

import "errors"

// ErrDeclined means someone clicked No when Windows asked.
var ErrDeclined = errors.New("windows needs your OK")
