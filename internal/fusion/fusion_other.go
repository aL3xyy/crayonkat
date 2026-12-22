//go:build !windows

package fusion

import "context"

// New is a Net Fusion that says it doesn't work here. Only Windows can so far.
func New(ctx context.Context, path string) *Fusion { return newFusion(ctx, path, nil) }

// RunHelper does nothing here.
func RunHelper(string) error { return nil }
