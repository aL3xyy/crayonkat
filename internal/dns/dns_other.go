//go:build !windows

package dns

import (
	"context"
	"errors"
	"net/netip"
	"time"
)

// Supported is false here. Only Windows can so far.
func Supported() bool { return false }

// New is a switch that says it doesn't work here.
func New(path string, lookUp func(ctx context.Context, server string) (time.Duration, error)) *Switch {
	return newSwitch(path, nowhere{}, lookUp)
}

// RunHelper does nothing here.
func RunHelper(string) error { return errors.ErrUnsupported }

type nowhere struct{}

func (nowhere) card() (card, error)                      { return card{}, errors.ErrUnsupported }
func (nowhere) listed(netip.Addr) bool                   { return false }
func (nowhere) askClear() error                          { return errors.ErrUnsupported }
func (nowhere) remember() bool                           { return false }
func (nowhere) remembers() bool                          { return false }
func (nowhere) ask(string, []server, []netip.Addr) error { return errors.ErrUnsupported }
