package domain

import "github.com/mdwitr0/kb/internal/enum"

type Match struct {
	RelPath   string
	Domain    string
	Kind      enum.Kind
	Title     string
	Heading   string
	StartLine int
	EndLine   int
	Score     float64
	Snippet   string
}
