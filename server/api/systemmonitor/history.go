package systemmonitor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

const (
	defaultLogRetentionDays = 30
	retentionEnv            = "SYSTEM_MONITOR_LOG_RETENTION_DAYS"
	cleanupInterval         = time.Hour
)

type logTab struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	CreatedAt string `json:"created_at"`
}

var (
	validTabIDPattern = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}(?:-[0-9]{2})?$`)
	cleanupMu         sync.Mutex
	lastCleanup       time.Time
)

func logRoot() string {
	root := os.Getenv("SYSTEM_MONITOR_LOG_ROOT")
	if root == "" {
		home, _ := os.UserHomeDir()
		root = filepath.Join(home, "Apps", "ChenWebLog", "system-monitor")
	}
	return root
}

func historyDir(id string) string {
	return filepath.Join(logRoot(), "history", id)
}

func logRetention() time.Duration {
	raw := strings.TrimSpace(os.Getenv(retentionEnv))
	if raw == "" {
		return time.Duration(defaultLogRetentionDays) * 24 * time.Hour
	}
	days, err := strconv.Atoi(raw)
	if err != nil || days <= 0 {
		return time.Duration(defaultLogRetentionDays) * 24 * time.Hour
	}
	return time.Duration(days) * 24 * time.Hour
}

func nextArchiveName(dir string, now time.Time) string {
	base := now.Local().Format("20060102-150405")
	name := base + ".log"
	if _, err := os.Stat(filepath.Join(dir, name)); os.IsNotExist(err) {
		return name
	}
	for i := 1; i < 100; i++ {
		candidate := fmt.Sprintf("%s-%02d.log", base, i)
		if _, err := os.Stat(filepath.Join(dir, candidate)); os.IsNotExist(err) {
			return candidate
		}
	}
	return fmt.Sprintf("%s-%d.log", base, now.UnixNano())
}

func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return os.Remove(src)
}

// archiveSourceLog moves the current active log for source id into its history
// directory so the restarted process starts with a fresh empty log.
func archiveSourceLog(id string, now time.Time) error {
	selected, ok := selectSources(id)
	if !ok || len(selected) == 0 {
		return nil
	}
	s := selected[0]
	if s.id == "clickhouse" {
		return nil
	}
	dir := historyDir(s.id)
	if s.id == "mirage" {
		res := currentMirageStatus(context.Background())
		if !res.status.logsOK || len(res.status.lines) == 0 {
			cleanupExpiredLogs(logRoot(), logRetention(), now)
			return nil
		}
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		content, _ := mirageLogContent(res.status.lines)
		dst := filepath.Join(dir, nextArchiveName(dir, now))
		if err := os.WriteFile(dst, []byte(content), 0644); err != nil {
			return err
		}
		cleanupExpiredLogs(logRoot(), logRetention(), now)
		return nil
	}

	if s.directory {
		p := sourceDir(s)
		candidates, _ := filepath.Glob(filepath.Join(p, "log_*"))
		candidates = append(candidates, filepath.Join(p, "app.log"))
		var existing []string
		for _, c := range candidates {
			if _, err := os.Stat(c); err == nil {
				existing = append(existing, c)
			}
		}
		if len(existing) == 0 {
			cleanupExpiredLogs(logRoot(), logRetention(), now)
			return nil
		}
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		newest := sourcePath(s)
		dst := filepath.Join(dir, nextArchiveName(dir, now))
		if err := moveFile(newest, dst); err != nil {
			return err
		}
		_ = os.WriteFile(newest, nil, 0644)
		for _, c := range existing {
			if c == newest {
				continue
			}
			extraDst := filepath.Join(dir, nextArchiveName(dir, now))
			_ = moveFile(c, extraDst)
		}
		cleanupExpiredLogs(logRoot(), logRetention(), now)
		return nil
	}

	srcPath := sourcePath(s)
	if _, err := os.Stat(srcPath); os.IsNotExist(err) {
		cleanupExpiredLogs(logRoot(), logRetention(), now)
		return nil
	} else if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	dst := filepath.Join(dir, nextArchiveName(dir, now))
	if err := moveFile(srcPath, dst); err != nil {
		return err
	}
	_ = os.WriteFile(srcPath, nil, 0644)
	cleanupExpiredLogs(logRoot(), logRetention(), now)
	return nil
}

func parseTabTimestamp(tabID string, fallback time.Time) time.Time {
	if len(tabID) >= 15 {
		if t, err := time.ParseInLocation("20060102-150405", tabID[:15], time.Local); err == nil {
			return t
		}
	}
	return fallback
}

func formatTabLabel(t time.Time) string {
	return t.Local().Format("20060102 1504")
}

func listLogTabs(id string) []logTab {
	entries, err := os.ReadDir(historyDir(id))
	if err != nil {
		return nil
	}
	tabs := make([]logTab, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".log") {
			continue
		}
		tabID := strings.TrimSuffix(entry.Name(), ".log")
		if !validTabIDPattern.MatchString(tabID) {
			continue
		}
		info, err := entry.Info()
		var fallback time.Time
		if err == nil {
			fallback = info.ModTime()
		} else {
			fallback = time.Now()
		}
		ts := parseTabTimestamp(tabID, fallback)
		tabs = append(tabs, logTab{
			ID:        tabID,
			Label:     formatTabLabel(ts),
			CreatedAt: ts.Format(time.RFC3339),
		})
	}
	sort.Slice(tabs, func(i, j int) bool {
		return tabs[i].ID > tabs[j].ID
	})
	return tabs
}

func cleanupExpiredLogsIfNeeded(now time.Time) {
	cleanupMu.Lock()
	if !lastCleanup.IsZero() && now.Sub(lastCleanup) < cleanupInterval {
		cleanupMu.Unlock()
		return
	}
	lastCleanup = now
	cleanupMu.Unlock()
	cleanupExpiredLogs(logRoot(), logRetention(), now)
}

func cleanupExpiredLogs(root string, retention time.Duration, now time.Time) {
	if retention <= 0 {
		return
	}
	historyRoot := filepath.Join(root, "history")
	sourceDirs, err := os.ReadDir(historyRoot)
	if err != nil {
		return
	}
	for _, sd := range sourceDirs {
		if !sd.IsDir() {
			continue
		}
		dirPath := filepath.Join(historyRoot, sd.Name())
		files, err := os.ReadDir(dirPath)
		if err != nil {
			continue
		}
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".log") {
				continue
			}
			tabID := strings.TrimSuffix(f.Name(), ".log")
			info, err := f.Info()
			if err != nil {
				continue
			}
			ts := parseTabTimestamp(tabID, info.ModTime())
			if now.Sub(ts) > retention {
				_ = os.Remove(filepath.Join(dirPath, f.Name()))
			}
		}
	}
}

// ReadTab handles GET /system-admin/system-monitor/:source/logs/:tabId.
func ReadTab(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261214-401")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, map[string]any{"status": false})
	}
	if !isAdmin(user) {
		return c.JSON(http.StatusForbidden, map[string]any{"status": false})
	}
	id := c.Param("source")
	if id == "deepseek-watcher" && !hasRole(user, "semos_dev") {
		return c.JSON(http.StatusForbidden, map[string]any{"status": false, "error_msg": "semos_dev role required (MID-20261214-94)"})
	}
	if _, ok := selectSources(id); !ok {
		return c.JSON(http.StatusBadRequest, map[string]any{"status": false, "error_msg": "unknown source (MID-20261214-97)"})
	}
	tabID := c.Param("tabId")
	if !validTabIDPattern.MatchString(tabID) {
		return c.JSON(http.StatusBadRequest, map[string]any{"status": false, "error_msg": "invalid tab id (MID-20261214-01)"})
	}
	path := filepath.Join(historyDir(id), tabID+".log")
	content, truncated, err := readTail(path, maxBytes)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return c.JSON(http.StatusNotFound, map[string]any{"status": false, "error_msg": "log tab not found (MID-20261214-07)"})
		}
		rc.GetLogger().Error("system monitor archived log read failed (MID-20261214-09)", "loc", "MID-20261214-09", "source", id, "tab", tabID, "error", err)
		return c.JSON(http.StatusInternalServerError, map[string]any{"status": false, "error_msg": "unable to read log tab (MID-20261214-10)"})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status":    true,
		"content":   content,
		"truncated": truncated,
		"state":     "ok",
	})
}
