// otel-service manages ChenWeb's single native upstream collector as a user service.
package main

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/chendingplano/shared/go/api/loggerutil"
)

func prepareRun(home string) error {
	if os.Getenv("CLICKHOUSE_HOST") == "" || os.Getenv("CLICKHOUSE_USERNAME") == "" || os.Getenv("CLICKHOUSE_PASSWORD") == "" {
		return fmt.Errorf("configure CLICKHOUSE_HOST, CLICKHOUSE_USERNAME and CLICKHOUSE_PASSWORD (MID-20261211-19)")
	}
	if os.Getenv("CLICKHOUSE_NATIVE_PORT") == "" {
		_ = os.Setenv("CLICKHOUSE_NATIVE_PORT", "9000")
	}
	state := stateDir(home)
	_ = os.Setenv("OTEL_COLLECTOR_STATE_DIR", state)
	if err := os.MkdirAll(filepath.Join(state, "checkpoints"), 0700); err != nil {
		return err
	}
	if os.Getenv("OTEL_LOG_FILE") == "" {
		dir := os.Getenv("GO_BACKEND_LOG_DIR")
		if dir == "" {
			return fmt.Errorf("GO_BACKEND_LOG_DIR must be set; use mise obs-run (MID-20261211-32)")
		}
		_ = os.Setenv("OTEL_LOG_FILE", filepath.Join(dir, "app.log"))
	}
	return nil
}

func stateDir(home string) string {
	if p := os.Getenv("OTEL_COLLECTOR_STATE_DIR"); p != "" {
		return p
	}
	return filepath.Join(home, ".local", "state", "chenweb-otel")
}

func main() {
	logger := loggerutil.CreateDefaultLogger("20261211-682")
	code := 0
	err := func() error {
		if len(os.Args) != 2 {
			return fmt.Errorf("usage: otel-service install|validate|up|down|status|logs|run (MID-20261211-51)")
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		root, err := os.Getwd()
		if err != nil {
			return err
		}
		action := os.Args[1]
		if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
			return fmt.Errorf("native collector management supports macOS and Linux (MID-20261211-63)")
		}
		logger.Info("native collector operation (MID-20261211-65)", "operation", action)
		switch action {
		case "install":
			return install(home)
		case "run", "validate":
			if err = prepareRun(home); err != nil {
				return err
			}
			bin := binaryPath(home)
			config := filepath.Join(root, "observability", "otel-collector.yaml")
			if _, err = os.Stat(bin); err != nil {
				return fmt.Errorf("native collector missing; run mise obs-install (MID-20261211-76)")
			}
			args := []string{bin, "--config", config}
			if action == "validate" {
				return command(bin, "validate", "--config", config)
			}
			return syscall.Exec(bin, args, os.Environ())
		case "up":
			if err = prepareRun(home); err != nil {
				return err
			}
			return startService(runtime.GOOS, home, root, stateDir(home))
		case "down":
			return stopService(runtime.GOOS, home)
		case "status":
			resp, e := (&http.Client{Timeout: time.Second}).Get("http://127.0.0.1:13134/")
			ready := false
			if e == nil {
				resp.Body.Close()
				ready = resp.StatusCode == 200
			}
			if !loaded(runtime.GOOS) || !ready {
				return fmt.Errorf("native collector is not running or ready (MID-20261211-98)")
			}
			logger.Info("native collector is ready (MID-20261211-00)", "version", collectorVersion)
			return nil
		case "logs":
			name, args := "tail", []string{"-n", "100", "-F", filepath.Join(stateDir(home), "collector.log")}
			if runtime.GOOS == "linux" {
				name, args = "journalctl", []string{"--user", "-u", serviceLabel + ".service", "-n", "100", "-f"}
			}
			bin, err := exec.LookPath(name)
			if err != nil {
				return err
			}
			return syscall.Exec(bin, append([]string{bin}, args...), os.Environ())
		}
		return fmt.Errorf("unknown collector operation (MID-20261211-13)")
	}()
	if err != nil {
		logger.Error("native collector operation failed (MID-20261211-16)", "error", err)
		code = 1
	}
	logger.Close()
	os.Exit(code)
}
