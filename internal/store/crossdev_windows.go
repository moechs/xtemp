//go:build windows

package store

import (
	"errors"
	"syscall"
)

func isCrossDeviceError(err error) bool {
	return errors.Is(err, syscall.Errno(17)) // ERROR_NOT_SAME_DEVICE
}
