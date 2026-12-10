package kbhandler

import (
	"archive/zip"
	"context"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSVGToWordDrawingMLFlowchart(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 600 780" width="600" height="780">
  <rect x="0" y="0" width="600" height="780" fill="#f5f4f0"/>
  <rect x="140" y="40" width="380" height="680" fill="none" stroke="#2b2b2b" stroke-width="2"/>
  <text x="330" y="62" text-anchor="middle" font-size="15" fill="#2b2b2b">采购合同</text>
  <line x1="140" y1="78" x2="520" y2="78" stroke="#2b2b2b" stroke-width="1.5"/>
  <rect x="180" y="130" width="120" height="44" rx="22" ry="22" fill="none" stroke="#2b2b2b" stroke-width="1.5"/>
  <text x="240" y="148" text-anchor="middle" font-size="12" fill="#2b2b2b">采购发起采购</text>
  <text x="240" y="164" text-anchor="middle" font-size="12" fill="#2b2b2b">合同</text>
  <line x1="240" y1="174" x2="240" y2="195" stroke="#2b2b2b" stroke-width="1.5" marker-end="url(#arrow)"/>
  <polygon points="240,195 300,230 240,265 180,230" fill="none" stroke="#2b2b2b" stroke-width="1.5"/>
  <text x="240" y="222" text-anchor="middle" font-size="11" fill="#2b2b2b">采购部门领导</text>
  <text x="240" y="236" text-anchor="middle" font-size="11" fill="#2b2b2b">审核</text>
  <path d="M300 230 H355 V290" fill="none" stroke="#2b2b2b" stroke-width="1.5" marker-end="url(#arrow)"/>
  <defs>
    <marker id="arrow" markerWidth="8" markerHeight="8" refX="7" refY="4" orient="auto">
      <path d="M0,0 L8,4 L0,8 Z" fill="#2b2b2b"/>
    </marker>
  </defs>
</svg>`

	nextID := 100
	drawingXML, err := svgToWordDrawingML([]byte(svg), 5334000, 6934200, 1, &nextID)
	if err != nil {
		t.Fatalf("svgToWordDrawingML failed: %v", err)
	}

	// Verify well-formed XML when wrapped with the document namespaces.
	wrapped := `<root xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" ` +
		`xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" ` +
		`xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" ` +
		`xmlns:wpg="` + nsWPG + `" xmlns:wps="` + nsWPS + `">` + drawingXML + `</root>`
	dec := xml.NewDecoder(strings.NewReader(wrapped))
	for {
		if _, err := dec.Token(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("generated DrawingML is not valid XML: %v\n%s", err, drawingXML)
		}
	}

	for _, want := range []string{
		"<wpg:wgp>",
		`prst="roundRect"`,
		`prst="diamond"`,
		`prst="line"`,
		"<a:custGeom>",
		`<a:tailEnd type="triangle"`,
		"<wps:txbx>",
		`wrap="square"`,
		"采购合同",
		"采购发起采购",
		"采购部门领导",
	} {
		if !strings.Contains(drawingXML, want) {
			t.Errorf("expected %q in generated DrawingML", want)
		}
	}
	if strings.Contains(drawingXML, `wrap="none"`) {
		t.Errorf("generated DrawingML must not use wrap=\"none\" (causes WPS Office to shrink shape width to text width)")
	}
}

func TestEnsureInputDocxConvertsSVGChartsToEditableShapes(t *testing.T) {
	if _, err := resolveToolBinary("pandoc", "/etc/profiles/per-user/cding/bin/pandoc", "/opt/homebrew/bin/pandoc", "/usr/local/bin/pandoc"); err != nil {
		t.Skip("pandoc not installed")
	}

	dir := t.TempDir()
	chartsDir := filepath.Join(dir, "charts")
	if err := os.MkdirAll(chartsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 400 300" width="400" height="300">
  <rect x="0" y="0" width="400" height="300" fill="white"/>
  <rect x="40" y="40" width="120" height="50" rx="10" fill="#eef4ff" stroke="#333" stroke-width="1.5"/>
  <text x="100" y="70" text-anchor="middle" font-size="14" fill="#111">Start</text>
  <line x1="160" y1="65" x2="230" y2="65" stroke="#333" stroke-width="1.5" marker-end="url(#arrow)"/>
  <polygon points="290,35 350,65 290,95 230,65" fill="none" stroke="#333" stroke-width="1.5"/>
  <text x="290" y="70" text-anchor="middle" font-size="12" fill="#111">Approve?</text>
  <defs><marker id="arrow" markerWidth="8" markerHeight="8" refX="7" refY="4" orient="auto"><path d="M0,0 L8,4 L0,8 Z" fill="#333"/></marker></defs>
</svg>`
	if err := os.WriteFile(filepath.Join(chartsDir, "chart-1.svg"), []byte(svg), 0o600); err != nil {
		t.Fatal(err)
	}
	mdPath := filepath.Join(dir, "diagram.md")
	md := "# Process\n\n![Chart 1](charts/chart-1.svg)\n\nCaption text.\n"
	if err := os.WriteFile(mdPath, []byte(md), 0o600); err != nil {
		t.Fatal(err)
	}

	docxPath, err := ensureInputDocx(context.Background(), mdPath, "diagram")
	if err != nil {
		t.Fatalf("ensureInputDocx failed: %v", err)
	}

	zr, err := zip.OpenReader(docxPath)
	if err != nil {
		t.Fatalf("open docx zip: %v", err)
	}
	defer zr.Close()

	var docXML string
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				t.Fatal(err)
			}
			docXML = string(b)
			break
		}
	}
	if docXML == "" {
		t.Fatal("missing word/document.xml")
	}

	// Ensure word/document.xml is well-formed XML.
	dec := xml.NewDecoder(strings.NewReader(docXML))
	for {
		if _, err := dec.Token(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("word/document.xml is not valid XML: %v", err)
		}
	}

	for _, want := range []string{
		`xmlns:wpg="` + nsWPG + `"`,
		`xmlns:wps="` + nsWPS + `"`,
		`xmlns:mc="` + nsMC + `"`,
		`<mc:AlternateContent><mc:Choice Requires="wps">`,
		"<wpg:wgp>",
		`prst="roundRect"`,
		`prst="diamond"`,
		`prst="line"`,
		`<a:tailEnd type="triangle"`,
		">Start</w:t>",
		">Approve?</w:t>",
		"<mc:Fallback>",
	} {
		if !strings.Contains(docXML, want) {
			t.Errorf("word/document.xml missing %q", want)
		}
	}
}
