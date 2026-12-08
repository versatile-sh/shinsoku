package artifact

func onDisk(mode uint32) uint32 {
	if mode&0o200 != 0 {
		return 0o666
	}
	return 0o444
}
