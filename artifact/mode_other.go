//go:build !windows

package artifact

func onDisk(mode uint32) uint32 { return mode }
