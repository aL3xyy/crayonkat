//go:build !windows

package tunnel

import (
	"context"
	"errors"
)

// Supported is false: the page for it only works on Windows so far.
func Supported() bool { return false }

// New is a tunnel that's off. Only the local proxy works here.
func New(ctx context.Context, path string) *Switch {
	return newSwitch(ctx, path, system{
		register: func(ctx context.Context) (account, error) { return registerAt(ctx, registerURL) },
		known:    func(ctx context.Context, a account) bool { return knownAt(ctx, registerURL, a) },
		all: func(context.Context, account, Mode, func(error)) (running, error) {
			return nil, errors.ErrUnsupported
		},
		proxy: startProxy,
		check: func(ctx context.Context) error { return opens(ctx, nil) },
		vpn:   func() bool { return false },
		only6: func() bool { return false },
	})
}

// RunHelper is the copy of CrayonKat with admin rights.
func RunHelper(string) error { return errors.ErrUnsupported }
