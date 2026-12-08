package jsonfile

import (
	"errors"
)

var errComment = errors.New("a /* comment is never closed (fix: close it with */)")

func stripJSONC(data []byte) ([]byte, error) {
	out := make([]byte, 0, len(data))
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		data = data[3:]
	}
	for i := 0; i < len(data); i++ {
		c := data[i]
		switch {
		case c == '"':
			j := stringEnd(data, i)
			out = append(out, data[i:j]...)
			i = j - 1
		case c == '/' && i+1 < len(data) && data[i+1] == '/':
			for i < len(data) && data[i] != '\n' {
				out = append(out, ' ')
				i++
			}
			i--
		case c == '/' && i+1 < len(data) && data[i+1] == '*':
			end := indexFrom(data, i+2, "*/")
			if end < 0 {
				return nil, errComment
			}
			for ; i < end+2; i++ {
				out = append(out, blank(data[i]))
			}
			i--
		case c == ',' && closesNext(data, i+1):
			out = append(out, ' ')
		default:
			out = append(out, c)
		}
	}
	return out, nil
}

func blank(c byte) byte {
	if c == '\n' {
		return c
	}
	return ' '
}

func stringEnd(data []byte, start int) int {
	for i := start + 1; i < len(data); i++ {
		switch data[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return len(data)
}

func indexFrom(data []byte, from int, sep string) int {
	for i := from; i+len(sep) <= len(data); i++ {
		if string(data[i:i+len(sep)]) == sep {
			return i
		}
	}
	return -1
}

func closesNext(data []byte, from int) bool {
	for i := from; i < len(data); i++ {
		switch data[i] {
		case ' ', '\t', '\r', '\n':
		case '/':
			if i+1 < len(data) && data[i+1] == '/' {
				for i < len(data) && data[i] != '\n' {
					i++
				}
			} else if i+1 < len(data) && data[i+1] == '*' {
				end := indexFrom(data, i+2, "*/")
				if end < 0 {
					return false
				}
				i = end + 1
			} else {
				return false
			}
		case '}', ']':
			return true
		default:
			return false
		}
	}
	return false
}
