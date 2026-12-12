package scanner

import "testing"

func TestTitles(t *testing.T) {
	for _, v := range [][4]string{{"局长/琉璃川 Vol.01.zip", "琉璃川", "卷", "1"}, {"[作者][日常][角川][1-4未]/[Comic][日常][作者]Vol_04.rar", "日常", "卷", "4"}, {"作者/作品 第一卷.zip", "作品", "卷", "1"}, {"作品 第10.5話.cbz", "作品", "话", "10.5"}, {"[书名][作者][Vol.01-Vol.09]/Vol.02.cbz", "书名", "卷", "2"}, {"作品/Vol.01-Vol.03.cbz", "作品", "卷", "1–3"}, {"作品/Vol.01/Vol.01.pdf", "作品", "卷", "1"}, {"作品 2024.zip", "作品 2024", "单册", ""}, {"作品 番外.zip", "作品", "特别篇", "番外"}, {"[作品][某某][Chap.01-Chap.40].zip", "作品", "话", "1–40"}} {
		m := Guess(v[0], "ZIP")
		if m.Title != v[1] || m.Kind != v[2] || m.Number != v[3] {
			t.Errorf("%s: %+v", v[0], m)
		}
	}
}
