package app

import "testing"

func TestStripControlsRemovesEveryEscapeSequenceAndControl(t *testing.T) {
	cases := map[string]struct{ in, want string }{
		"plain":                     {"hello, wörld ✓", "hello, wörld ✓"},
		"tab kept":                  {"a\tb", "a\tb"},
		"csi color":                 {"\x1b[1;31mred\x1b[0m", "red"},
		"csi private and spaces":    {"\x1b[?25l\x1b[2 qx\x1b[?25h", "x"},
		"csi unterminated":          {"a\x1b[12;", "a"},
		"csi broken by a control":   {"a\x1b[1\nb", "ab"},
		"osc title ended by bel":    {"\x1b]0;title\x07text", "text"},
		"osc hyperlink ended by st": {"\x1b]8;;https://x.test\x1b\\link\x1b]8;;\x1b\\", "link"},
		"osc unterminated":          {"keep\x1b]0;lost", "keep"},
		"dcs":                       {"a\x1bPq#0;2;0;0;0\x1b\\b", "ab"},
		"sos pm apc":                {"\x1bXs\x1b\\\x1b^p\x1b\\\x1b_a\x1b\\z", "z"},
		"dcs ignores bel":           {"\x1bPx\x07y\x1b\\z", "z"},
		"single-char escapes":       {"\x1b7a\x1b8\x1bcb\x1b=\x1b>", "ab"},
		"charset designation":       {"\x1b(Bx\x1b)0y\x1b#8", "xy"},
		"lone escape at the end":    {"x\x1b", "x"},
		"escape before non-ascii":   {"\x1bé", "é"},
		"c0 controls":               {"a\x00b\x07c\x08d\re\x0bf\x0cg\x7fh", "abcdefgh"},
		"c1 csi":                    {"\u009b31mred\u009b0m", "red"},
		"c1 osc ended by c1 st":     {"\u009d0;t\u009cx", "x"},
		"c1 dcs ended by esc st":    {"\u0090q\x1b\\x", "x"},
		"c1 sos pm apc":             {"\u0098s\u009c\u009ep\u009c\u009fa\u009cz", "z"},
		"other c1 controls":         {"a\u0085b\u0084c\u009cd", "abcd"},
		"invalid utf-8 kept":        {"a\xffb", "a\xffb"},
	}
	for name, c := range cases {
		if got := stripControls(c.in); got != c.want {
			t.Errorf("%s: stripControls(%q) = %q, want %q", name, c.in, got, c.want)
		}
	}
}
