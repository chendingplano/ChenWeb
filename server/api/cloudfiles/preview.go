package cloudfiles

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// TypstError is one compile error, with the file as the user sees it.
type TypstError struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	Message string `json:"message"`
}

// typstFailure is returned when a Typst document does not compile.
type typstFailure struct {
	Errors []TypstError
	Raw    string
}

var typstDiag = regexp.MustCompile(`^(.+?):(\d+):(\d+): (error|warning): (.*)$`)

// parseTypstErrors reads Typst's short diagnostics. prefix is added to each file so it reads as
// a path in the user's space; draftName/realName map the draft's temporary file back.
func parseTypstErrors(out, prefix, draftName, realName string) []TypstError {
	errs := []TypstError{}
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		m := typstDiag.FindStringSubmatch(strings.TrimSpace(sc.Text()))
		if m == nil || m[4] != "error" {
			continue
		}
		file := filepath.ToSlash(strings.TrimPrefix(m[1], "/"))
		if draftName != "" {
			file = strings.ReplaceAll(file, draftName, realName)
		}
		line, _ := strconv.Atoi(m[2])
		col, _ := strconv.Atoi(m[3])
		errs = append(errs, TypstError{File: joinRel(prefix, file), Line: line, Column: col, Message: m[5]})
	}
	return errs
}

func (s *Service) convertSlots() chan struct{} {
	s.once.Do(func() { s.convertSem = make(chan struct{}, 2) })
	return s.convertSem
}

// runTool runs an external program with the conversion time limit, killing its whole process
// group on timeout (LibreOffice starts a child process).
func (s *Service) runTool(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	timeout := time.Duration(s.Settings().Explorer.ConvertTimeoutSeconds) * time.Second
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return out, context.DeadlineExceeded
	}
	return out, err
}

// PDFResult is a PDF to serve, removed after serving when Temporary is set.
type PDFResult struct {
	Path      string
	Temporary bool
}

// PDF returns a PDF of a file: PDFs as they are, Office files converted by LibreOffice and
// cached by fingerprint, Typst files compiled for each request.
func (s *Service) PDF(ctx context.Context, c Caller, loc Location) (*PDFResult, *typstFailure, *apiError) {
	t, err := s.resolve(ctx, c, loc)
	if err != nil {
		return nil, nil, err
	}
	if err := need(t, LevelView); err != nil {
		return nil, nil, err
	}
	if err := needExisting(t); err != nil {
		return nil, nil, err
	}
	if t.IsDir {
		return nil, nil, badRequest("not_file", "This item is a folder", "MID-20261130-99")
	}
	s.logRead(ctx, c, t, false, "")
	switch kindFor(t.Rel) {
	case "pdf":
		return &PDFResult{Path: t.Disk}, nil, nil
	case "office":
		p, err := s.officePDF(ctx, t)
		return p, nil, err
	case "typst":
		data, rerr := os.ReadFile(t.Disk)
		if rerr != nil {
			return nil, nil, fail(500, "internal", "The file could not be read", "MID-20261130-11")
		}
		return s.typstPDF(ctx, c, t, data, false)
	}
	return nil, nil, badRequest("no_pdf", "This kind of file has no PDF preview", "MID-20261130-15")
}

// TrashPDF returns a PDF of a deleted file for viewing, to those who may restore it: PDFs as they
// are and Office files converted. A Typst file in the trash is shown as its source, since its
// imports are no longer beside it.
func (s *Service) TrashPDF(ctx context.Context, c Caller, id int64) (*PDFResult, *apiError) {
	disk, name, err := s.TrashFile(ctx, c, id, false)
	if err != nil {
		return nil, err
	}
	switch kindFor(name) {
	case "pdf":
		return &PDFResult{Path: disk}, nil
	case "office":
		return s.officePDF(ctx, &target{Disk: disk, Rel: name})
	}
	return nil, badRequest("no_pdf", "This kind of file has no PDF preview", "MID-20261207-32")
}

// TypstDraftPDF compiles unsynced text of a Typst file in the file's place.
func (s *Service) TypstDraftPDF(ctx context.Context, c Caller, loc Location, body string) (*PDFResult, *typstFailure, *apiError) {
	t, err := s.editTarget(ctx, c, loc)
	if err != nil {
		return nil, nil, err
	}
	if kindFor(t.Rel) != "typst" {
		return nil, nil, badRequest("not_typst", "This is not a Typst file", "MID-20261130-42")
	}
	if err := s.checkBodySize(body); err != nil {
		return nil, nil, err
	}
	return s.typstPDF(ctx, c, t, []byte(body), true)
}

func (s *Service) previewDir() (string, *apiError) {
	dir := s.Settings().Explorer.PreviewDir
	if dir == "" {
		return "", fail(http.StatusUnprocessableEntity, "preview_off", "Previews of this kind are turned off: [explorer] preview_dir is not set", "MID-20261130-53")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fail(500, "internal", "The preview folder could not be made", "MID-20261130-56")
	}
	return dir, nil
}

func (s *Service) officePDF(ctx context.Context, t *target) (*PDFResult, *apiError) {
	dir, err := s.previewDir()
	if err != nil {
		return nil, err
	}
	fp, _, ferr := fingerprintFile(t.Disk)
	if ferr != nil {
		return nil, fail(500, "internal", "The file could not be read", "MID-20261130-68")
	}
	cached := filepath.Join(dir, "office-"+fp+".pdf")
	if _, serr := os.Stat(cached); serr == nil {
		return &PDFResult{Path: cached}, nil
	}
	slots := s.convertSlots()
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return nil, fail(http.StatusServiceUnavailable, "busy", "The preview was cancelled", "MID-20261130-79")
	}
	work, werr := os.MkdirTemp("", "semos-office-")
	if werr != nil {
		return nil, fail(500, "internal", "The preview could not be made", "MID-20261130-83")
	}
	defer os.RemoveAll(work)
	name := baseRel(t.Rel)
	in := filepath.Join(work, "in", name)
	if err := os.MkdirAll(filepath.Dir(in), 0o755); err != nil {
		return nil, fail(500, "internal", "The preview could not be made", "MID-20261130-89")
	}
	if err := copyFile(t.Disk, in); err != nil {
		return nil, fail(500, "internal", "The preview could not be made", "MID-20261130-92")
	}
	out := filepath.Join(work, "out")
	converter := s.Settings().Explorer.OfficeConverter
	output, rerr := s.runTool(ctx, work, converter, "--headless", "--norestore", "--nolockcheck",
		"-env:UserInstallation=file://"+filepath.ToSlash(filepath.Join(work, "profile")), "--convert-to", "pdf", "--outdir", out, in)
	if errors.Is(rerr, exec.ErrNotFound) || errors.Is(rerr, os.ErrNotExist) {
		return nil, fail(http.StatusUnprocessableEntity, "office_unavailable", "Office previews are not available: LibreOffice cannot be run on the server", "MID-20261130-99")
	}
	if errors.Is(rerr, context.DeadlineExceeded) {
		secs := strconv.Itoa(s.Settings().Explorer.ConvertTimeoutSeconds)
		return nil, fail(http.StatusUnprocessableEntity, "convert_timeout", "The conversion took longer than "+secs+" seconds", "MID-20261130-03", "seconds", secs)
	}
	pdf := filepath.Join(out, strings.TrimSuffix(name, filepath.Ext(name))+".pdf")
	if _, serr := os.Stat(pdf); rerr != nil || serr != nil {
		_ = output
		return nil, fail(http.StatusUnprocessableEntity, "convert_failed", "LibreOffice could not convert this file", "MID-20261130-08")
	}
	if err := moveAll(pdf, cached); err != nil {
		return nil, fail(500, "internal", "The preview could not be stored", "MID-20261130-11")
	}
	return &PDFResult{Path: cached}, nil
}

// typstPDF compiles Typst source. The compile limit is the user's Cloud Files folder, or the
// topmost shared folder whose grant includes subfolders; without one the file is compiled alone
// in a temporary folder, so a document never pulls in files its reader may not see.
func (s *Service) typstPDF(ctx context.Context, c Caller, t *target, source []byte, draft bool) (*PDFResult, *typstFailure, *apiError) {
	work, werr := os.MkdirTemp("", "semos-typst-")
	if werr != nil {
		return nil, nil, fail(500, "internal", "The preview could not be made", "MID-20261130-22")
	}
	cleanup := func() { os.RemoveAll(work) }
	limitDisk, prefix := t.Base, ""
	if t.Loc.Space == "shared" {
		if limit, ok := compileLimit(c, t.Grants, t.Rel); ok {
			limitDisk, prefix = diskPath(t.Base, limit), limit
		} else {
			limitDisk, prefix = filepath.Join(work, "alone"), parentRel(t.Rel)
		}
	}
	name := baseRel(t.Rel)
	input := t.Disk
	draftName := ""
	if limitDisk == filepath.Join(work, "alone") {
		input = filepath.Join(limitDisk, name)
		if err := os.MkdirAll(limitDisk, 0o755); err != nil || os.WriteFile(input, source, 0o644) != nil {
			cleanup()
			return nil, nil, fail(500, "internal", "The preview could not be made", "MID-20261130-40")
		}
	} else if draft {
		draftName = ".semos-preview-" + randomHex(6) + ".typ"
		input = filepath.Join(filepath.Dir(t.Disk), draftName)
		if err := os.WriteFile(input, source, 0o644); err != nil {
			cleanup()
			return nil, nil, fail(500, "internal", "The preview could not be made", "MID-20261130-47")
		}
		defer os.Remove(input)
	}
	out := filepath.Join(work, "out.pdf")
	output, rerr := s.runTool(ctx, limitDisk, "typst", "compile", "--root", limitDisk, "--diagnostic-format", "short", input, out)
	if errors.Is(rerr, exec.ErrNotFound) {
		cleanup()
		return nil, nil, fail(http.StatusUnprocessableEntity, "typst_unavailable", "Typst previews are not available: typst cannot be run on the server", "MID-20261130-55")
	}
	if errors.Is(rerr, context.DeadlineExceeded) {
		cleanup()
		secs := strconv.Itoa(s.Settings().Explorer.ConvertTimeoutSeconds)
		return nil, nil, fail(http.StatusUnprocessableEntity, "convert_timeout", "The compile took longer than "+secs+" seconds", "MID-20261130-60", "seconds", secs)
	}
	if rerr != nil {
		cleanup()
		text := strings.ReplaceAll(string(bytes.TrimSpace(output)), limitDisk+string(filepath.Separator), "")
		return nil, &typstFailure{Errors: parseTypstErrors(text, prefix, draftName, name), Raw: text}, nil
	}
	// The caller serves the PDF and then removes the temporary folder holding it.
	return &PDFResult{Path: out, Temporary: true}, nil, nil
}
