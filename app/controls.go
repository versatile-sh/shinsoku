package app

import (
	"strings"
	"unicode/utf8"
)

const (
	esc       = 0x1b
	bel       = 0x07
	c1CSI     = 0x9b
	c1OSC     = 0x9d
	c1ST      = 0x9c
	c1DCS     = 0x90
	c1SOS     = 0x98
	c1PM      = 0x9e
	c1APC     = 0x9f
	c1First   = 0x80
	c1Last    = 0x9f
	escCSI    = '['
	escOSC    = ']'
	escDCS    = 'P'
	escSOS    = 'X'
	escPM     = '^'
	escAPC    = '_'
	escST     = '\\'
	interLow  = 0x20
	interHigh = 0x2f
	finalLow  = 0x30
	finalHigh = 0x7e
	csiFinal  = 0x40
	csiLow    = 0x20
	csiHigh   = 0x3f
	del       = 0x7f
)

func stripControls(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == esc:
			i += n + escLen(s[i+n:])
		case r >= c1First && r <= c1Last:
			i += n + c1Len(r, s[i+n:])
		case r == '\t':
			b.WriteByte('\t')
			i += n
		case r < interLow || r == del:
			i += n
		default:
			b.WriteString(s[i : i+n])
			i += n
		}
	}
	return b.String()
}

func escLen(t string) int {
	if t == "" {
		return 0
	}
	switch c := t[0]; {
	case c == escCSI:
		return 1 + csiLen(t[1:])
	case c == escOSC:
		return 1 + stringLen(t[1:], true)
	case c == escDCS || c == escSOS || c == escPM || c == escAPC:
		return 1 + stringLen(t[1:], false)
	case c >= interLow && c <= interHigh:
		j := 0
		for j < len(t) && t[j] >= interLow && t[j] <= interHigh {
			j++
		}
		if j < len(t) && t[j] >= finalLow && t[j] <= finalHigh {
			j++
		}
		return j
	case c >= finalLow && c <= finalHigh:
		return 1
	}
	return 0
}

func c1Len(r rune, t string) int {
	switch r {
	case c1CSI:
		return csiLen(t)
	case c1OSC:
		return stringLen(t, true)
	case c1DCS, c1SOS, c1PM, c1APC:
		return stringLen(t, false)
	}
	return 0
}

func csiLen(t string) int {
	for j := 0; j < len(t); j++ {
		switch c := t[j]; {
		case c >= csiFinal && c <= finalHigh:
			return j + 1
		case c < csiLow || c > csiHigh:
			return j
		}
	}
	return len(t)
}

func stringLen(t string, belEnds bool) int {
	for j := 0; j < len(t); {
		r, n := utf8.DecodeRuneInString(t[j:])
		switch {
		case belEnds && r == bel:
			return j + n
		case r == c1ST:
			return j + n
		case r == esc && j+n < len(t) && t[j+n] == escST:
			return j + n + 1
		}
		j += n
	}
	return len(t)
}
