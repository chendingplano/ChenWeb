package cloudfiles

import (
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/chendingplano/deepdoc/server/api/cloudfiles/syncrules"
	"github.com/labstack/echo/v4"
)

// The Cloud File driver's downloads (openspec cloud-file-driver, sync-driver-distribution). The
// release files sit in [cloud_files].driver_dir with their SHA256SUMS and its signature. Both
// routes are open: the download page is read before a device signs in, and drivers update from
// them. Only files listed in SHA256SUMS are offered.

const driverFilesPath = "/api/v1/sync/driver/files/"

// DriverFile is one release file on the download list.
type DriverFile struct {
	syncrules.Release
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	URL    string `json:"url"`
}

// DriverReleases is the download list: the files, newest version first, and the signed
// SHA256SUMS the driver checks an update against.
type DriverReleases struct {
	Published bool         `json:"published"`
	Files     []DriverFile `json:"files"`
	Sums      string       `json:"sums,omitempty"`
	Signature string       `json:"signature,omitempty"`
}

// readDriverReleases reads driver_dir. A missing directory or SHA256SUMS means not published.
func readDriverReleases(dir string) (DriverReleases, error) {
	out := DriverReleases{Files: []DriverFile{}}
	if dir == "" {
		return out, nil
	}
	sums, err := os.ReadFile(filepath.Join(dir, syncrules.SumsFile))
	if os.IsNotExist(err) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	sig, err := os.ReadFile(filepath.Join(dir, syncrules.SigFile))
	if err != nil && !os.IsNotExist(err) {
		return out, err
	}
	for name, sum := range syncrules.ParseSums(string(sums)) {
		rel, ok := syncrules.ParseReleaseName(name)
		if !ok {
			continue
		}
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		out.Files = append(out.Files, DriverFile{Release: rel, Size: info.Size(), SHA256: sum, URL: driverFilesPath + name})
	}
	sort.Slice(out.Files, func(i, j int) bool {
		a, b := out.Files[i], out.Files[j]
		if c := syncrules.CompareVersions(a.Version, b.Version); c != 0 {
			return c > 0
		}
		return a.Name < b.Name
	})
	out.Published = len(out.Files) > 0
	if out.Published {
		out.Sums, out.Signature = string(sums), strings.TrimSpace(string(sig))
	}
	return out, nil
}

// driverReleases answers GET /sync/driver/releases.
func (h *SyncHandler) driverReleases(c echo.Context) error {
	dir := h.Service.Settings().Files.DriverDir
	res, err := readDriverReleases(dir)
	if err != nil {
		h.Logger.Error("driver releases not read", "dir", dir, "error", err, "loc", "MID-20261207-85")
		e := fail(http.StatusInternalServerError, "internal", "The list of sync program downloads could not be read", "MID-20261207-86")
		return c.JSON(e.Status, e)
	}
	c.Response().Header().Set("Cache-Control", "no-cache")
	return c.JSON(http.StatusOK, res)
}

// driverFile answers GET /sync/driver/files/:name with a release file, SHA256SUMS or its
// signature. Any other name is not found, so nothing else in driver_dir can be read.
func (h *SyncHandler) driverFile(c echo.Context) error {
	name := c.Param("name")
	dir := h.Service.Settings().Files.DriverDir
	notFound := fail(http.StatusNotFound, "not_found", "No such sync program download", "MID-20261207-98")
	res, err := readDriverReleases(dir)
	if err != nil || !res.Published {
		return c.JSON(notFound.Status, notFound)
	}
	listed := name == syncrules.SumsFile || (name == syncrules.SigFile && res.Signature != "")
	for _, f := range res.Files {
		listed = listed || f.Name == name
	}
	if !listed {
		return c.JSON(notFound.Status, notFound)
	}
	h.Logger.Info("sync program downloaded", "file", name, "ip", c.RealIP())
	return c.Attachment(filepath.Join(dir, name), name)
}

// driverLatest answers GET /sync/driver/latest/:platform (such as linux-amd64 or darwin-arm64)
// with the newest release file for that system. It serves the file itself rather than redirecting,
// so a plain `curl -o` works; the file's real name, which carries the version and is the name in
// SHA256SUMS, is in Content-Disposition and X-Semos-Sync-File.
func (h *SyncHandler) driverLatest(c echo.Context) error {
	platform := c.Param("platform")
	dir := h.Service.Settings().Files.DriverDir
	res, err := readDriverReleases(dir)
	if err == nil {
		for _, f := range res.Files { // newest first
			if f.OS+"-"+f.Arch == platform {
				h.Logger.Info("sync program downloaded", "file", f.Name, "via", "latest", "ip", c.RealIP())
				c.Response().Header().Set("Cache-Control", "no-cache")
				c.Response().Header().Set("X-Semos-Sync-File", f.Name)
				return c.Attachment(filepath.Join(dir, f.Name), f.Name)
			}
		}
	}
	e := fail(http.StatusNotFound, "not_found", "No sync program download for this system: "+platform+" (use darwin-arm64, darwin-amd64, linux-amd64, linux-arm64 or windows-amd64)", "MID-20261208-32")
	return c.JSON(e.Status, e)
}
