package text

import "testing"

func TestVisible(t *testing.T) {
	for in, want := range map[string]string{
		"rm -rf x\x1b[2K\recho ok": `rm -rf x\x1b[2K\x0decho ok`,
		"a\u202eb\u200bc":          `a\u202eb\u200bc`,
		"Café\tx\ny":               "Café    x\ny",
		"\xff":                     `\xff`,
	} {
		if got := Visible(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestLog(t *testing.T) {
	for in, want := range map[string]string{
		"plain":                          "plain",
		"plain\r":                        "plain",
		"10%\r20%\r30%":                  "30%",
		"\x1b[32mok\x1b[0m":              "\x1b[32mok\x1b[0m\x1b[m",
		"a\x1b[2Jb\x1b[10;5Hc":           "abc",
		"\x1b]0;title\x07x":              "x",
		"\x1b]8;;http://a\x1b\\link":     "link",
		"\x1b[>4;2mx\x1b(By\x1b7z\x1b":   "xyz",
		"a\tb":                           "a       b",
		"bell\x07\x08":                   "bell",
		"\xc3\xa9\xff":                   "é\uFFFD",
		"\x1b[31":                        "",
		"\x1b]52;c;unterminated payload": "",
	} {
		if got := Log(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}
