package main

import (
	"sort"
	"strconv"
	"strings"
)

// Use closed integer intervals. Fractional chapters are individual releases,
// never evidence for missing fractional chapters or a complete anthology.
type span struct{ lo, hi int }

var rangeSeparators = strings.NewReplacer("-", "–", "~", "–", "～", "–", "至", "–", "—", "–", "〜", "–")

func (r releaseNumber) interval() (span, bool) {
	if r.Kind != "卷" && r.Kind != "话" {
		return span{}, false
	}
	a, b, ok := strings.Cut(rangeSeparators.Replace(r.Number), "–")
	if !ok {
		b = a
	}
	lo, e := strconv.Atoi(strings.TrimSpace(a))
	hi, f := strconv.Atoi(strings.TrimSpace(b))
	return span{lo, hi}, e == nil && f == nil && lo > 0 && hi >= lo && hi <= 999999
}
func (s span) String() string {
	if s.lo == s.hi {
		return strconv.Itoa(s.lo)
	}
	return strconv.Itoa(s.lo) + "–" + strconv.Itoa(s.hi)
}

type gapsByKind map[string][]span

func missingNumbers(owned []releaseNumber) gapsByKind {
	gaps := gapsByKind{}
	for _, kind := range []string{"卷", "话"} {
		var sorted []span
		for _, r := range owned {
			if s, ok := r.interval(); ok && r.Kind == kind {
				sorted = append(sorted, s)
			}
		}
		sort.Slice(sorted, func(i, j int) bool { return sorted[i].lo < sorted[j].lo })
		next := 1
		for _, s := range sorted {
			if s.lo > next {
				gaps[kind] = append(gaps[kind], span{next, s.lo - 1})
			}
			next = max(next, s.hi+1)
		}
	}
	return gaps
}
func (g gapsByKind) labels() []string {
	out := []string{}
	for _, kind := range []string{"卷", "话"} {
		for _, s := range g[kind] {
			out = append(out, "第 "+s.String()+" "+kind)
		}
	}
	return out
}
func (g gapsByKind) fills(r releaseNumber) string {
	s, ok := r.interval()
	if !ok {
		return ""
	}
	var parts []string
	for _, gap := range g[r.Kind] {
		if gap.lo > s.hi {
			break
		}
		if gap.hi >= s.lo {
			parts = append(parts, span{max(gap.lo, s.lo), min(gap.hi, s.hi)}.String())
		}
	}
	return strings.Join(parts, "、")
}
func (r releaseNumber) needed(owned []releaseNumber) bool {
	return r.Kind != "" && (r.newer(owned) || missingNumbers(owned).fills(r) != "")
}
