package fileconverters

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/chendingplano/shared/go/api/loggerutil"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

var markdownLogger = loggerutil.CreateDefaultLogger("20261207-847")

// ConvertMarkdownFile turns local Markdown into the canonical seven-column
// line format. It does not execute HTML, resolve links, or load external files.
// The returned filename is <outputDir>/<source stem>_markdown.txt, with an
// immutable .origin companion used by the existing document processors.
func ConvertMarkdownFile(source, outputDir string) (string, error) {
	data, err := os.ReadFile(source)
	if err != nil {
		return "", fmt.Errorf("read Markdown source: %w (MID-20261207-27)", err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return "", fmt.Errorf("Markdown source has no content (MID-20261207-30)")
	}
	parser := goldmark.New(goldmark.WithExtensions(extension.Table))
	document := parser.Parser().Parse(text.NewReader(data))
	var items []extractedOpenDataLine
	err = ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		kind, content := "", ""
		switch n := node.(type) {
		case *extast.Table:
			var rendered bytes.Buffer
			if err := parser.Renderer().Render(&rendered, data, n); err != nil {
				return ast.WalkStop, err
			}
			kind, content = "table", rendered.String()
		case *ast.Heading:
			kind, content = fmt.Sprintf("heading(%d)", n.Level), string(n.Lines().Value(data))
		case *ast.Paragraph, *ast.TextBlock:
			kind, content = "paragraph", string(node.Lines().Value(data))
			if _, ok := node.Parent().(*ast.ListItem); ok {
				kind = "list-item"
			}
		case *ast.CodeBlock, *ast.FencedCodeBlock:
			kind, content = "code", string(node.Lines().Value(data))
		case *ast.HTMLBlock:
			kind, content = "paragraph", string(n.Text(data))
		}
		if kind == "" {
			return ast.WalkContinue, nil
		}
		if strings.TrimSpace(content) != "" {
			items = append(items, extractedOpenDataLine{Page: "1", Type: kind, Content: content})
		}
		return ast.WalkSkipChildren, nil
	})
	if err != nil {
		return "", fmt.Errorf("convert Markdown blocks: %w (MID-20261207-68)", err)
	}
	if len(items) == 0 {
		return "", fmt.Errorf("Markdown source produced no text (MID-20261207-71)")
	}
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return "", fmt.Errorf("create Markdown artifact directory: %w (MID-20261207-74)", err)
	}
	output := filepath.Join(outputDir, strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))+"_markdown.txt")
	content := []byte(strings.Join(formatOpenDataLines(items), "\n") + "\n")
	if err := writeReadOnlyFile(output, content, 0644); err != nil {
		return "", fmt.Errorf("write Markdown line file: %w (MID-20261207-79)", err)
	}
	if err := writeReadOnlyFile(strings.TrimSuffix(output, ".txt")+".origin", content, 0444); err != nil {
		return "", fmt.Errorf("write Markdown origin: %w (MID-20261207-82)", err)
	}
	markdownLogger.Info("Markdown converted (MID-20261207-84)", "loc", "MID-20261207-84", "source", source, "line_file", output, "lines", len(items))
	return output, nil
}
