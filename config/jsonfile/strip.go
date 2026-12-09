package jsonfile

// StripJSONC turns JSONC into JSON: it drops a byte order mark, blanks comments and removes trailing commas.
func StripJSONC(data []byte) ([]byte, error) { return stripJSONC(data) }
