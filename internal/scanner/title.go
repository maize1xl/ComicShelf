package scanner

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

type Metadata struct {
	Title     string `json:"title"`
	Author    string `json:"author"`
	Publisher string `json:"publisher"`
	Edition   string `json:"edition"`
	Number    string `json:"number"`
	Kind      string `json:"kind"`
	Language  string `json:"language"`
	Status    string `json:"status"`
	Group     string `json:"group"`
	Declared  string `json:"declared"`
	Origin    string `json:"origin"`
	Review    string `json:"review"`
}

var (
	bracket   = regexp.MustCompile(`\[([^\[\]]+)\]`)
	numbering = regexp.MustCompile(`(?i)(vol(?:ume)?|chap(?:ter)?|ch)[. _-]*(\d+(?:\.\d+)?)(?:\s*[-–—~～至〜]\s*(?:vol(?:ume)?|chap(?:ter)?|ch)?[. _]*(\d+(?:\.\d+)?))?\s*$`)
	east      = regexp.MustCompile(`第?([0-9]+(?:\.[0-9]+)?|[零〇一二三四五六七八九十百两]+)([卷巻册冊话話])$`)
	suffix    = regexp.MustCompile(`(?i)(?:\s+|_+|^)([上中下]?[册冊巻卷]?\s*)?\(?(\d{1,4})\)?(?:end)?$`)
	special   = regexp.MustCompile(`(?:^|\s+)(上|中|下|番外\d*|外传|外傳|特典)[册冊巻卷]?$`)
	declared  = regexp.MustCompile(`(?i)^(?:vol|chap|ch)[. _]*\d+|^\d+(?:-\d+)?(?:未|完)$`)
	publisher = regexp.MustCompile(`^(東立|东立|青文|尖端|角川|東販|东贩|盖亚文化|蓋亞文化|講談社|小学館|集英社|台灣角川|台灣東販)$`)
	endMark   = regexp.MustCompile(`(?i)\s*[(（](?:全|完)[)）].*$`)
)

// Numeral normalizes the Arabic or Chinese number in a volume label.
func Numeral(s string) string {
	if n, e := strconv.ParseFloat(s, 64); e == nil {
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	sum, n := 0, 0
	for _, r := range strings.NewReplacer("零", "〇", "两", "二").Replace(s) {
		switch r {
		case '十':
			sum += max(1, n) * 10
			n = 0
		case '百':
			sum += max(1, n) * 100
			n = 0
		default:
			i := strings.IndexRune("〇一二三四五六七八九", r)
			if i < 0 {
				return s
			}
			n = n*10 + i/3
		}
	}
	return strconv.Itoa(sum + n)
}
func cleanTitle(s string) string {
	return strings.Trim(strings.TrimPrefix(strings.TrimSpace(s), "(限)"), " _-")
}
func Guess(p, format string) Metadata {
	m := Metadata{Kind: "单册", Origin: "文件名"}
	base := path.Base(p)
	if format != "IMAGES" {
		base = strings.TrimSuffix(base, path.Ext(base))
	}
	parent := path.Dir(p)
	folder := path.Base(parent)
	if p == "." {
		base = "根目录图片"
	}
	if numbering.MatchString(folder) && numbering.FindString(folder) == folder {
		if !numbering.MatchString(base) {
			base = folder
		}
		folder = path.Base(path.Dir(parent))
	}
	tags := bracket.FindAllStringSubmatch(folder, -1)
	filetags := bracket.FindAllStringSubmatch(base, -1)
	if len(tags) == 0 {
		tags = filetags
	}
	var candidates []string
	comicTitle := ""
	if len(filetags) > 1 && strings.EqualFold(filetags[0][1], "comic") {
		comicTitle = filetags[1][1]
	}
	for _, t := range tags {
		x := strings.TrimSpace(t[1])
		switch {
		case sequenceTag(x):
			m.Declared = x
		case declared.MatchString(x):
			m.Declared = x
			if strings.HasSuffix(x, "完") {
				m.Status = "完结"
			} else if strings.HasSuffix(x, "未") {
				m.Status = "连载"
			}
		case publisher.MatchString(x):
			m.Publisher = x
		case x == "未完" || x == "完结" || x == "完結":
			m.Status = x
		case x == "电子版" || x == "電子版" || x == "BW" || x == "bili" || x == "Pubu":
			m.Edition = x
		case strings.EqualFold(x, "Comic") || x == "BL" || x == "ePub":
		case strings.Contains(x, "漢化") || strings.Contains(x, "汉化"):
			m.Group = x
		default:
			candidates = append(candidates, x)
		}
	}
	stem := endMark.ReplaceAllString(bracket.ReplaceAllString(base, ""), "")
	stem = SequenceStem(stem)
	for _, tag := range filetags {
		v := SequenceStem(tag[1])
		if sequenceTag(v) && !east.MatchString(stem) && !numbering.MatchString(stem) {
			stem = strings.TrimSpace(stem + " " + v)
			break
		}
	}
	if stem == "" && len(filetags) > 0 && declared.MatchString(filetags[len(filetags)-1][1]) {
		stem = filetags[len(filetags)-1][1]
	}
	prefix, unit, sequence, collection := Collection(stem)
	switch {
	case collection:
		stem, m.Kind, m.Number = prefix, unit, sequence
	case numbering.MatchString(stem):
		a := numbering.FindStringSubmatch(stem)
		stem = strings.TrimSuffix(stem, a[0])
		m.Kind = "卷"
		if strings.HasPrefix(strings.ToLower(a[1]), "ch") {
			m.Kind = "话"
		}
		m.Number = Numeral(a[2])
		if a[3] != "" {
			m.Number += "–" + Numeral(a[3])
		}
	case east.MatchString(stem):
		a := east.FindStringSubmatch(stem)
		if !strings.HasPrefix(a[0], "第") && a[0] != stem && !strings.ContainsAny(a[1], "0123456789") {
			break
		}
		stem = strings.TrimSuffix(stem, a[0])
		m.Kind = "卷"
		if strings.ContainsAny(a[2], "话話") {
			m.Kind = "话"
		}
		m.Number = Numeral(a[1])
	case special.MatchString(stem):
		a := special.FindStringSubmatch(stem)
		stem = strings.TrimSuffix(stem, a[0])
		m.Kind = "特别篇"
		m.Number = a[1]
	case suffix.MatchString(stem) && m.Declared != "" && strings.ContainsAny(m.Declared, "-完未"):
		a := suffix.FindStringSubmatch(stem)
		stem = strings.TrimSuffix(stem, a[0])
		m.Kind = "卷"
		m.Number = Numeral(a[2])
	}
	stem = cleanTitle(stem)
	m.Title = stem
	if len(candidates) > 0 {
		title := candidates[0]
		for _, x := range candidates {
			if x == comicTitle || strings.EqualFold(x, stem) || stem != "" && strings.HasPrefix(x, stem) && utf8.RuneCountInString(stem) >= 2 {
				title = x
				break
			}
		}
		if comicTitle != "" {
			title = comicTitle
		}
		if stem == "" || comicTitle != "" || strings.HasPrefix(title, stem) || m.Declared != "" && strings.HasPrefix(base, "[") {
			m.Title = title
			m.Origin = "目录与文件名"
		}
		if len(candidates) > 1 {
			if title == candidates[0] {
				m.Author = candidates[1]
			} else {
				m.Author = candidates[0]
			}
			if stem == "" && comicTitle == "" && m.Declared == "" {
				m.Review = "书名与作者待核对"
			}
		}
	}
	if m.Title == "" {
		m.Title = folder
		m.Origin = "目录"
	}
	if m.Title == "." || m.Title == "" {
		m.Title = base
		m.Review = "缺少作品名"
	}
	if m.Kind == "单册" && m.Declared != "" && strings.Contains(m.Declared, "完") && m.Declared != "1完" {
		m.Review = "未标卷号"
	}
	return m
}
