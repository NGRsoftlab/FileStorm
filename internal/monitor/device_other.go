//go:build !linux

package monitor

func backingDevice(path string) string { return "" }
