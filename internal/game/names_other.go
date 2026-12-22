//go:build !windows

package game

import "errors"

func programNames() ([]string, error) { return nil, errors.ErrUnsupported }
