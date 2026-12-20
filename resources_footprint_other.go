//go:build !darwin

package main

import "fmt"

func physicalFootprintBytes(pid int) (int64, error) {
	return 0, fmt.Errorf("physical footprint is unavailable on this platform")
}
