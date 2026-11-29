//go:build !darwin && !windows && !linux

package main

import "errors"

func cmdHelper(_ []string) error {
	return errors.New("the helper is implemented for macOS only so far")
}
