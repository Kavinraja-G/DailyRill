package xmlclean

import "testing"

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"":                              "",
		"\uFEFF \r\n<a>é\t\n</a>":       "<a>é\t\n</a>",
		"\x00\uFEFF<a>x\x0b\x1by</a>\n": "<a>xy</a>\n",
	} {
		if got := string(Clean([]byte(in))); got != want {
			t.Errorf("%q became %q", in, got)
		}
	}
}
