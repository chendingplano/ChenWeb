package kbhandler

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	nsMC  = "http://schemas.openxmlformats.org/markup-compatibility/2006"
	nsWPG = "http://schemas.microsoft.com/office/word/2010/wordprocessingGroup"
	nsWPS = "http://schemas.microsoft.com/office/word/2010/wordprocessingShape"
	nsA   = "http://schemas.openxmlformats.org/drawingml/2006/main"

	// Max diagram extents on a standard letter/A4 page with 1-inch margins (~6.3 in x 8.4 in).
	maxDocxDiagramWidthEMU  = 5800000.0
	maxDocxDiagramHeightEMU = 7680000.0
	emuPerSVGUnitDefault    = 9525.0 // 1 CSS px at 96 DPI
	emuPerPoint             = 12700.0
)

var (
	reDrawingBlock = regexp.MustCompile(`(?s)<w:drawing\b[^>]*>.*?</w:drawing>`)
	reRelEmbed     = regexp.MustCompile(`\br:embed="([^"]+)"`)
	reExtentAttr   = regexp.MustCompile(`<wp:extent\b[^>]*\bcx="(\d+)"[^>]*\bcy="(\d+)"`)
	reDocOpenTag   = regexp.MustCompile(`<w:document\b[^>]*>`)
	reNumericID    = regexp.MustCompile(`\bid="(\d+)"`)
	reNumber       = regexp.MustCompile(`[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?`)
	reTransform    = regexp.MustCompile(`([a-zA-Z]+)\s*\(([^)]*)\)`)
	reRGBColor     = regexp.MustCompile(`(?i)^rgb\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)\s*\)$`)
)

type relsDoc struct {
	Relationships []struct {
		ID     string `xml:"Id,attr"`
		Target string `xml:"Target,attr"`
	} `xml:"Relationship"`
}

// convertDocxSVGsToEditableShapes replaces embedded SVG pictures in a .docx
// archive with native Word DrawingML grouped shapes (<wpg:wgp> + <wps:wsp>)
// wrapped in <mc:AlternateContent>, preserving the original SVG drawing in
// <mc:Fallback> for viewers that do not support DrawingML shapes.
func convertDocxSVGsToEditableShapes(docxPath string) (int, error) {
	r, err := zip.OpenReader(docxPath)
	if err != nil {
		return 0, err
	}
	defer r.Close()

	entries := make(map[string][]byte, len(r.File))
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			return 0, err
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return 0, err
		}
		entries[f.Name] = data
	}

	relsRaw, ok := entries["word/_rels/document.xml.rels"]
	if !ok {
		return 0, nil
	}
	var rels relsDoc
	if err := xml.Unmarshal(relsRaw, &rels); err != nil {
		return 0, fmt.Errorf("parse document.xml.rels failed: %w", err)
	}
	svgByRelID := make(map[string][]byte)
	for _, rel := range rels.Relationships {
		target := strings.TrimSpace(rel.Target)
		if !strings.HasSuffix(strings.ToLower(target), ".svg") {
			continue
		}
		zipKey := path.Clean("word/" + strings.TrimPrefix(target, "/"))
		if svgBytes, exists := entries[zipKey]; exists && len(svgBytes) > 0 {
			svgByRelID[rel.ID] = svgBytes
		}
	}
	if len(svgByRelID) == 0 {
		return 0, nil
	}

	docRaw, ok := entries["word/document.xml"]
	if !ok {
		return 0, nil
	}
	docXML := string(docRaw)

	nextID := maxNumericID(docXML) + 100
	converted := 0
	var convErr error

	updatedDoc := reDrawingBlock.ReplaceAllStringFunc(docXML, func(drawing string) string {
		if convErr != nil {
			return drawing
		}
		var svgBytes []byte
		for _, m := range reRelEmbed.FindAllStringSubmatch(drawing, -1) {
			if data, found := svgByRelID[m[1]]; found {
				svgBytes = data
				break
			}
		}
		if len(svgBytes) == 0 {
			return drawing
		}
		var hintCX, hintCY float64
		if ext := reExtentAttr.FindStringSubmatch(drawing); len(ext) == 3 {
			if cx, err := strconv.ParseFloat(ext[1], 64); err == nil {
				hintCX = cx
			}
			if cy, err := strconv.ParseFloat(ext[2], 64); err == nil {
				hintCY = cy
			}
		}
		converted++
		groupDrawing, err := svgToWordDrawingML(svgBytes, hintCX, hintCY, converted, &nextID)
		if err != nil {
			// Fall back to leaving the original SVG image untouched if this SVG cannot be parsed.
			converted--
			return drawing
		}
		return `<mc:AlternateContent><mc:Choice Requires="wps">` + groupDrawing + `</mc:Choice><mc:Fallback>` + drawing + `</mc:Fallback></mc:AlternateContent>`
	})

	if convErr != nil {
		return 0, convErr
	}
	if converted == 0 {
		return 0, nil
	}
	updatedDoc = ensureDrawingMLNamespaces(updatedDoc)
	entries["word/document.xml"] = []byte(updatedDoc)

	tmpZip := docxPath + ".shapes.tmp"
	outFile, err := os.Create(tmpZip)
	if err != nil {
		return 0, err
	}
	w := zip.NewWriter(outFile)
	writeErr := func() error {
		for _, f := range r.File {
			data := entries[f.Name]
			hdr := f.FileHeader
			hdr.UncompressedSize64 = uint64(len(data))
			fw, err := w.CreateHeader(&hdr)
			if err != nil {
				return err
			}
			if _, err := fw.Write(data); err != nil {
				return err
			}
		}
		return nil
	}()
	closeErr := w.Close()
	fileCloseErr := outFile.Close()
	if writeErr != nil || closeErr != nil || fileCloseErr != nil {
		os.Remove(tmpZip)
		if writeErr != nil {
			return 0, writeErr
		}
		if closeErr != nil {
			return 0, closeErr
		}
		return 0, fileCloseErr
	}
	if err := os.Rename(tmpZip, docxPath); err != nil {
		os.Remove(tmpZip)
		return 0, err
	}
	return converted, nil
}

func maxNumericID(xmlStr string) int {
	maxID := 1000
	for _, m := range reNumericID.FindAllStringSubmatch(xmlStr, -1) {
		if v, err := strconv.Atoi(m[1]); err == nil && v > maxID {
			maxID = v
		}
	}
	return maxID
}

func ensureDrawingMLNamespaces(docXML string) string {
	return reDocOpenTag.ReplaceAllStringFunc(docXML, func(tag string) string {
		add := ""
		if !strings.Contains(tag, "xmlns:mc=") {
			add += ` xmlns:mc="` + nsMC + `"`
		}
		if !strings.Contains(tag, "xmlns:wpg=") {
			add += ` xmlns:wpg="` + nsWPG + `"`
		}
		if !strings.Contains(tag, "xmlns:wps=") {
			add += ` xmlns:wps="` + nsWPS + `"`
		}
		if add == "" {
			return tag
		}
		return tag[:len(tag)-1] + add + ">"
	})
}

// --- SVG parsing & intermediate geometry model ---

type svgMatrix struct {
	a, b, c, d, e, f float64
}

func identityMatrix() svgMatrix {
	return svgMatrix{a: 1, d: 1}
}

func (m svgMatrix) mul(o svgMatrix) svgMatrix {
	return svgMatrix{
		a: m.a*o.a + m.c*o.b,
		b: m.b*o.a + m.d*o.b,
		c: m.a*o.c + m.c*o.d,
		d: m.b*o.c + m.d*o.d,
		e: m.a*o.e + m.c*o.f + m.e,
		f: m.b*o.e + m.d*o.f + m.f,
	}
}

func (m svgMatrix) apply(x, y float64) (float64, float64) {
	return m.a*x + m.c*y + m.e, m.b*x + m.d*y + m.f
}

func (m svgMatrix) scaleFactor() float64 {
	sx := math.Hypot(m.a, m.b)
	sy := math.Hypot(m.c, m.d)
	if sx <= 0 && sy <= 0 {
		return 1
	}
	return (sx + sy) / 2
}

func parseTransform(attr string) svgMatrix {
	res := identityMatrix()
	if strings.TrimSpace(attr) == "" {
		return res
	}
	for _, m := range reTransform.FindAllStringSubmatch(attr, -1) {
		fn := strings.ToLower(strings.TrimSpace(m[1]))
		nums := parseNumbers(m[2])
		switch fn {
		case "translate":
			if len(nums) >= 1 {
				ty := 0.0
				if len(nums) >= 2 {
					ty = nums[1]
				}
				res = res.mul(svgMatrix{a: 1, d: 1, e: nums[0], f: ty})
			}
		case "scale":
			if len(nums) >= 1 {
				sy := nums[0]
				if len(nums) >= 2 {
					sy = nums[1]
				}
				res = res.mul(svgMatrix{a: nums[0], d: sy})
			}
		case "rotate":
			if len(nums) >= 1 {
				rad := nums[0] * math.Pi / 180.0
				cos, sin := math.Cos(rad), math.Sin(rad)
				rot := svgMatrix{a: cos, b: sin, c: -sin, d: cos}
				if len(nums) >= 3 {
					cx, cy := nums[1], nums[2]
					res = res.mul(svgMatrix{a: 1, d: 1, e: cx, f: cy}).mul(rot).mul(svgMatrix{a: 1, d: 1, e: -cx, f: -cy})
				} else {
					res = res.mul(rot)
				}
			}
		case "matrix":
			if len(nums) >= 6 {
				res = res.mul(svgMatrix{a: nums[0], b: nums[1], c: nums[2], d: nums[3], e: nums[4], f: nums[5]})
			}
		}
	}
	return res
}

type svgStyle struct {
	fill            string
	stroke          string
	strokeWidth     float64
	strokeDasharray string
	opacity         float64
	fillOpacity     float64
	strokeOpacity   float64
	fontSize        float64
	fontWeight      string
	fontFamily      string
	textAnchor      string
	transform       svgMatrix
}

func defaultSVGStyle() svgStyle {
	return svgStyle{
		fill:          "#000000",
		stroke:        "none",
		strokeWidth:   1,
		opacity:       1,
		fillOpacity:   1,
		strokeOpacity: 1,
		fontSize:      12,
		textAnchor:    "start",
		transform:     identityMatrix(),
	}
}

func (s svgStyle) inherit(attrs map[string]string) svgStyle {
	out := s
	if v, ok := attrs["fill"]; ok && strings.TrimSpace(v) != "" {
		out.fill = strings.TrimSpace(v)
	}
	if v, ok := attrs["stroke"]; ok && strings.TrimSpace(v) != "" {
		out.stroke = strings.TrimSpace(v)
	}
	if v, ok := attrs["stroke-width"]; ok {
		if n, ok := parseLength(v); ok && n >= 0 {
			out.strokeWidth = n
		}
	}
	if v, ok := attrs["stroke-dasharray"]; ok {
		out.strokeDasharray = strings.TrimSpace(v)
	}
	if v, ok := attrs["opacity"]; ok {
		if n, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			out.opacity = clamp01(n) * s.opacity
		}
	}
	if v, ok := attrs["fill-opacity"]; ok {
		if n, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			out.fillOpacity = clamp01(n)
		}
	}
	if v, ok := attrs["stroke-opacity"]; ok {
		if n, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			out.strokeOpacity = clamp01(n)
		}
	}
	if v, ok := attrs["font-size"]; ok {
		if n, ok := parseLength(v); ok && n > 0 {
			out.fontSize = n
		}
	}
	if v, ok := attrs["font-weight"]; ok && strings.TrimSpace(v) != "" {
		out.fontWeight = strings.TrimSpace(v)
	}
	if v, ok := attrs["font-family"]; ok && strings.TrimSpace(v) != "" {
		out.fontFamily = strings.TrimSpace(v)
	}
	if v, ok := attrs["text-anchor"]; ok && strings.TrimSpace(v) != "" {
		out.textAnchor = strings.ToLower(strings.TrimSpace(v))
	}
	if v, ok := attrs["transform"]; ok && strings.TrimSpace(v) != "" {
		out.transform = s.transform.mul(parseTransform(v))
	}
	return out
}

type svgPoint struct {
	x, y float64
}

type svgPathSeg struct {
	op   byte // 'M', 'L', 'C', 'Q', 'Z'
	pts  []svgPoint
}

type svgShapeKind int

const (
	shapeRect svgShapeKind = iota
	shapeRoundRect
	shapeEllipse
	shapeDiamond
	shapeLine
	shapeCustomPath
)

type svgTextItem struct {
	x, y       float64
	text       string
	fontSize   float64
	fontWeight string
	color      string
	opacity    float64
	anchor     string
	attached   bool
}

type svgShape struct {
	kind          svgShapeKind
	x, y, w, h    float64 // bounding box in SVG user coordinates
	rx, ry        float64 // corner radius for roundRect
	x1, y1, x2, y2 float64 // endpoints for shapeLine
	segs          []svgPathSeg
	closed        bool
	fill          string
	fillOpacity   float64
	stroke        string
	strokeWidth   float64
	strokeDash    string
	strokeOpacity float64
	headArrow     bool
	tailArrow     bool
	labels        []svgTextItem
}

type parsedSVG struct {
	vbX, vbY, vbW, vbH float64
	shapes             []svgShape
	texts              []svgTextItem
}

func parseSVGDocument(svgBytes []byte) (*parsedSVG, error) {
	dec := xml.NewDecoder(bytes.NewReader(svgBytes))
	doc := &parsedSVG{}
	styleStack := []svgStyle{defaultSVGStyle()}
	skipDepth := 0
	var rootAttrs map[string]string
	inText := false
	var currentText *svgTextItem
	var currentTextBuf strings.Builder
	var currentTextSpans []svgTextItem

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse svg xml: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := strings.ToLower(t.Name.Local)
			if skipDepth > 0 {
				skipDepth++
				continue
			}
			if name == "defs" || name == "title" || name == "desc" || name == "clippath" || name == "mask" || name == "style" || name == "script" {
				skipDepth = 1
				continue
			}
			attrs := make(map[string]string, len(t.Attr))
			for _, a := range t.Attr {
				attrs[strings.ToLower(a.Name.Local)] = a.Value
			}
			parent := styleStack[len(styleStack)-1]
			st := parent.inherit(attrs)
			styleStack = append(styleStack, st)

			switch name {
			case "svg":
				if rootAttrs == nil {
					rootAttrs = attrs
				}
			case "rect":
				if sh, ok := buildRectShape(attrs, st); ok {
					doc.shapes = append(doc.shapes, sh)
				}
			case "circle":
				if sh, ok := buildCircleShape(attrs, st); ok {
					doc.shapes = append(doc.shapes, sh)
				}
			case "ellipse":
				if sh, ok := buildEllipseShape(attrs, st); ok {
					doc.shapes = append(doc.shapes, sh)
				}
			case "line":
				if sh, ok := buildLineShape(attrs, st); ok {
					doc.shapes = append(doc.shapes, sh)
				}
			case "polygon":
				if sh, ok := buildPolyShape(attrs, st, true); ok {
					doc.shapes = append(doc.shapes, sh)
				}
			case "polyline":
				if sh, ok := buildPolyShape(attrs, st, false); ok {
					doc.shapes = append(doc.shapes, sh)
				}
			case "path":
				if sh, ok := buildPathShape(attrs, st); ok {
					doc.shapes = append(doc.shapes, sh)
				}
			case "text":
				inText = true
				currentTextBuf.Reset()
				currentTextSpans = nil
				x, _ := parseLength(attrs["x"])
				y, _ := parseLength(attrs["y"])
				tx, ty := st.transform.apply(x, y)
				currentText = &svgTextItem{
					x:          tx,
					y:          ty,
					fontSize:   st.fontSize * st.transform.scaleFactor(),
					fontWeight: st.fontWeight,
					color:      st.fill,
					opacity:    st.opacity * st.fillOpacity,
					anchor:     st.textAnchor,
				}
			case "tspan":
				if inText && currentText != nil {
					// Flush any preceding text before this tspan if it has explicit coordinates.
					if prev := strings.TrimSpace(currentTextBuf.String()); prev != "" {
						item := *currentText
						item.text = prev
						currentTextSpans = append(currentTextSpans, item)
						currentTextBuf.Reset()
					}
					span := *currentText
					span.fontSize = st.fontSize * st.transform.scaleFactor()
					span.fontWeight = st.fontWeight
					span.color = st.fill
					span.opacity = st.opacity * st.fillOpacity
					span.anchor = st.textAnchor
					hasExplicitPos := false
					if vx, ok := parseLength(attrs["x"]); ok {
						tx, _ := st.transform.apply(vx, 0)
						span.x = tx
						hasExplicitPos = true
					}
					if vy, ok := parseLength(attrs["y"]); ok {
						_, ty := st.transform.apply(0, vy)
						span.y = ty
						hasExplicitPos = true
					}
					if dy, ok := parseLength(attrs["dy"]); ok {
						span.y += dy * st.transform.scaleFactor()
						hasExplicitPos = true
					}
					if hasExplicitPos {
						*currentText = span
					}
				}
			}

		case xml.CharData:
			if skipDepth > 0 {
				continue
			}
			if inText {
				currentTextBuf.Write(t)
			}

		case xml.EndElement:
			if skipDepth > 0 {
				skipDepth--
				continue
			}
			name := strings.ToLower(t.Name.Local)
			if name == "tspan" && inText && currentText != nil {
				if txt := strings.TrimSpace(currentTextBuf.String()); txt != "" {
					item := *currentText
					item.text = txt
					currentTextSpans = append(currentTextSpans, item)
					currentTextBuf.Reset()
				}
			}
			if name == "text" && inText && currentText != nil {
				if txt := strings.TrimSpace(currentTextBuf.String()); txt != "" {
					item := *currentText
					item.text = txt
					currentTextSpans = append(currentTextSpans, item)
				}
				doc.texts = append(doc.texts, currentTextSpans...)
				inText = false
				currentText = nil
				currentTextBuf.Reset()
				currentTextSpans = nil
			}
			if len(styleStack) > 1 {
				styleStack = styleStack[:len(styleStack)-1]
			}
		}
	}

	if rootAttrs == nil {
		return nil, fmt.Errorf("missing <svg> root element")
	}

	if vb, ok := rootAttrs["viewbox"]; ok {
		nums := parseNumbers(vb)
		if len(nums) == 4 && nums[2] > 0 && nums[3] > 0 {
			doc.vbX, doc.vbY, doc.vbW, doc.vbH = nums[0], nums[1], nums[2], nums[3]
		}
	}
	if doc.vbW <= 0 || doc.vbH <= 0 {
		w, _ := parseLength(rootAttrs["width"])
		h, _ := parseLength(rootAttrs["height"])
		if w > 0 && h > 0 {
			doc.vbW, doc.vbH = w, h
		} else {
			doc.vbW, doc.vbH = 600, 400
		}
	}

	if len(doc.shapes) == 0 && len(doc.texts) == 0 {
		return nil, fmt.Errorf("svg contains no drawable shapes or text")
	}
	return doc, nil
}

func buildRectShape(attrs map[string]string, st svgStyle) (svgShape, bool) {
	x, _ := parseLength(attrs["x"])
	y, _ := parseLength(attrs["y"])
	w, okW := parseLength(attrs["width"])
	h, okH := parseLength(attrs["height"])
	if !okW || !okH || w <= 0 || h <= 0 {
		return svgShape{}, false
	}
	x1, y1 := st.transform.apply(x, y)
	x2, y2 := st.transform.apply(x+w, y+h)
	minX, maxX := math.Min(x1, x2), math.Max(x1, x2)
	minY, maxY := math.Min(y1, y2), math.Max(y1, y2)
	rx, _ := parseLength(attrs["rx"])
	ry, _ := parseLength(attrs["ry"])
	if rx > 0 && ry == 0 {
		ry = rx
	} else if ry > 0 && rx == 0 {
		rx = ry
	}
	scale := st.transform.scaleFactor()
	kind := shapeRect
	if rx > 0 || ry > 0 {
		kind = shapeRoundRect
	}
	return svgShape{
		kind:          kind,
		x:             minX,
		y:             minY,
		w:             maxX - minX,
		h:             maxY - minY,
		rx:            rx * scale,
		ry:            ry * scale,
		closed:        true,
		fill:          st.fill,
		fillOpacity:   st.opacity * st.fillOpacity,
		stroke:        st.stroke,
		strokeWidth:   st.strokeWidth * scale,
		strokeDash:    st.strokeDasharray,
		strokeOpacity: st.opacity * st.strokeOpacity,
	}, true
}

func buildCircleShape(attrs map[string]string, st svgStyle) (svgShape, bool) {
	cx, _ := parseLength(attrs["cx"])
	cy, _ := parseLength(attrs["cy"])
	r, okR := parseLength(attrs["r"])
	if !okR || r <= 0 {
		return svgShape{}, false
	}
	x1, y1 := st.transform.apply(cx-r, cy-r)
	x2, y2 := st.transform.apply(cx+r, cy+r)
	return svgShape{
		kind:          shapeEllipse,
		x:             math.Min(x1, x2),
		y:             math.Min(y1, y2),
		w:             math.Abs(x2 - x1),
		h:             math.Abs(y2 - y1),
		closed:        true,
		fill:          st.fill,
		fillOpacity:   st.opacity * st.fillOpacity,
		stroke:        st.stroke,
		strokeWidth:   st.strokeWidth * st.transform.scaleFactor(),
		strokeDash:    st.strokeDasharray,
		strokeOpacity: st.opacity * st.strokeOpacity,
	}, true
}

func buildEllipseShape(attrs map[string]string, st svgStyle) (svgShape, bool) {
	cx, _ := parseLength(attrs["cx"])
	cy, _ := parseLength(attrs["cy"])
	rx, okX := parseLength(attrs["rx"])
	ry, okY := parseLength(attrs["ry"])
	if !okX || !okY || rx <= 0 || ry <= 0 {
		return svgShape{}, false
	}
	x1, y1 := st.transform.apply(cx-rx, cy-ry)
	x2, y2 := st.transform.apply(cx+rx, cy+ry)
	return svgShape{
		kind:          shapeEllipse,
		x:             math.Min(x1, x2),
		y:             math.Min(y1, y2),
		w:             math.Abs(x2 - x1),
		h:             math.Abs(y2 - y1),
		closed:        true,
		fill:          st.fill,
		fillOpacity:   st.opacity * st.fillOpacity,
		stroke:        st.stroke,
		strokeWidth:   st.strokeWidth * st.transform.scaleFactor(),
		strokeDash:    st.strokeDasharray,
		strokeOpacity: st.opacity * st.strokeOpacity,
	}, true
}

func buildLineShape(attrs map[string]string, st svgStyle) (svgShape, bool) {
	x1, _ := parseLength(attrs["x1"])
	y1, _ := parseLength(attrs["y1"])
	x2, _ := parseLength(attrs["x2"])
	y2, _ := parseLength(attrs["y2"])
	tx1, ty1 := st.transform.apply(x1, y1)
	tx2, ty2 := st.transform.apply(x2, y2)
	stroke := st.stroke
	if isNoneColor(stroke) {
		return svgShape{}, false
	}
	return svgShape{
		kind:          shapeLine,
		x:             math.Min(tx1, tx2),
		y:             math.Min(ty1, ty2),
		w:             math.Abs(tx2 - tx1),
		h:             math.Abs(ty2 - ty1),
		x1:            tx1,
		y1:            ty1,
		x2:            tx2,
		y2:            ty2,
		fill:          "none",
		stroke:        stroke,
		strokeWidth:   st.strokeWidth * st.transform.scaleFactor(),
		strokeDash:    st.strokeDasharray,
		strokeOpacity: st.opacity * st.strokeOpacity,
		headArrow:     hasMarkerAttr(attrs["marker-start"]),
		tailArrow:     hasMarkerAttr(attrs["marker-end"]),
	}, true
}

func buildPolyShape(attrs map[string]string, st svgStyle, closed bool) (svgShape, bool) {
	nums := parseNumbers(attrs["points"])
	if len(nums) < 4 {
		return svgShape{}, false
	}
	pts := make([]svgPoint, 0, len(nums)/2)
	for i := 0; i+1 < len(nums); i += 2 {
		tx, ty := st.transform.apply(nums[i], nums[i+1])
		pts = append(pts, svgPoint{x: tx, y: ty})
	}
	if !closed && len(pts) == 2 {
		stroke := st.stroke
		if isNoneColor(stroke) {
			return svgShape{}, false
		}
		return svgShape{
			kind:          shapeLine,
			x:             math.Min(pts[0].x, pts[1].x),
			y:             math.Min(pts[0].y, pts[1].y),
			w:             math.Abs(pts[1].x - pts[0].x),
			h:             math.Abs(pts[1].y - pts[0].y),
			x1:            pts[0].x,
			y1:            pts[0].y,
			x2:            pts[1].x,
			y2:            pts[1].y,
			fill:          "none",
			stroke:        stroke,
			strokeWidth:   st.strokeWidth * st.transform.scaleFactor(),
			strokeDash:    st.strokeDasharray,
			strokeOpacity: st.opacity * st.strokeOpacity,
			headArrow:     hasMarkerAttr(attrs["marker-start"]),
			tailArrow:     hasMarkerAttr(attrs["marker-end"]),
		}, true
	}
	minX, minY, maxX, maxY := boundingBoxPoints(pts)
	if closed && isAxisAlignedDiamond(pts, minX, minY, maxX, maxY) {
		return svgShape{
			kind:          shapeDiamond,
			x:             minX,
			y:             minY,
			w:             maxX - minX,
			h:             maxY - minY,
			closed:        true,
			fill:          st.fill,
			fillOpacity:   st.opacity * st.fillOpacity,
			stroke:        st.stroke,
			strokeWidth:   st.strokeWidth * st.transform.scaleFactor(),
			strokeDash:    st.strokeDasharray,
			strokeOpacity: st.opacity * st.strokeOpacity,
		}, true
	}
	segs := make([]svgPathSeg, 0, len(pts)+1)
	segs = append(segs, svgPathSeg{op: 'M', pts: []svgPoint{pts[0]}})
	for _, p := range pts[1:] {
		segs = append(segs, svgPathSeg{op: 'L', pts: []svgPoint{p}})
	}
	if closed {
		segs = append(segs, svgPathSeg{op: 'Z'})
	}
	fill := st.fill
	if !closed && attrs["fill"] == "" {
		fill = "none"
	}
	return svgShape{
		kind:          shapeCustomPath,
		x:             minX,
		y:             minY,
		w:             maxX - minX,
		h:             maxY - minY,
		segs:          segs,
		closed:        closed,
		fill:          fill,
		fillOpacity:   st.opacity * st.fillOpacity,
		stroke:        st.stroke,
		strokeWidth:   st.strokeWidth * st.transform.scaleFactor(),
		strokeDash:    st.strokeDasharray,
		strokeOpacity: st.opacity * st.strokeOpacity,
		headArrow:     hasMarkerAttr(attrs["marker-start"]),
		tailArrow:     hasMarkerAttr(attrs["marker-end"]),
	}, true
}

func isAxisAlignedDiamond(pts []svgPoint, minX, minY, maxX, maxY float64) bool {
	if len(pts) != 4 {
		return false
	}
	w, h := maxX-minX, maxY-minY
	if w <= 1 || h <= 1 {
		return false
	}
	cx, cy := (minX+maxX)/2, (minY+maxY)/2
	tolX, tolY := math.Max(1.5, w*0.03), math.Max(1.5, h*0.03)
	var top, right, bottom, left bool
	for _, p := range pts {
		switch {
		case math.Abs(p.x-cx) <= tolX && math.Abs(p.y-minY) <= tolY:
			top = true
		case math.Abs(p.x-maxX) <= tolX && math.Abs(p.y-cy) <= tolY:
			right = true
		case math.Abs(p.x-cx) <= tolX && math.Abs(p.y-maxY) <= tolY:
			bottom = true
		case math.Abs(p.x-minX) <= tolX && math.Abs(p.y-cy) <= tolY:
			left = true
		}
	}
	return top && right && bottom && left
}

func buildPathShape(attrs map[string]string, st svgStyle) (svgShape, bool) {
	d := strings.TrimSpace(attrs["d"])
	if d == "" {
		return svgShape{}, false
	}
	segs, closed := parseSVGPathData(d, st.transform)
	if len(segs) == 0 {
		return svgShape{}, false
	}
	// Single straight line segment M -> L becomes a clean native line shape.
	if len(segs) == 2 && segs[0].op == 'M' && segs[1].op == 'L' && !closed {
		p1, p2 := segs[0].pts[0], segs[1].pts[0]
		stroke := st.stroke
		if isNoneColor(stroke) && hasMarkerAttr(attrs["marker-end"]) {
			stroke = "#000000"
		}
		if isNoneColor(stroke) {
			return svgShape{}, false
		}
		return svgShape{
			kind:          shapeLine,
			x:             math.Min(p1.x, p2.x),
			y:             math.Min(p1.y, p2.y),
			w:             math.Abs(p2.x - p1.x),
			h:             math.Abs(p2.y - p1.y),
			x1:            p1.x,
			y1:            p1.y,
			x2:            p2.x,
			y2:            p2.y,
			fill:          "none",
			stroke:        stroke,
			strokeWidth:   st.strokeWidth * st.transform.scaleFactor(),
			strokeDash:    st.strokeDasharray,
			strokeOpacity: st.opacity * st.strokeOpacity,
			headArrow:     hasMarkerAttr(attrs["marker-start"]),
			tailArrow:     hasMarkerAttr(attrs["marker-end"]),
		}, true
	}

	var allPts []svgPoint
	for _, s := range segs {
		allPts = append(allPts, s.pts...)
	}
	if len(allPts) == 0 {
		return svgShape{}, false
	}
	minX, minY, maxX, maxY := boundingBoxPoints(allPts)
	fill := st.fill
	stroke := st.stroke
	hasArrow := hasMarkerAttr(attrs["marker-start"]) || hasMarkerAttr(attrs["marker-end"])
	if !closed && attrs["fill"] == "" && (hasArrow || !isNoneColor(stroke)) {
		fill = "none"
	}
	if isNoneColor(stroke) && hasArrow {
		stroke = "#000000"
	}
	return svgShape{
		kind:          shapeCustomPath,
		x:             minX,
		y:             minY,
		w:             maxX - minX,
		h:             maxY - minY,
		segs:          segs,
		closed:        closed,
		fill:          fill,
		fillOpacity:   st.opacity * st.fillOpacity,
		stroke:        stroke,
		strokeWidth:   st.strokeWidth * st.transform.scaleFactor(),
		strokeDash:    st.strokeDasharray,
		strokeOpacity: st.opacity * st.strokeOpacity,
		headArrow:     hasMarkerAttr(attrs["marker-start"]),
		tailArrow:     hasMarkerAttr(attrs["marker-end"]),
	}, true
}

func parseSVGPathData(d string, m svgMatrix) ([]svgPathSeg, bool) {
	var segs []svgPathSeg
	var closed bool
	i := 0
	n := len(d)
	var cmd byte
	var curX, curY, startX, startY float64

	skipSep := func() {
		for i < n && (d[i] == ' ' || d[i] == '\t' || d[i] == '\n' || d[i] == '\r' || d[i] == ',') {
			i++
		}
	}
	isCmd := func(b byte) bool {
		return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
	}
	nextFloat := func() (float64, bool) {
		skipSep()
		if i >= n || isCmd(d[i]) {
			return 0, false
		}
		loc := reNumber.FindStringIndex(d[i:])
		if loc == nil || loc[0] != 0 {
			return 0, false
		}
		v, err := strconv.ParseFloat(d[i:i+loc[1]], 64)
		if err != nil {
			return 0, false
		}
		i += loc[1]
		return v, true
	}

	for {
		skipSep()
		if i >= n {
			break
		}
		if isCmd(d[i]) {
			cmd = d[i]
			i++
		} else if cmd == 0 {
			break
		}
		switch cmd {
		case 'M', 'm':
			x, ok1 := nextFloat()
			y, ok2 := nextFloat()
			if !ok1 || !ok2 {
				return segs, closed
			}
			if cmd == 'm' {
				x += curX
				y += curY
			}
			curX, curY = x, y
			startX, startY = x, y
			tx, ty := m.apply(x, y)
			segs = append(segs, svgPathSeg{op: 'M', pts: []svgPoint{{tx, ty}}})
			// Subsequent coordinate pairs after M/m are implicit L/l.
			if cmd == 'M' {
				cmd = 'L'
			} else {
				cmd = 'l'
			}
		case 'L', 'l':
			x, ok1 := nextFloat()
			y, ok2 := nextFloat()
			if !ok1 || !ok2 {
				return segs, closed
			}
			if cmd == 'l' {
				x += curX
				y += curY
			}
			curX, curY = x, y
			tx, ty := m.apply(x, y)
			segs = append(segs, svgPathSeg{op: 'L', pts: []svgPoint{{tx, ty}}})
		case 'H', 'h':
			x, ok := nextFloat()
			if !ok {
				return segs, closed
			}
			if cmd == 'h' {
				x += curX
			}
			curX = x
			tx, ty := m.apply(curX, curY)
			segs = append(segs, svgPathSeg{op: 'L', pts: []svgPoint{{tx, ty}}})
		case 'V', 'v':
			y, ok := nextFloat()
			if !ok {
				return segs, closed
			}
			if cmd == 'v' {
				y += curY
			}
			curY = y
			tx, ty := m.apply(curX, curY)
			segs = append(segs, svgPathSeg{op: 'L', pts: []svgPoint{{tx, ty}}})
		case 'C', 'c':
			x1, ok1 := nextFloat()
			y1, ok2 := nextFloat()
			x2, ok3 := nextFloat()
			y2, ok4 := nextFloat()
			x, ok5 := nextFloat()
			y, ok6 := nextFloat()
			if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 {
				return segs, closed
			}
			if cmd == 'c' {
				x1 += curX
				y1 += curY
				x2 += curX
				y2 += curY
				x += curX
				y += curY
			}
			curX, curY = x, y
			tx1, ty1 := m.apply(x1, y1)
			tx2, ty2 := m.apply(x2, y2)
			tx, ty := m.apply(x, y)
			segs = append(segs, svgPathSeg{op: 'C', pts: []svgPoint{{tx1, ty1}, {tx2, ty2}, {tx, ty}}})
		case 'Q', 'q':
			x1, ok1 := nextFloat()
			y1, ok2 := nextFloat()
			x, ok3 := nextFloat()
			y, ok4 := nextFloat()
			if !ok1 || !ok2 || !ok3 || !ok4 {
				return segs, closed
			}
			if cmd == 'q' {
				x1 += curX
				y1 += curY
				x += curX
				y += curY
			}
			curX, curY = x, y
			tx1, ty1 := m.apply(x1, y1)
			tx, ty := m.apply(x, y)
			segs = append(segs, svgPathSeg{op: 'Q', pts: []svgPoint{{tx1, ty1}, {tx, ty}}})
		case 'Z', 'z':
			curX, curY = startX, startY
			segs = append(segs, svgPathSeg{op: 'Z'})
			closed = true
			cmd = 0
		default:
			// Consume numbers for unsupported commands (e.g. A/S/T) gracefully by drawing a line to the endpoint.
			if cmd == 'A' || cmd == 'a' {
				_, ok1 := nextFloat()
				_, ok2 := nextFloat()
				_, ok3 := nextFloat()
				_, ok4 := nextFloat()
				_, ok5 := nextFloat()
				x, ok6 := nextFloat()
				y, ok7 := nextFloat()
				if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 || !ok7 {
					return segs, closed
				}
				if cmd == 'a' {
					x += curX
					y += curY
				}
				curX, curY = x, y
				tx, ty := m.apply(x, y)
				segs = append(segs, svgPathSeg{op: 'L', pts: []svgPoint{{tx, ty}}})
			} else {
				if _, ok := nextFloat(); !ok {
					cmd = 0
				}
			}
		}
	}
	return segs, closed
}

// --- Attach node labels to their enclosing shapes so moving a shape moves its text ---

func attachLabelsToShapes(doc *parsedSVG) {
	vbArea := doc.vbW * doc.vbH
	if vbArea <= 0 {
		return
	}
	// Candidate node shapes are rectangles (and lightly rounded rectangles) whose
	// OOXML inscribed text box spans the full shape. Diamonds, ellipses, and
	// pill-shaped terminals have narrow inscribed text boxes in Word/LibreOffice,
	// so their labels are kept as borderless editable text boxes inside the group
	// to avoid clipping or unexpected line wrapping.
	isNode := make([]bool, len(doc.shapes))
	for i, sh := range doc.shapes {
		switch sh.kind {
		case shapeRect:
		case shapeRoundRect:
			minDim := math.Min(sh.w, sh.h)
			if minDim <= 0 || math.Max(sh.rx, sh.ry) > minDim*0.25 {
				continue
			}
		default:
			continue
		}
		if sh.w <= 0 || sh.h <= 0 || sh.w*sh.h > vbArea*0.35 {
			continue
		}
		isNode[i] = true
	}
	// Exclude container boxes that enclose another candidate node.
	for i := range doc.shapes {
		if !isNode[i] {
			continue
		}
		for j := range doc.shapes {
			if i == j || !isNode[j] {
				continue
			}
			a, b := doc.shapes[i], doc.shapes[j]
			if b.x >= a.x && b.y >= a.y && b.x+b.w <= a.x+a.w && b.y+b.h <= a.y+a.h && a.w*a.h > b.w*b.h*1.2 {
				isNode[i] = false
				break
			}
		}
	}

	for ti := range doc.texts {
		txt := &doc.texts[ti]
		// Approximate visual center of the text line (y is SVG baseline).
		cy := txt.y - txt.fontSize*0.35
		cx := txt.x
		bestIdx := -1
		bestArea := math.MaxFloat64
		for si, sh := range doc.shapes {
			if !isNode[si] {
				continue
			}
			if cx >= sh.x && cx <= sh.x+sh.w && cy >= sh.y && cy <= sh.y+sh.h {
				area := sh.w * sh.h
				if area < bestArea {
					bestArea = area
					bestIdx = si
				}
			}
		}
		if bestIdx >= 0 {
			txt.attached = true
			doc.shapes[bestIdx].labels = append(doc.shapes[bestIdx].labels, *txt)
		}
	}

	for si := range doc.shapes {
		if len(doc.shapes[si].labels) > 1 {
			sort.SliceStable(doc.shapes[si].labels, func(i, j int) bool {
				return doc.shapes[si].labels[i].y < doc.shapes[si].labels[j].y
			})
		}
	}
}

// --- Emit Word DrawingML (<w:drawing><wp:inline>...<wpg:wgp>...) ---

func svgToWordDrawingML(svgBytes []byte, hintCX, hintCY float64, diagramIndex int, nextID *int) (string, error) {
	doc, err := parseSVGDocument(svgBytes)
	if err != nil {
		return "", err
	}
	attachLabelsToShapes(doc)

	// Compute uniform scale from SVG user units to EMU while preserving aspect ratio.
	scale := emuPerSVGUnitDefault
	if hintCX > 0 && hintCY > 0 {
		scale = math.Min(hintCX/doc.vbW, hintCY/doc.vbH)
	}
	if doc.vbW*scale > maxDocxDiagramWidthEMU {
		scale = maxDocxDiagramWidthEMU / doc.vbW
	}
	if doc.vbH*scale > maxDocxDiagramHeightEMU {
		scale = maxDocxDiagramHeightEMU / doc.vbH
	}
	if scale <= 0 {
		scale = emuPerSVGUnitDefault
	}
	groupCX := int64(math.Round(doc.vbW * scale))
	groupCY := int64(math.Round(doc.vbH * scale))
	if groupCX < 91440 {
		groupCX = 91440
	}
	if groupCY < 91440 {
		groupCY = 91440
	}

	allocID := func() int {
		*nextID++
		return *nextID
	}
	toX := func(x float64) int64 {
		return int64(math.Round((x - doc.vbX) * scale))
	}
	toY := func(y float64) int64 {
		return int64(math.Round((y - doc.vbY) * scale))
	}
	toLen := func(v float64) int64 {
		return int64(math.Round(v * scale))
	}

	var b strings.Builder
	docPrID := allocID()
	fmt.Fprintf(&b,
		`<w:drawing><wp:inline distT="0" distB="0" distL="0" distR="0">`+
			`<wp:extent cx="%d" cy="%d"/>`+
			`<wp:effectExtent l="0" t="0" r="0" b="0"/>`+
			`<wp:docPr id="%d" name="Diagram %d"/>`+
			`<wp:cNvGraphicFramePr/>`+
			`<a:graphic xmlns:a="%s">`+
			`<a:graphicData uri="%s">`+
			`<wpg:wgp>`+
			`<wpg:cNvGrpSpPr/>`+
			`<wpg:grpSpPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="%d" cy="%d"/><a:chOff x="0" y="0"/><a:chExt cx="%d" cy="%d"/></a:xfrm></wpg:grpSpPr>`,
		groupCX, groupCY, docPrID, diagramIndex, nsA, nsWPG, groupCX, groupCY, groupCX, groupCY,
	)

	shapeIdx := 0
	for _, sh := range doc.shapes {
		shapeIdx++
		writeDrawingMLShape(&b, sh, allocID(), shapeIdx, toX, toY, toLen, scale)
	}
	for _, txt := range doc.texts {
		if txt.attached {
			continue
		}
		shapeIdx++
		writeDrawingMLTextBox(&b, txt, allocID(), shapeIdx, doc.vbX, doc.vbW, toX, toY, scale)
	}

	b.WriteString(`</wpg:wgp></a:graphicData></a:graphic></wp:inline></w:drawing>`)
	return b.String(), nil
}

func writeDrawingMLShape(
	b *strings.Builder,
	sh svgShape,
	id, idx int,
	toX, toY, toLen func(float64) int64,
	scale float64,
) {
	offX, offY := toX(sh.x), toY(sh.y)
	extX, extY := toLen(sh.w), toLen(sh.h)
	flipAttr := ""
	if sh.kind == shapeLine {
		if sh.x2 < sh.x1 {
			flipAttr += ` flipH="1"`
		}
		if sh.y2 < sh.y1 {
			flipAttr += ` flipV="1"`
		}
	} else {
		if extX < 1 {
			extX = 1
		}
		if extY < 1 {
			extY = 1
		}
	}

	fmt.Fprintf(b, `<wps:wsp><wps:cNvPr id="%d" name="Shape %d"/><wps:cNvSpPr/><wps:spPr>`, id, idx)
	fmt.Fprintf(b, `<a:xfrm%s><a:off x="%d" y="%d"/><a:ext cx="%d" cy="%d"/></a:xfrm>`, flipAttr, offX, offY, extX, extY)

	switch sh.kind {
	case shapeRect:
		b.WriteString(`<a:prstGeom prst="rect"><a:avLst/></a:prstGeom>`)
	case shapeRoundRect:
		minDim := math.Min(sh.w, sh.h)
		adj := 16667
		if minDim > 0 {
			r := math.Min(math.Max(sh.rx, sh.ry), minDim/2)
			adj = int(math.Round((r / minDim) * 100000.0))
			if adj > 50000 {
				adj = 50000
			}
		}
		fmt.Fprintf(b, `<a:prstGeom prst="roundRect"><a:avLst><a:gd name="adj" fmla="val %d"/></a:avLst></a:prstGeom>`, adj)
	case shapeEllipse:
		b.WriteString(`<a:prstGeom prst="ellipse"><a:avLst/></a:prstGeom>`)
	case shapeDiamond:
		b.WriteString(`<a:prstGeom prst="diamond"><a:avLst/></a:prstGeom>`)
	case shapeLine:
		b.WriteString(`<a:prstGeom prst="line"><a:avLst/></a:prstGeom>`)
	case shapeCustomPath:
		writeCustomGeom(b, sh, extX, extY, scale)
	}

	writeFillXML(b, sh.fill, sh.fillOpacity)
	writeStrokeXML(b, sh.stroke, sh.strokeWidth, sh.strokeDash, sh.strokeOpacity, sh.headArrow, sh.tailArrow, scale)
	b.WriteString(`</wps:spPr>`)

	if len(sh.labels) > 0 {
		b.WriteString(`<wps:txbx><w:txbxContent>`)
		for _, lbl := range sh.labels {
			writeTextParagraphXML(b, lbl, scale, "center")
		}
		b.WriteString(`</w:txbxContent></wps:txbx>`)
		// Use wrap="square" rather than wrap="none": WPS Office shrinks a shape's width
		// to its unwrapped text width when wrap="none" is set (ignoring <a:ext cx> and
		// <a:noAutofit/>), which narrows labelled boxes and shifts centred text boxes left.
		b.WriteString(`<wps:bodyPr rot="0" spcFirstLastPara="0" vertOverflow="overflow" horzOverflow="overflow" vert="horz" wrap="square" lIns="0" tIns="0" rIns="0" bIns="0" anchor="ctr" anchorCtr="0"><a:noAutofit/></wps:bodyPr>`)
	} else {
		b.WriteString(`<wps:bodyPr/>`)
	}
	b.WriteString(`</wps:wsp>`)
}

func writeCustomGeom(b *strings.Builder, sh svgShape, extX, extY int64, scale float64) {
	pathW, pathH := extX, extY
	if pathW < 1 {
		pathW = 1
	}
	if pathH < 1 {
		pathH = 1
	}
	locX := func(x float64) int64 {
		v := int64(math.Round((x - sh.x) * scale))
		if v < 0 {
			return 0
		}
		if v > pathW {
			return pathW
		}
		return v
	}
	locY := func(y float64) int64 {
		v := int64(math.Round((y - sh.y) * scale))
		if v < 0 {
			return 0
		}
		if v > pathH {
			return pathH
		}
		return v
	}
	fmt.Fprintf(b, `<a:custGeom><a:avLst/><a:gdLst/><a:ahLst/><a:cxnLst/><a:rect l="l" t="t" r="r" b="b"/><a:pathLst><a:path w="%d" h="%d">`, pathW, pathH)
	for _, seg := range sh.segs {
		switch seg.op {
		case 'M':
			fmt.Fprintf(b, `<a:moveTo><a:pt x="%d" y="%d"/></a:moveTo>`, locX(seg.pts[0].x), locY(seg.pts[0].y))
		case 'L':
			fmt.Fprintf(b, `<a:lnTo><a:pt x="%d" y="%d"/></a:lnTo>`, locX(seg.pts[0].x), locY(seg.pts[0].y))
		case 'C':
			fmt.Fprintf(b, `<a:cubicBezTo><a:pt x="%d" y="%d"/><a:pt x="%d" y="%d"/><a:pt x="%d" y="%d"/></a:cubicBezTo>`,
				locX(seg.pts[0].x), locY(seg.pts[0].y),
				locX(seg.pts[1].x), locY(seg.pts[1].y),
				locX(seg.pts[2].x), locY(seg.pts[2].y))
		case 'Q':
			fmt.Fprintf(b, `<a:quadBezTo><a:pt x="%d" y="%d"/><a:pt x="%d" y="%d"/></a:quadBezTo>`,
				locX(seg.pts[0].x), locY(seg.pts[0].y),
				locX(seg.pts[1].x), locY(seg.pts[1].y))
		case 'Z':
			b.WriteString(`<a:close/>`)
		}
	}
	b.WriteString(`</a:path></a:pathLst></a:custGeom>`)
}

func writeDrawingMLTextBox(
	b *strings.Builder,
	txt svgTextItem,
	id, idx int,
	vbX, vbW float64,
	toX, toY func(float64) int64,
	scale float64,
) {
	// Estimate generous single-line box width so Word/LibreOffice never wraps unexpectedly.
	estWidthUnits := estimateTextWidth(txt.text, txt.fontSize)
	boxWUnits := math.Max(estWidthUnits*1.35+txt.fontSize, txt.fontSize*2)
	if boxWUnits > vbW {
		boxWUnits = vbW
	}
	boxHUnits := txt.fontSize * 1.45

	var leftUnits float64
	jc := "left"
	switch txt.anchor {
	case "middle":
		leftUnits = txt.x - boxWUnits/2
		jc = "center"
	case "end":
		leftUnits = txt.x - boxWUnits
		jc = "right"
	default:
		leftUnits = txt.x
		jc = "left"
	}
	if leftUnits < vbX {
		leftUnits = vbX
	}
	topUnits := txt.y - txt.fontSize*1.05

	offX := toX(leftUnits)
	offY := toY(topUnits)
	extX := int64(math.Round(boxWUnits * scale))
	extY := int64(math.Round(boxHUnits * scale))
	if extX < 12700 {
		extX = 12700
	}
	if extY < 12700 {
		extY = 12700
	}

	fmt.Fprintf(b, `<wps:wsp><wps:cNvPr id="%d" name="Text %d"/><wps:cNvSpPr txBox="1"/><wps:spPr>`, id, idx)
	fmt.Fprintf(b, `<a:xfrm><a:off x="%d" y="%d"/><a:ext cx="%d" cy="%d"/></a:xfrm>`, offX, offY, extX, extY)
	b.WriteString(`<a:prstGeom prst="rect"><a:avLst/></a:prstGeom><a:noFill/><a:ln><a:noFill/></a:ln></wps:spPr>`)
	b.WriteString(`<wps:txbx><w:txbxContent>`)
	writeTextParagraphXML(b, txt, scale, jc)
	b.WriteString(`</w:txbxContent></wps:txbx>`)
	b.WriteString(`<wps:bodyPr rot="0" spcFirstLastPara="0" vertOverflow="overflow" horzOverflow="overflow" vert="horz" wrap="square" lIns="0" tIns="0" rIns="0" bIns="0" anchor="ctr" anchorCtr="0"><a:noAutofit/></wps:bodyPr>`)
	b.WriteString(`</wps:wsp>`)
}

func writeTextParagraphXML(b *strings.Builder, txt svgTextItem, scale float64, jc string) {
	hexColor, hasColor := parseSVGColor(txt.color)
	if !hasColor {
		hexColor = "000000"
	}
	halfPts := int(math.Round((txt.fontSize * scale / emuPerPoint) * 2.0))
	if halfPts < 10 {
		halfPts = 10
	}
	if halfPts > 144 {
		halfPts = 144
	}
	bold := ""
	fw := strings.ToLower(strings.TrimSpace(txt.fontWeight))
	if fw == "bold" || fw == "bolder" || fw == "600" || fw == "700" || fw == "800" || fw == "900" {
		bold = `<w:b/><w:bCs/>`
	}
	fmt.Fprintf(b,
		`<w:p><w:pPr><w:spacing w:before="0" w:after="0" w:line="240" w:lineRule="auto"/><w:jc w:val="%s"/></w:pPr>`+
			`<w:r><w:rPr><w:rFonts w:ascii="Calibri" w:hAnsi="Calibri" w:eastAsia="SimSun"/>%s<w:color w:val="%s"/><w:sz w:val="%d"/><w:szCs w:val="%d"/></w:rPr>`+
			`<w:t xml:space="preserve">%s</w:t></w:r></w:p>`,
		jc, bold, hexColor, halfPts, halfPts, xmlEscapeText(txt.text),
	)
}

func writeFillXML(b *strings.Builder, color string, opacity float64) {
	hexColor, ok := parseSVGColor(color)
	if !ok || opacity <= 0.001 {
		b.WriteString(`<a:noFill/>`)
		return
	}
	if opacity < 0.999 {
		alpha := int(math.Round(clamp01(opacity) * 100000.0))
		fmt.Fprintf(b, `<a:solidFill><a:srgbClr val="%s"><a:alpha val="%d"/></a:srgbClr></a:solidFill>`, hexColor, alpha)
		return
	}
	fmt.Fprintf(b, `<a:solidFill><a:srgbClr val="%s"/></a:solidFill>`, hexColor)
}

func writeStrokeXML(b *strings.Builder, color string, widthUnits float64, dash string, opacity float64, headArrow, tailArrow bool, scale float64) {
	hexColor, ok := parseSVGColor(color)
	if !ok || widthUnits <= 0 || opacity <= 0.001 {
		b.WriteString(`<a:ln><a:noFill/></a:ln>`)
		return
	}
	wEMU := int64(math.Round(widthUnits * scale))
	if wEMU < 6350 {
		wEMU = 6350 // 0.5 pt minimum visible stroke
	}
	fmt.Fprintf(b, `<a:ln w="%d">`, wEMU)
	if opacity < 0.999 {
		alpha := int(math.Round(clamp01(opacity) * 100000.0))
		fmt.Fprintf(b, `<a:solidFill><a:srgbClr val="%s"><a:alpha val="%d"/></a:srgbClr></a:solidFill>`, hexColor, alpha)
	} else {
		fmt.Fprintf(b, `<a:solidFill><a:srgbClr val="%s"/></a:solidFill>`, hexColor)
	}
	if d := strings.TrimSpace(dash); d != "" && !strings.EqualFold(d, "none") {
		b.WriteString(`<a:prstDash val="dash"/>`)
	}
	if headArrow {
		b.WriteString(`<a:headEnd type="triangle" w="med" len="med"/>`)
	}
	if tailArrow {
		b.WriteString(`<a:tailEnd type="triangle" w="med" len="med"/>`)
	}
	b.WriteString(`</a:ln>`)
}

// --- Helpers ---

func estimateTextWidth(s string, fontSize float64) float64 {
	var units float64
	for _, r := range s {
		if r > 0x2E7F { // CJK / wide glyphs
			units += 1.05
		} else {
			units += 0.6
		}
	}
	return units * fontSize
}

func hasMarkerAttr(v string) bool {
	s := strings.TrimSpace(v)
	return s != "" && !strings.EqualFold(s, "none")
}

func isNoneColor(s string) bool {
	c := strings.ToLower(strings.TrimSpace(s))
	return c == "" || c == "none" || c == "transparent"
}

func parseSVGColor(s string) (string, bool) {
	c := strings.ToLower(strings.TrimSpace(s))
	if c == "" || c == "none" || c == "transparent" {
		return "", false
	}
	if strings.HasPrefix(c, "#") {
		h := c[1:]
		if len(h) == 3 {
			return strings.ToUpper(string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})), true
		}
		if len(h) == 6 {
			return strings.ToUpper(h), true
		}
		return "", false
	}
	if m := reRGBColor.FindStringSubmatch(c); len(m) == 4 {
		r, _ := strconv.Atoi(m[1])
		g, _ := strconv.Atoi(m[2])
		bl, _ := strconv.Atoi(m[3])
		return fmt.Sprintf("%02X%02X%02X", clampByte(r), clampByte(g), clampByte(bl)), true
	}
	if named, ok := svgNamedColors[c]; ok {
		return named, true
	}
	return "", false
}

var svgNamedColors = map[string]string{
	"black":      "000000",
	"white":      "FFFFFF",
	"red":        "FF0000",
	"green":      "008000",
	"blue":       "0000FF",
	"yellow":     "FFFF00",
	"cyan":       "00FFFF",
	"magenta":    "FF00FF",
	"gray":       "808080",
	"grey":       "808080",
	"lightgray":  "D3D3D3",
	"lightgrey":  "D3D3D3",
	"darkgray":   "A9A9A9",
	"darkgrey":   "A9A9A9",
	"silver":     "C0C0C0",
	"orange":     "FFA500",
	"purple":     "800080",
	"navy":       "000080",
	"teal":       "008080",
	"maroon":     "800000",
	"olive":      "808000",
	"lime":       "00FF00",
	"aqua":       "00FFFF",
	"fuchsia":    "FF00FF",
	"brown":      "A52A2A",
	"pink":       "FFC0CB",
	"gold":       "FFD700",
	"lightblue":  "ADD8E6",
	"lightgreen": "90EE90",
	"darkblue":   "00008B",
	"darkgreen":  "006400",
	"darkred":    "8B0000",
}

func parseLength(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	for _, suf := range []string{"px", "pt", "em", "rem", "%"} {
		if strings.HasSuffix(s, suf) {
			s = strings.TrimSpace(strings.TrimSuffix(s, suf))
			break
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func parseNumbers(s string) []float64 {
	matches := reNumber.FindAllString(s, -1)
	out := make([]float64, 0, len(matches))
	for _, m := range matches {
		if v, err := strconv.ParseFloat(m, 64); err == nil {
			out = append(out, v)
		}
	}
	return out
}

func boundingBoxPoints(pts []svgPoint) (minX, minY, maxX, maxY float64) {
	minX, minY = math.MaxFloat64, math.MaxFloat64
	maxX, maxY = -math.MaxFloat64, -math.MaxFloat64
	for _, p := range pts {
		if p.x < minX {
			minX = p.x
		}
		if p.y < minY {
			minY = p.y
		}
		if p.x > maxX {
			maxX = p.x
		}
		if p.y > maxY {
			maxY = p.y
		}
	}
	return
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clampByte(v int) int {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return v
}

func xmlEscapeText(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}
