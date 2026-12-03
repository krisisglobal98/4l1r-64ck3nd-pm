package phone

import (
	"strings"
	"unicode"
)

// One search box looks in names, numbers, job titles, units and their aliases, buildings and service contacts at
// once (concept §5). Words are compared after norm: lower case, accents and titles dropped, old spellings made one
// (oe→u, dj→j, tj→c, ch→kh) and y read as i, so "andy", "Andi" and "Dr. Andi, S.Kom" meet. Every query word must
// start a word of the entry, or be one letter away from it when four letters or longer ("gunawn").

// titles are academic and honorific titles left out of names before comparing.
var titles = map[string]bool{
	"dr": true, "drs": true, "dra": true, "ir": true, "h": true, "hj": true, "prof": true, "st": true, "se": true, "sh": true,
	"mm": true, "mt": true, "msi": true, "mba": true, "skom": true, "ssi": true, "spd": true, "amd": true, "ak": true, "mh": true,
	"msc": true, "bsc": true, "phd": true, "mkom": true, "sked": true, "ssos": true, "sip": true, "mpd": true, "skm": true,
	"bapak": true, "pak": true, "ibu": true, "bu": true,
}

var spellings = strings.NewReplacer("oe", "u", "dj", "j", "tj", "c", "ch", "kh", "y", "i")

// norm splits s into comparable words.
func norm(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return unicode.IsSpace(r) || r == ',' || r == '/' || r == '-' || r == '(' || r == ')' || r == '·'
	}) {
		var b strings.Builder
		for _, r := range w {
			switch {
			case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
				b.WriteRune(r)
			case r == 'é' || r == 'è' || r == 'ê' || r == 'ë':
				b.WriteRune('e')
			case r == 'á' || r == 'à' || r == 'â' || r == 'ä':
				b.WriteRune('a')
			case r == 'ó' || r == 'ö' || r == 'ô':
				b.WriteRune('o')
			case r == 'ú' || r == 'ü' || r == 'û':
				b.WriteRune('u')
			case r == 'í' || r == 'ï':
				b.WriteRune('i')
			}
		}
		x := b.String()
		if x == "" || titles[x] {
			continue
		}
		out = append(out, spellings.Replace(x))
	}
	return out
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// Match strength of one query word against one word.
const (
	noMatch = iota
	inWord  // inside a word ("gunawan" ← "wan"), three letters or more
	typo    // one letter away from the start of the word
	prefix  // the word starts with it
	exact
)

func wordMatch(q, w string) int {
	switch {
	case q == w:
		return exact
	case strings.HasPrefix(w, q):
		return prefix
	case len(q) >= 4 && nearPrefix(q, w):
		return typo
	case len(q) >= 3 && strings.Contains(w, q):
		return inWord
	}
	return noMatch
}

// nearPrefix reports whether q is one edit (change, insert, delete) away from a prefix of w.
func nearPrefix(q, w string) bool {
	for _, n := range []int{len(q) - 1, len(q), len(q) + 1} {
		if n > 0 && n <= len(w) && editDistance(q, w[:n]) <= 1 {
			return true
		}
	}
	return false
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// entry is one searchable thing: its name words and its other words (job title, unit, aliases, building).
type entry struct {
	name  []string
	other []string
}

// score is how well the query words match e (0: not at all). Every query word must match some word; a match in the
// name counts more than one elsewhere, and a name starting with the first query word most of all.
func (e entry) score(q []string) int {
	if len(q) == 0 {
		return 0
	}
	total := 0
	for i, t := range q {
		best, inName := noMatch, false
		for j, w := range e.name {
			m := wordMatch(t, w)
			if m == noMatch {
				continue
			}
			if i == 0 && j == 0 && m >= prefix {
				total += 60 // the name starts with what was typed first
			}
			if m > best || m == best && !inName {
				best, inName = m, true
			}
		}
		for _, w := range e.other {
			if m := wordMatch(t, w); m > best {
				best, inName = m, false
			}
		}
		if best == noMatch {
			return 0
		}
		pts := map[int]int{exact: 40, prefix: 30, typo: 12, inWord: 8}[best]
		if inName {
			pts *= 2
		}
		total += pts
	}
	return total
}

func words(parts ...string) []string {
	var out []string
	for _, p := range parts {
		out = append(out, norm(p)...)
	}
	return out
}
