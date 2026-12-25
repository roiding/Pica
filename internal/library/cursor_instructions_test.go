package library

import "testing"

func TestCutFront(t *testing.T) {
	for _, tc := range []struct{ in, front, body string }{
		{"", "", ""},
		{"text\n", "", "text\n"},
		{"---\na: 1\n---\nbody\n", "---\na: 1\n---\n", "body\n"},
		{"---\r\na: 1\r\n---\r\nbody\r\n", "---\na: 1\n---\n", "body\n"},
		{"---\n---\nbody\n", "---\n---\n", "body\n"},
		{"---\na: 1\n---", "---\na: 1\n---\n", ""},
		// a rule ending in a Markdown rule is not front matter to its end
		{"---\na: 1\n---\nbody\n\n---", "---\na: 1\n---\n", "body\n\n---"},
		{"---\nnever closed\n", "", "---\nnever closed\n"},
	} {
		front, body := cutFront(tc.in)
		if front != tc.front || body != tc.body {
			t.Errorf("cutFront(%q) = %q, %q; want %q, %q", tc.in, front, body, tc.front, tc.body)
		}
	}
}
