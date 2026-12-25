package serverconf

import "strings"

// Keep returns the active lines of raw whose directive is in names, with
// their inline blocks (<ca>…</ca>), in order. Everything else is left out.
func Keep(raw string, names ...string) []string {
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	var out []string
	block, keep := "", false
	for _, t := range strings.Split(raw, "\n") {
		s := strings.TrimSpace(t)
		if block != "" {
			if keep {
				out = append(out, s)
			}
			if s == "</"+block+">" {
				block = ""
			}
			continue
		}
		if s == "" || s[0] == '#' || s[0] == ';' {
			continue
		}
		if len(s) > 2 && s[0] == '<' && s[1] != '/' && s[len(s)-1] == '>' {
			block = s[1 : len(s)-1]
			if keep = want[block]; keep {
				out = append(out, s)
			}
			continue
		}
		if want[strings.Fields(s)[0]] {
			out = append(out, s)
		}
	}
	return out
}
