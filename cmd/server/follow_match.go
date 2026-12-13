package main

import (
	"comicshelf/internal/scanner"
	"golang.org/x/text/unicode/norm"
	"regexp"
	"strconv"
	"strings"
)

const followNum = `([0-9]{1,6}(?:\.[0-9]{1,3})?|[零〇一二三四五六七八九十百两]{1,8})`

var (
	followEast    = regexp.MustCompile(`(全|第)?\s*` + followNum + `(?:\s*[-–—~至]\s*第?` + followNum + `)?\s*([卷巻册冊话話])$`)
	followWest    = regexp.MustCompile(`(?i)(vol(?:ume)?|ch(?:ap(?:ter)?)?)[. _-]*` + followNum + `(?:\s*[-–—~至]\s*(?:(?:vol(?:ume)?|ch(?:ap(?:ter)?)?)\.?)?\s*` + followNum + `)?$`)
	followSpecial = regexp.MustCompile(`(番外篇?|特别篇|特別篇|特典)\s*(\d*)$`)
	followTag     = regexp.MustCompile(`\[([^\[\]]+)\]`)
	followExt     = regexp.MustCompile(`(?i)\.(cb[rz]|zip|rar|pdf|epub)$`)
)

type releaseNumber struct{ Kind, Number string }

func (r releaseNumber) end() float64 {
	parts := strings.Split(rangeSeparators.Replace(r.Number), "–")
	if len(parts) > 2 {
		return 0
	}
	var last float64
	for _, s := range parts {
		n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil || !(n > 0 && n <= 999999) || n < last {
			return 0
		}
		last = n
	}
	return last
}
func followKey(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(norm.NFKC.String(s))), "")
}

// Only explicit sequence labels qualify. Keep the whole title to avoid matching sequels by substring.
func parseRelease(raw string) (string, releaseNumber) {
	s := strings.NewReplacer("【", "[", "】", "]", "《", "[", "》", "]").Replace(norm.NFKC.String(raw))
	s = followExt.ReplaceAllString(strings.TrimSpace(s), "")
	var labels []string
	s = followTag.ReplaceAllStringFunc(s, func(tag string) string {
		v := scanner.SequenceStem(tag[1 : len(tag)-1])
		prefix, _, _, collection := scanner.Collection(v)
		if collection && prefix == "" || followEast.FindString(v) == v || followWest.FindString(v) == v || followSpecial.FindString(v) == v {
			return " " + v + " "
		}
		labels = append(labels, v)
		return " "
	})
	s = scanner.SequenceStem(s)
	var r releaseNumber
	m := followEast.FindStringSubmatch(s)
	if m == nil {
		m = followWest.FindStringSubmatch(s)
	}
	if prefix, kind, num, ok := scanner.Collection(s); ok {
		r = releaseNumber{kind, num}
		s = prefix
		m = []string{""}
	} else if m != nil {
		r.Kind = "卷"
		if len(m) == 5 && strings.ContainsAny(m[4], "话話") || strings.HasPrefix(strings.ToLower(m[1]), "ch") {
			r.Kind = "话"
		}
		r.Number = scanner.Numeral(m[2])
		if m[3] != "" {
			r.Number += "–" + scanner.Numeral(m[3])
		} else if m[1] == "全" {
			r.Number = "1–" + r.Number
		}
		if r.end() == 0 {
			return "", releaseNumber{}
		}
	} else if m = followSpecial.FindStringSubmatch(s); m != nil {
		r = releaseNumber{"特别篇", strings.NewReplacer("特別", "特别", "番外篇", "番外").Replace(m[1]) + m[2]}
	} else {
		return "", r
	}
	name := strings.Trim(strings.TrimSuffix(s, m[0]), " ._-\t")
	if name == "" {
		for _, v := range labels {
			if ptLanguage("["+v+"]") == "unknown" && !strings.EqualFold(v, "comic") {
				name = v
				break
			}
		}
	}
	return followKey(name), r
}
func (r releaseNumber) newer(owned []releaseNumber) bool {
	for _, b := range owned {
		if b.Kind != r.Kind {
			continue
		}
		if r.Kind == "特别篇" {
			if b.Number == r.Number {
				return false
			}
		} else if b.end() >= r.end() {
			return false
		}
	}
	return true
}
