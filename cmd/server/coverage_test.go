package main

import (
	"comicshelf/internal/scanner"
	"strings"
	"testing"
)

func TestNumberCoverage(t *testing.T) {
	for _, s := range []string{"银河 第１卷至第５卷 合集", "银河 全五卷", "银河 [01～05卷]", "银河 1-5巻完結", "[Comic][银河][01～05卷]", "银河 Vol.1–5"} {
		m := scanner.Guess(s+".cbz", "CBZ")
		name, r := parseRelease(s)
		if name != "银河" || m.Author != "" || m.Title != name || m.Number != "1–5" || r.Number != m.Number || m.Kind != r.Kind {
			t.Errorf("%s: %+v %s %+v", s, m, name, r)
		}
	}
	owned := []releaseNumber{{"卷", "8–12"}, {"卷", "1–5"}, {"卷", "3–4"}, {"话", "2"}, {"话", "2.5"}, {"特别篇", "4"}}
	gaps := missingNumbers(owned)
	if strings.Join(gaps.labels(), ",") != "第 6–7 卷,第 1 话" {
		t.Fatal(gaps)
	}
	for n, want := range map[string]string{"4–6": "6", "6": "6", "7–13": "7", "1–12": "6–7", "9": "", "5–2": "", "6.5": ""} {
		if got := gaps.fills(releaseNumber{"卷", n}); got != want {
			t.Errorf("%s got %s", n, got)
		}
	}
}
