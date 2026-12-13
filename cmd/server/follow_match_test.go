package main

import "testing"

func TestFollowRelease(t *testing.T) {
	for _, tc := range []struct{ title, name, kind, num string }{
		{"[简体] 银河 第十二卷", "银河", "卷", "12"}, {"【繁體】銀河 ０１～０５卷", "銀河", "卷", "1–5"}, {"银河 全12卷", "银河", "卷", "1–12"}, {"[Comic][银河][Vol.12]", "银河", "卷", "12"}, {"银河 第12巻", "银河", "卷", "12"}, {"银河 第123話", "银河", "话", "123"}, {"银河 ch.12.5", "银河", "话", "12.5"}, {"银河 Vol.2-Vol.5.cbz", "银河", "卷", "2–5"}, {"银河 番外篇2", "银河", "特别篇", "番外2"}, {"银河 特別篇", "银河", "特别篇", "特别篇"}, {"银河 2026 1080p 2GB", "", "", ""}, {"银河 5-2卷", "", "", ""}, {"银河2 第三卷", "银河2", "卷", "3"},
	} {
		name, r := parseRelease(tc.title)
		if name != tc.name || r.Kind != tc.kind || r.Number != tc.num {
			t.Errorf("%q -> %q %+v", tc.title, name, r)
		}
	}
	owned := []releaseNumber{{"卷", "1–12"}, {"话", "24"}, {"特别篇", "番外2"}}
	for _, r := range []releaseNumber{{"卷", "10"}, {"卷", "12"}, {"话", "23"}, {"特别篇", "番外2"}} {
		if r.newer(owned) {
			t.Errorf("already covered: %+v", r)
		}
	}
	for _, r := range []releaseNumber{{"卷", "13"}, {"卷", "1–14"}, {"话", "24.5"}, {"特别篇", "番外3"}} {
		if !r.newer(owned) {
			t.Errorf("missed %+v", r)
		}
	}
}
