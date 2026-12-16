package desktop

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
)

func TestHandlerValidation(t *testing.T) {
	e := echo.New()

	t.Run("unauthenticated list returns 401 with MID", func(t *testing.T) {
		h := &Handler{resolveOwner: func(c echo.Context) string { return "" }}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/desktop/items?style=mac", nil)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		if err := h.ListItems(c); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "MID-20261216-") {
			t.Fatalf("expected MID in error response, got %s", rec.Body.String())
		}
	})

	t.Run("unsupported desktop style returns 400", func(t *testing.T) {
		h := &Handler{resolveOwner: func(c echo.Context) string { return "user-1" }}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/desktop/items?style=unknown", nil)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		if err := h.ListItems(c); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("unsupported item_type returns 400", func(t *testing.T) {
		h := &Handler{resolveOwner: func(c echo.Context) string { return "user-1" }}
		body := `{"desktop_style":"mac","item_type":"invalid"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/desktop/items", strings.NewReader(body))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		if err := h.CreateItem(c); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("invalid id on patch returns 400", func(t *testing.T) {
		h := &Handler{resolveOwner: func(c echo.Context) string { return "user-1" }}
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/desktop/items/abc", strings.NewReader(`{}`))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		c.SetParamNames("id")
		c.SetParamValues("abc")

		if err := h.UpdateItem(c); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("unauthenticated list apps returns 401 with MID", func(t *testing.T) {
		h := &Handler{resolveOwner: func(c echo.Context) string { return "" }}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/desktop/apps", nil)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		if err := h.ListApps(c); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "MID-20261216-") {
			t.Fatalf("expected MID in error response, got %s", rec.Body.String())
		}
	})

	t.Run("create app missing app_key or name returns 400", func(t *testing.T) {
		h := &Handler{resolveOwner: func(c echo.Context) string { return "user-1" }}
		body := `{"app_key":"","name":""}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/desktop/apps", strings.NewReader(body))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		if err := h.CreateApp(c); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("create app unsupported app_type returns 400", func(t *testing.T) {
		h := &Handler{resolveOwner: func(c echo.Context) string { return "user-1" }}
		body := `{"app_key":"demo","name":"Demo","app_type":"invalid"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/desktop/apps", strings.NewReader(body))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		if err := h.CreateApp(c); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})
}

func TestFetchWeatherFallback(t *testing.T) {
	// Cancelled context forces network call to fail immediately and return fallback.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	snapF := FetchWeather(ctx, nil, "Chicago", "F")
	if snapF.City != "Chicago" || snapF.Unit != "F" || snapF.Source != "fallback" {
		t.Fatalf("unexpected fallback F snapshot: %+v", snapF)
	}

	snapC := FetchWeather(ctx, nil, "Shanghai", "C")
	if snapC.City != "Shanghai" || snapC.Unit != "C" || snapC.Source != "fallback" {
		t.Fatalf("unexpected fallback C snapshot: %+v", snapC)
	}
}

func TestGetWeatherHandler(t *testing.T) {
	e := echo.New()
	h := &Handler{
		weatherClient: &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusServiceUnavailable,
					Body:       http.NoBody,
				}, nil
			}),
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/desktop/weather?city=Chicago&unit=F", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := h.GetWeather(c); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var snap WeatherSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if snap.City != "Chicago" || snap.Unit != "F" {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
}

func TestStateHandlerValidation(t *testing.T) {
	e := echo.New()

	t.Run("unauthenticated get state returns 401 with MID", func(t *testing.T) {
		h := &Handler{resolveOwner: func(c echo.Context) string { return "" }}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/desktop/state?style=mac", nil)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		if err := h.GetState(c); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "MID-20261216-") {
			t.Fatalf("expected MID in error response, got %s", rec.Body.String())
		}
	})

	t.Run("unsupported style on get state returns 400", func(t *testing.T) {
		h := &Handler{resolveOwner: func(c echo.Context) string { return "user-1" }}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/desktop/state?style=unknown", nil)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		if err := h.GetState(c); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("patch state rejects non-object JSON with 400", func(t *testing.T) {
		h := &Handler{resolveOwner: func(c echo.Context) string { return "user-1" }}
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/desktop/state?style=mac", strings.NewReader(`[1,2,3]`))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		if err := h.PatchState(c); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "MID-20261216-") {
			t.Fatalf("expected MID in error response, got %s", rec.Body.String())
		}
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}
