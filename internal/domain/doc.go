package domain

import "github.com/mdwitr0/kb/internal/enum"

type Section struct {
	Heading   string
	StartLine int
	EndLine   int
	Body      string
}

type Document struct {
	RelPath      string
	AbsPath      string
	Title        string
	Description  string
	Domain       string
	Kind         enum.Kind
	Status       enum.Status
	SupersededBy string
	Triggers     []string
	Anchors        []string
	VerifiedAt     string
	VerifiedCommit map[string]string
	SizeBytes      int64
	External     bool
	Sections     []Section
}
