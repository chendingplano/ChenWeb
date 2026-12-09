package llmadminhandler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chendingplano/deepdoc/server/api/harnessfrontend"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	llm "github.com/chendingplano/shared/go/api/llm"
	"github.com/labstack/echo/v4"
	toml "github.com/pelletier/go-toml/v2"
)

var modelServerLock sync.Mutex
var taskPort = regexp.MustCompile(`(?m)(?:\bPORT=|--port[ =]+)([0-9]+)`)

func localServerAddress(model ApiTypes.LLMModelDef) (*url.URL, error) {
	u, err := url.Parse(model.BaseURL)
	if err != nil || u.Scheme != "http" || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1") || u.Port() == "" {
		return nil, fmt.Errorf("server must use a local HTTP address with a port")
	}
	return u, nil
}

func taskForPort(dir, port string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, "mise.toml"))
	if err != nil {
		return "", err
	}
	var config struct {
		Tasks map[string]struct {
			Run any `toml:"run"`
		} `toml:"tasks"`
	}
	if err := toml.Unmarshal(data, &config); err != nil {
		return "", err
	}
	match := ""
	for name, task := range config.Tasks {
		if !strings.HasPrefix(name, "serve-") {
			continue
		}
		run, ok := task.Run.(string)
		if !ok {
			continue
		}
		for _, part := range taskPort.FindAllStringSubmatch(run, -1) {
			if part[1] == port {
				if match != "" && match != name {
					return "", fmt.Errorf("multiple start tasks match port")
				}
				match = name
			}
		}
	}
	if match == "" {
		return "", fmt.Errorf("no start task matches port")
	}
	return match, nil
}

func localServerDir() string {
	if dir := os.Getenv("LLAMA_CPP_DIR"); dir != "" {
		return dir
	}
	return "../ThirdParty/llama.cpp"
}

func ModelServerStatus(c echo.Context) error {
	rc, ok := harnessfrontend.AdminOnly(c, "20261209-078")
	if !ok {
		return nil
	}
	defer rc.Close()
	model, ok := localModel(c.Param("key"))
	if !ok {
		return c.JSON(http.StatusNotFound, map[string]string{"message": "Model not found (MID-20261209-87)"})
	}
	u, err := localServerAddress(model)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"message": "Model is not configured on this server (MID-20261209-91)"})
	}
	u.Path = "/health"
	u.RawQuery = ""
	client := http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(u.String())
	status := "not_started"
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			status = "active"
		} else {
			status = "starting"
		}
	}
	rc.GetLogger().Info("model server status checked", "key", c.Param("key"), "status", status)
	return c.JSON(http.StatusOK, map[string]string{"status": status})
}

func RestartModelServer(c echo.Context) error {
	rc, ok := harnessfrontend.AdminOnly(c, "20261209-079")
	if !ok {
		return nil
	}
	defer rc.Close()
	model, ok := localModel(c.Param("key"))
	if !ok {
		return c.JSON(http.StatusNotFound, map[string]string{"message": "Model not found (MID-20261209-18)"})
	}
	u, err := localServerAddress(model)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"message": "Model is not configured on this server (MID-20261209-22)"})
	}
	modelServerLock.Lock()
	defer modelServerLock.Unlock()
	dir := localServerDir()
	task, err := taskForPort(dir, u.Port())
	if err != nil {
		rc.GetLogger().Error("model task not found", "error", err)
		return c.JSON(http.StatusBadRequest, map[string]string{"message": "No unique start task is configured for this server (MID-20261209-30)"})
	}
	// Only stop a listener identified as llama-server, never an unrelated process.
	output, lookupErr := exec.Command("lsof", "-nP", "-a", "-iTCP:"+u.Port(), "-sTCP:LISTEN", "-c", "llama-ser", "-t").Output()
	if lookupErr != nil {
		if exit, ok := lookupErr.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
			return c.JSON(http.StatusInternalServerError, map[string]string{"message": "Could not inspect the server process (MID-20261209-36)"})
		}
	}
	for _, line := range strings.Fields(string(output)) {
		pid, parseErr := strconv.Atoi(line)
		if parseErr != nil || pid <= 1 {
			return c.JSON(http.StatusInternalServerError, map[string]string{"message": "Invalid server process (MID-20261209-42)"})
		}
		process, findErr := os.FindProcess(pid)
		if findErr != nil || process.Signal(os.Interrupt) != nil {
			return c.JSON(http.StatusInternalServerError, map[string]string{"message": "Could not stop the server (MID-20261209-46)"})
		}
	}
	if len(strings.Fields(string(output))) > 0 {
		stopped := false
		for i := 0; i < 40; i++ {
			time.Sleep(250 * time.Millisecond)
			if err := exec.Command("lsof", "-nP", "-iTCP:"+u.Port(), "-sTCP:LISTEN", "-t").Run(); err != nil {
				stopped = true
				break
			}
		}
		if !stopped {
			return c.JSON(http.StatusConflict, map[string]string{"message": "Server did not stop (MID-20261209-59)"})
		}
	}
	if err := exec.Command("lsof", "-nP", "-iTCP:"+u.Port(), "-sTCP:LISTEN", "-t").Run(); err == nil {
		return c.JSON(http.StatusConflict, map[string]string{"message": "The model port is already in use (MID-20261209-63)"})
	}
	cmd := exec.CommandContext(c.Request().Context(), "mise", "run", task)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		rc.GetLogger().Error("model server start failed", "error", err, "output", string(out))
		return c.JSON(http.StatusBadGateway, map[string]string{"message": "Server start failed (MID-20261209-69)"})
	}
	rc.GetLogger().Info("model server restart requested", "key", c.Param("key"), "task", task)
	return c.JSON(http.StatusOK, map[string]bool{"ok": true})
}

func localModel(key string) (ApiTypes.LLMModelDef, bool) {
	models, err := readModelsTOML(modelsTOMLPath())
	if err != nil {
		return ApiTypes.LLMModelDef{}, false
	}
	model, ok := models[key]
	return model, ok && model.Host == "llama.cpp"
}

func StreamModelChat(c echo.Context) error {
	rc, ok := harnessfrontend.AdminOnly(c, "20261209-077")
	if !ok {
		return nil
	}
	defer rc.Close()
	var input struct {
		ModelKey string `json:"model_key"`
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := c.Bind(&input); err != nil || len(input.Messages) == 0 || len(input.Messages) > 100 {
		return c.JSON(http.StatusBadRequest, map[string]string{"message": "Invalid chat request (MID-20261209-98)"})
	}
	model, ok := localModel(input.ModelKey)
	if !ok || model.ModelType != "llm" || strings.TrimSpace(model.BaseURL) == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"message": "Select a llama.cpp chat model (MID-20261209-02)"})
	}
	messages := make([]llm.Message, 0, len(input.Messages))
	for _, m := range input.Messages {
		if (m.Role != "user" && m.Role != "assistant") || len(m.Content) > 100000 || strings.TrimSpace(m.Content) == "" {
			return c.JSON(http.StatusBadRequest, map[string]string{"message": "Invalid chat message (MID-20261209-07)"})
		}
		messages = append(messages, llm.Message{Role: llm.Role(m.Role), Content: m.Content})
	}
	apiKey := model.APIKey
	if apiKey == "" {
		apiKey = "local"
	}
	timeout := model.TimeoutSec
	if timeout <= 0 {
		timeout = 300
	}
	client, err := llm.NewClient(llm.ProviderConfig{ID: llm.ProviderOpenAICompatible, BaseURL: strings.TrimRight(model.BaseURL, "/"), APIKey: apiKey, ProfileName: input.ModelKey, Extra: map[string]string{"stream_reasoning": "true"}, HTTPClient: &http.Client{Timeout: time.Duration(timeout) * time.Second}}, rc.GetLogger())
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"message": "Could not prepare the model client (MID-20261209-21)"})
	}
	flusher, ok := c.Response().Writer.(http.Flusher)
	if !ok {
		return c.JSON(http.StatusInternalServerError, map[string]string{"message": "Streaming is unavailable (MID-20261209-25)"})
	}
	c.Response().Header().Set(echo.HeaderContentType, "application/x-ndjson")
	c.Response().Header().Set(echo.HeaderCacheControl, "no-store")
	c.Response().WriteHeader(http.StatusOK)
	encoder := json.NewEncoder(c.Response())
	rc.GetLogger().Info("model chat started", "model_key", input.ModelKey)
	err = client.Stream(c.Request().Context(), llm.Request{UserID: rc.IsAuthenticated().UserId, Model: model.ModelName, PromptName: "model_server_chat", CallReason: "model_server_chat", CallLoc: "20261209-077", Messages: messages}, func(chunk llm.StreamChunk) error {
		if chunk.ReasoningDelta != "" {
			if err := encoder.Encode(map[string]string{"reasoning": chunk.ReasoningDelta}); err != nil {
				return err
			}
			flusher.Flush()
		}
		if chunk.Delta == "" {
			return nil
		}
		if err := encoder.Encode(map[string]string{"delta": chunk.Delta}); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	})
	if err != nil {
		rc.GetLogger().Error("model chat failed", "loc", "MID-20261209-44", "error", err)
		_ = encoder.Encode(map[string]string{"error": "Model request failed (MID-20261209-44)"})
		flusher.Flush()
		return nil
	}
	rc.GetLogger().Info("model chat completed", "model_key", input.ModelKey)
	return nil
}
