package main

import (
	"comicshelf/internal/scanner"
	"testing"
)

func TestGroups(t *testing.T) {
	var books []*book
	for _, p := range []string{"作品 Vol_10.rar", "作品 Vol.02.zip", "作品 Vol.02.pdf", "作品 Vol.01.cbz", "另一本 第10.5话.zip"} {
		books = append(books, &book{Path: p, Metadata: scanner.Guess(p, "ZIP"), Pages: 3})
	}
	books = append(books, &book{Issue: "单张图片，待复核"})
	v := groupBooks(books)
	if len(v) != 2 {
		t.Fatal(len(v))
	}
	for _, s := range v {
		if s.Title == "作品" {
			if len(s.Books) != 4 || len(s.Gaps) != 1 || s.Pages != 12 || !s.Books[1].Duplicate || s.Books[3].Metadata.Number != "10" {
				t.Fatal(s)
			}
		}
	}
}
