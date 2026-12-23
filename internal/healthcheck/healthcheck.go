package healthcheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/flohoss/gocron/config"
)

var httpClient = &http.Client{Timeout: 10 * time.Second}

func SendStart(hc config.HealthCheck) {
	if err := sendHttpRequest(hc, hc.Start); err != nil {
		slog.Error("Failed to send healthcheck start event", "err", err.Error())
	}
}

func SendEnd(hc config.HealthCheck) {
	if err := sendHttpRequest(hc, hc.End); err != nil {
		slog.Error("Failed to send healthcheck end event", "err", err.Error())
	}
}

func SendFailure(hc config.HealthCheck) {
	if err := sendHttpRequest(hc, hc.Failure); err != nil {
		slog.Error("Failed to send healthcheck failure event", "err", err.Error())
	}
}

func sendHttpRequest(hc config.HealthCheck, u config.Url) error {
	if u.Url == "" {
		return nil
	}
	parsedUrl, err := url.Parse(u.Url)
	if err != nil {
		return err
	}
	query := parsedUrl.Query()
	for key, value := range u.Params {
		var strVal string
		switch v := value.(type) {
		case string:
			strVal = v
		case bool:
			if v {
				strVal = "true"
			} else {
				strVal = "false"
			}
		case int:
			strVal = strconv.Itoa(v)
		case float64:
			strVal = strconv.FormatFloat(v, 'f', -1, 64)
		default:
			strVal = fmt.Sprintf("%v", v)
		}
		query.Set(key, strVal)
	}
	parsedUrl.RawQuery = query.Encode()

	var bodyReader io.Reader
	if u.Body != "" {
		var jsonData any
		if err := json.Unmarshal([]byte(u.Body), &jsonData); err != nil {
			return fmt.Errorf("invalid JSON body: %w", err)
		}
		jsonBytes, err := json.Marshal(jsonData)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(jsonBytes)
	}

	req, err := http.NewRequest(hc.Type, parsedUrl.String(), bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", hc.Authorization)

	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("unexpected status code: %d, msg: %s", resp.StatusCode, string(body))
	}

	return nil
}
