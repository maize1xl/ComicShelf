package scanner

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

// Two 2x2 PNG pages in a small LZMA2 solid stream, nested Unicode directory.
const sevenFixture = "N3q8ryccAATCySAruQAAAAAAAAAUAAAAAAAAANxnldbgAJMAS10ARJQFxHon9vfuiY5QkIizqtVQINjAFpYw+QNYmwuolI0nKc1RmP/PphrqgRB6KWtJpPmlOJbVXrRgpuA36LbSzlbRy+Kn1cXnQwAAAOAAcgBeXQAAgTMHrg/S6CW9QMCQ0v90oc2K2bqPmkojN5DwFuZbhR9D9wzALEmjbROL1DcCaY6GoyT3WE6L4TdwxzLUqwlS3HaJCZpUX2JvvzPr2kUpRBkDjbpODuQZ7VtToAAAABcGUwEJZgAHCwEAASEhARgMcwAA"
const sevenEncrypted = "N3q8ryccAATsqyf9AAEAAAAAAAAqAAAAAAAAAAJcCOU+1vlTNJG8glH/NxQMjlM40dHnh0Iaw58kH/3OscDRsW2VxxNjtWzmoyUwRe7k0x9qBz6DDMsw8wTzNRhwKV9BqQmYi4m+I4aJrUD9IG7WD8qyBaeCi47hzhzfHHTk/YRfwms5TYOMR2DdNFO8zMXAgSdzJ4S+1Ufi12sv73A6NkSaGk78O29RmysdsycguZeoMWKB95MhaE0+vzximxWYBrMf4BAQCqmi9dNhB7etqaDuTD0j+b9fHqksCOxtQKZn51SjPZzbk1/Ey82m60ULmznXsyVUfewCEDrssXPvn8YmELdeY4CjfFsgX0jx4S1Rdn/L2VwSnUJmwm6trsfAFwZgAQmAoAAHCwEAASQG8QcBElMPftgOxV3yCpGynUhJy7l29wyAlwAA"

func TestSevenZip(t *testing.T) {
	dir, err := Canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, encoded := range map[string]string{"漫画.cb7": sevenFixture, "加密.7z": sevenEncrypted} {
		b, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	items, err := Scan(t.Context(), dir)
	if err != nil || len(items) != 2 {
		t.Fatal(items, err)
	}
	for _, item := range items {
		if item.Path == "加密.7z" {
			if item.Issue == "" || item.Count != 0 {
				t.Fatal(item)
			}
			continue
		}
		if item.Format != "7Z" || item.Count != 2 || item.Issue != "" || item.Entries[0] != "卷1/2.png" {
			t.Fatal(item)
		}
		for _, entry := range item.Entries {
			if _, err := Cover(t.Context(), dir, item.Path, item.Format, entry); err != nil {
				t.Fatal(entry, err)
			}
		}
		after, err := os.ReadFile(filepath.Join(dir, item.Path))
		before, _ := base64.StdEncoding.DecodeString(sevenFixture)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("source changed", err)
		}
	}
	b, _ := base64.StdEncoding.DecodeString(sevenFixture)
	for i := 20; i < 28; i++ {
		b[i] = 255
	}
	if _, err := openSeven(t.Context(), bytes.NewReader(b), int64(len(b))); err == nil {
		t.Fatal("oversized header accepted")
	}
}
