//go:build !linux

package threexui

import (
	"context"
	"errors"
)

func DiscoverLocal(context.Context) (LocalDiscovery, error) {
	return LocalDiscovery{}, errors.New("automatic local 3x-ui discovery is currently supported on Linux only")
}
