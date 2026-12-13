package scanner

import (
	"golang.org/x/text/unicode/norm"
	"regexp"
	"strconv"
	"strings"
)

const sequenceDigit = `([0-9]{1,6}|[零〇一二三四五六七八九十百两]{1,8})`

var (
	rangeLabel  = regexp.MustCompile(`第?\s*` + sequenceDigit + `\s*([卷巻册冊话話]?)\s*[-–—~至〜]\s*第?\s*` + sequenceDigit + `\s*([卷巻册冊话話])$`)
	fullLabel   = regexp.MustCompile(`全\s*` + sequenceDigit + `\s*([卷巻册冊话話])$`)
	sequenceEnd = regexp.MustCompile(`(?:合集|合订本|合訂本|完结|完結|\(完\)|\(全\))\s*$`)
)

// SequenceStem only strips a collection suffix after a numbered label.
func SequenceStem(raw string) string {
	s := strings.TrimSpace(norm.NFKC.String(raw))
	candidate := strings.TrimSpace(sequenceEnd.ReplaceAllString(s, ""))
	if east.MatchString(candidate) || numbering.MatchString(candidate) {
		s = candidate
	}
	return s
}
func sequenceTag(raw string) bool {
	v := SequenceStem(raw)
	if v == "" {
		return false
	}
	title, _, _, ok := Collection(v)
	return ok && title == "" || east.FindString(v) == v || numbering.FindString(v) == v
}
func Collection(raw string) (title, kind, number string, ok bool) {
	s := SequenceStem(raw)
	m := rangeLabel.FindStringSubmatch(s)
	if m == nil {
		v := fullLabel.FindStringSubmatch(s)
		if v == nil {
			return
		}
		m = []string{v[0], "1", "", v[1], v[2]}
	}
	chapter := strings.ContainsAny(m[4], "话話")
	if m[2] != "" && strings.ContainsAny(m[2], "话話") != chapter {
		return
	}
	a, _ := strconv.Atoi(Numeral(m[1]))
	b, _ := strconv.Atoi(Numeral(m[3]))
	if a < 1 || b < a || b > 999999 {
		return
	}
	title = cleanTitle(strings.TrimSuffix(s, m[0]))
	if strings.HasSuffix(title, ".") || strings.HasSuffix(title, "、") {
		return "", "", "", false
	}
	kind = "卷"
	if chapter {
		kind = "话"
	}
	number = strconv.Itoa(a)
	if b > a {
		number += "–" + strconv.Itoa(b)
	}
	return title, kind, number, true
}
