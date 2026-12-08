package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"kpo-3/internal/httpx"
)

type Client struct {
	Base string
	Name string
	HTTP *http.Client
}
type Error struct {
	Status        int
	Code, Message string
}

func (e *Error) Error() string { return e.Message }

func New(base, name string) Client {
	return Client{strings.TrimRight(base, "/"), name, &http.Client{Timeout: 10 * time.Second}}
}

func (c Client) Do(ctx context.Context, method, path, contentType string, body io.Reader, dst any) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		status, code := 502, "service_unavailable"
		var timeout interface{ Timeout() bool }
		if errors.As(err, &timeout) && timeout.Timeout() {
			status, code = 504, "service_timeout"
		}
		return nil, &Error{status, code, fmt.Sprintf("Сервис %s недоступен или не ответил вовремя", c.Name)}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, (12<<20)+1))
	if err != nil || len(data) > 12<<20 {
		return nil, &Error{502, "invalid_service_response", "Не удалось прочитать ответ сервиса " + c.Name}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		status := 502
		if resp.StatusCode == 404 {
			status = 404
		}
		return nil, &Error{status, "service_error", fmt.Sprintf("Сервис %s вернул HTTP %d", c.Name, resp.StatusCode)}
	}
	if dst != nil {
		if err := json.Unmarshal(data, dst); err != nil {
			return nil, &Error{502, "invalid_service_response", "Некорректный ответ сервиса " + c.Name}
		}
	}
	return data, nil
}

func Describe(err error) *Error {
	var upstream *Error
	if errors.As(err, &upstream) {
		return upstream
	}
	return &Error{502, "service_error", "Ошибка межсервисного запроса"}
}

func Respond(w http.ResponseWriter, err error) {
	e := Describe(err)
	httpx.Error(w, e.Status, e.Code, e.Message)
}
