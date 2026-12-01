// Package rag builds and searches the knowledge base the assistant grounds its answers in.
package rag

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/kherasam18/ran-insight/internal/model"
)

var headingRe = regexp.MustCompile(`^(#{1,3})\s+(.+?)\s*$`)

// ChunkMarkdown splits a markdown document at its headings, then splits long sections
// into pieces of about maxChars on paragraph boundaries. Each chunk's title is
// "Document title > Section heading" so a hit makes sense on its own.
func ChunkMarkdown(source, text string, maxChars int) []model.Chunk {
	if maxChars <= 0 {
		maxChars = 1200
	}
	docTitle := strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))
	type section struct {
		heading string
		body    strings.Builder
	}
	var sections []*section
	cur := &section{}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if m := headingRe.FindStringSubmatch(line); m != nil {
			if len(m[1]) == 1 {
				docTitle = m[2]
			}
			if strings.TrimSpace(cur.body.String()) != "" {
				sections = append(sections, cur)
			}
			cur = &section{heading: m[2]}
			continue
		}
		cur.body.WriteString(line)
		cur.body.WriteByte('\n')
	}
	if strings.TrimSpace(cur.body.String()) != "" {
		sections = append(sections, cur)
	}

	var chunks []model.Chunk
	for _, s := range sections {
		title := docTitle
		if s.heading != "" && s.heading != docTitle {
			title = docTitle + " > " + s.heading
		}
		for _, piece := range splitParagraphs(strings.TrimSpace(s.body.String()), maxChars) {
			chunks = append(chunks, model.Chunk{
				ID:      fmt.Sprintf("%s#%d", source, len(chunks)),
				Source:  source,
				Title:   title,
				Content: piece,
			})
		}
	}
	return chunks
}

func splitParagraphs(text string, maxChars int) []string {
	if len(text) <= maxChars {
		return []string{text}
	}
	var out []string
	var b strings.Builder
	for _, p := range strings.Split(text, "\n\n") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if b.Len() > 0 && b.Len()+len(p)+2 > maxChars {
			out = append(out, b.String())
			b.Reset()
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(p)
	}
	if b.Len() > 0 {
		out = append(out, b.String())
	}
	return out
}
