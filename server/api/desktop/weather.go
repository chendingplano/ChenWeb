package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// WeatherSnapshot is returned to the Weather desktop widget.
type WeatherSnapshot struct {
	City        string `json:"city"`
	Temperature int    `json:"temperature"`
	High        int    `json:"high"`
	Low         int    `json:"low"`
	Unit        string `json:"unit"`
	Condition   string `json:"condition"`
	WeatherCode int    `json:"weather_code"`
	Source      string `json:"source"`
}

type geoResponse struct {
	Results []struct {
		Name      string  `json:"name"`
		Latitude  float64 `json:"latitude"`
		Longitude float64 `json:"longitude"`
	} `json:"results"`
}

type forecastResponse struct {
	Current struct {
		Temperature2m float64 `json:"temperature_2m"`
		WeatherCode   int     `json:"weather_code"`
	} `json:"current"`
	Daily struct {
		Temperature2mMax []float64 `json:"temperature_2m_max"`
		Temperature2mMin []float64 `json:"temperature_2m_min"`
	} `json:"daily"`
}

func weatherConditionFromCode(code int) string {
	switch {
	case code == 0:
		return "Clear"
	case code == 1:
		return "Mainly Clear"
	case code == 2:
		return "Partly Cloudy"
	case code == 3:
		return "Mostly Cloudy"
	case code == 45 || code == 48:
		return "Foggy"
	case code >= 51 && code <= 57:
		return "Drizzle"
	case code >= 61 && code <= 67:
		return "Rain"
	case code >= 71 && code <= 77:
		return "Snow"
	case code >= 80 && code <= 82:
		return "Rain Showers"
	case code >= 85 && code <= 86:
		return "Snow Showers"
	case code >= 95:
		return "Thunderstorm"
	default:
		return "Mostly Cloudy"
	}
}

func fallbackWeather(city, unit string) WeatherSnapshot {
	if strings.ToUpper(unit) == "C" {
		return WeatherSnapshot{
			City:        city,
			Temperature: -6,
			High:        0,
			Low:         -7,
			Unit:        "C",
			Condition:   "Mostly Cloudy",
			WeatherCode: 3,
			Source:      "fallback",
		}
	}
	return WeatherSnapshot{
		City:        city,
		Temperature: 20,
		High:        32,
		Low:         20,
		Unit:        "F",
		Condition:   "Mostly Cloudy",
		WeatherCode: 3,
		Source:      "fallback",
	}
}

// FetchWeather retrieves live weather for city using Open-Meteo (no API key
// required), falling back gracefully when unreachable.
func FetchWeather(ctx context.Context, client *http.Client, city, unit string) WeatherSnapshot {
	city = strings.TrimSpace(city)
	if city == "" {
		city = "Chicago"
	}
	unit = strings.ToUpper(strings.TrimSpace(unit))
	if unit != "C" {
		unit = "F"
	}
	if client == nil {
		client = &http.Client{Timeout: 4 * time.Second}
	}

	geoURL := fmt.Sprintf("https://geocoding-api.open-meteo.com/v1/search?name=%s&count=1&language=en&format=json", url.QueryEscape(city))
	geoReq, err := http.NewRequestWithContext(ctx, http.MethodGet, geoURL, nil)
	if err != nil {
		return fallbackWeather(city, unit)
	}
	geoResp, err := client.Do(geoReq)
	if err != nil {
		return fallbackWeather(city, unit)
	}
	defer geoResp.Body.Close()
	if geoResp.StatusCode != http.StatusOK {
		return fallbackWeather(city, unit)
	}

	var geo geoResponse
	if err := json.NewDecoder(geoResp.Body).Decode(&geo); err != nil || len(geo.Results) == 0 {
		return fallbackWeather(city, unit)
	}
	loc := geo.Results[0]

	tempUnit := "fahrenheit"
	if unit == "C" {
		tempUnit = "celsius"
	}
	forecastURL := fmt.Sprintf(
		"https://api.open-meteo.com/v1/forecast?latitude=%.4f&longitude=%.4f&current=temperature_2m,weather_code&daily=temperature_2m_max,temperature_2m_min&temperature_unit=%s&timezone=auto&forecast_days=1",
		loc.Latitude, loc.Longitude, tempUnit,
	)
	fcReq, err := http.NewRequestWithContext(ctx, http.MethodGet, forecastURL, nil)
	if err != nil {
		return fallbackWeather(city, unit)
	}
	fcResp, err := client.Do(fcReq)
	if err != nil {
		return fallbackWeather(city, unit)
	}
	defer fcResp.Body.Close()
	if fcResp.StatusCode != http.StatusOK {
		return fallbackWeather(city, unit)
	}

	var fc forecastResponse
	if err := json.NewDecoder(fcResp.Body).Decode(&fc); err != nil {
		return fallbackWeather(city, unit)
	}

	temp := int(math.Round(fc.Current.Temperature2m))
	high := temp
	low := temp
	if len(fc.Daily.Temperature2mMax) > 0 {
		high = int(math.Round(fc.Daily.Temperature2mMax[0]))
	}
	if len(fc.Daily.Temperature2mMin) > 0 {
		low = int(math.Round(fc.Daily.Temperature2mMin[0]))
	}

	displayCity := strings.TrimSpace(loc.Name)
	if displayCity == "" {
		displayCity = city
	}
	return WeatherSnapshot{
		City:        displayCity,
		Temperature: temp,
		High:        high,
		Low:         low,
		Unit:        unit,
		Condition:   weatherConditionFromCode(fc.Current.WeatherCode),
		WeatherCode: fc.Current.WeatherCode,
		Source:      "open-meteo",
	}
}
