package fileconverters

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/net/html"
)

// ConvertTypstFile compiles Typst to HTML and emits the standard line format.
// HTML output has no physical page coordinates, so each line uses page 1 and an empty box.
func ConvertTypstFile(ctx context.Context, source, outputDir string) (string, error) {
	source, err := filepath.Abs(source)
	if err != nil {
		return "", fmt.Errorf("resolve Typst source: %w (MID-20261206-21)", err)
	}
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return "", fmt.Errorf("create artifact directory: %w (MID-20261206-24)", err)
	}
	// Restrict Typst's filesystem root to the uploaded file: the staging directory
	// contains other users' files and must not be readable through #read or #import.
	sandbox, err := os.MkdirTemp("", "typst-input-*")
	if err != nil {
		return "", fmt.Errorf("create Typst working directory: %w (MID-20261206-30)", err)
	}
	defer os.RemoveAll(sandbox)
	contents, err := os.ReadFile(source)
	if err != nil {
		return "", fmt.Errorf("read Typst source: %w (MID-20261206-35)", err)
	}
	input := filepath.Join(sandbox, filepath.Base(source))
	if err := os.WriteFile(input, contents, 0600); err != nil {
		return "", fmt.Errorf("copy Typst source: %w (MID-20261206-39)", err)
	}
	temp, err := os.CreateTemp(outputDir, ".typst-*.html")
	if err != nil {
		return "", fmt.Errorf("create temporary HTML: %w (MID-20261206-43)", err)
	}
	tempPath := temp.Name()
	temp.Close()
	defer os.Remove(tempPath)
	cmd := exec.CommandContext(ctx, "typst", "compile", "--features", "html", "--format", "html", "--root", sandbox, input, tempPath)
	if output, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("compile Typst document: %s: %w (MID-20261206-50)", strings.TrimSpace(string(output)), err)
	}
	data, err := os.ReadFile(tempPath)
	if err != nil {
		return "", fmt.Errorf("read Typst HTML: %w (MID-20261206-54)", err)
	}
	root, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("parse Typst HTML: %w (MID-20261206-58)", err)
	}
	var items []extractedOpenDataLine
	headingCount := 0
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			kind := ""
			switch n.Data {
			case "p", "pre":
				kind = "paragraph"
			case "h1", "h2", "h3", "h4", "h5", "h6":
				kind = "heading(" + n.Data[1:] + ")"
				headingCount++
			case "li":
				kind = "list-item"
			case "table":
				kind = "table"
			}
			if kind != "" {
				var content string
				if kind == "table" {
					var b bytes.Buffer
					_ = html.Render(&b, n)
					content = b.String()
				} else {
					var collect func(*html.Node)
					var b strings.Builder
					collect = func(c *html.Node) {
						if c.Type == html.TextNode {
							b.WriteString(c.Data)
						}
						for child := c.FirstChild; child != nil; child = child.NextSibling {
							collect(child)
						}
					}
					collect(n)
					content = strings.TrimSpace(b.String())
				}
				if content != "" {
					items = append(items, extractedOpenDataLine{Page: "1", Type: kind, Content: content})
				}
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	query := exec.CommandContext(ctx, "typst", "query", "--root", sandbox, input, "heading")
	queried, err := query.Output()
	if err != nil {
		return "", fmt.Errorf("query Typst headings: %w (MID-20261206-11)", err)
	}
	var headings []json.RawMessage
	if err := json.Unmarshal(queried, &headings); err != nil {
		return "", fmt.Errorf("decode Typst headings: %w (MID-20261206-15)", err)
	}
	if headingCount != len(headings) {
		return convertTypstViaPDF(ctx, input, sandbox, source, outputDir)
	}
	if len(items) == 0 {
		return "", fmt.Errorf("Typst document produced no text (MID-20261206-21)")
	}
	lines := formatOpenDataLines(items)
	content := []byte(strings.Join(lines, "\n") + "\n")
	path := filepath.Join(outputDir, strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))+"_typst.txt")
	if err := os.WriteFile(path, content, 0644); err != nil {
		return "", fmt.Errorf("write Typst line file: %w (MID-20261206-27)", err)
	}
	if err := writeReadOnlyFile(strings.TrimSuffix(path, ".txt")+".origin", content, 0444); err != nil {
		return "", fmt.Errorf("write Typst origin: %w (MID-20261206-30)", err)
	}
	return path, nil
}

// convertTypstViaPDF handles show rules that erase headings in Typst's HTML
// export. It reuses the same OpenData JSON-to-line converter used for PDFs.
func convertTypstViaPDF(ctx context.Context, input, sandbox, source, outputDir string) (string, error) {
	jar := strings.TrimSpace(os.Getenv("OPENDATA_JAR_PATH"))
	if jar == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("locate OpenDataLoader: %w (MID-20261206-42)", err)
		}
		jar = filepath.Join(home, "Workspace", "ThirdParty", "opendataloader-pdf", "python", "opendataloader-pdf", "src", "opendataloader_pdf", "jar", "opendataloader-pdf-cli.jar")
	}
	if _, err := os.Stat(jar); err != nil {
		return "", fmt.Errorf("OpenDataLoader is required for styled Typst headings; set OPENDATA_JAR_PATH: %w (MID-20261206-47)", err)
	}
	pdf := filepath.Join(sandbox, "typst.pdf")
	cmd := exec.CommandContext(ctx, "typst", "compile", "--root", sandbox, input, pdf)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("compile Typst PDF: %s: %w (MID-20261206-52)", strings.TrimSpace(string(out)), err)
	}
	cmd = exec.CommandContext(ctx, "java", "-jar", jar, pdf, "--output-dir", sandbox, "--format", "json", "--image-output", "off", "--quiet")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("extract Typst PDF: %s: %w (MID-20261206-56)", strings.TrimSpace(string(out)), err)
	}
	converted, err := ConvertOpenDataFile(filepath.Join(sandbox, "typst.json"))
	if err != nil {
		return "", fmt.Errorf("convert Typst PDF output: %w (MID-20261206-60)", err)
	}
	content, err := os.ReadFile(converted)
	if err != nil {
		return "", fmt.Errorf("read converted Typst lines: %w (MID-20261206-64)", err)
	}
	if len(content) == 0 {
		return "", fmt.Errorf("Typst PDF produced no text (MID-20261206-67)")
	}
	path := filepath.Join(outputDir, strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))+"_typst.txt")
	if err := os.WriteFile(path, content, 0644); err != nil {
		return "", fmt.Errorf("write Typst lines: %w (MID-20261206-71)", err)
	}
	if err := writeReadOnlyFile(strings.TrimSuffix(path, ".txt")+".origin", content, 0444); err != nil {
		return "", fmt.Errorf("write Typst origin: %w (MID-20261206-74)", err)
	}
	return path, nil
}
