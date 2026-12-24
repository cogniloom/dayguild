package integrations

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var ErrUncertain = errors.New("Todoist create outcome uncertain; reconcile before retry")

type TodoistClient struct {
	Token, BaseURL string
	HTTPClient     *http.Client
}
type TodoistExport struct {
	Content     string `json:"content"`
	Description string `json:"description,omitempty"`
	ProjectID   string `json:"project_id,omitempty"`
}
type TodoistTask struct {
	ID          string `json:"id"`
	Content     string `json:"content"`
	ProjectID   string `json:"project_id"`
	IsCompleted bool   `json:"is_completed"`
}

func (c TodoistClient) Export(ctx context.Context, requestID string, input TodoistExport) (TodoistTask, error) {
	if strings.TrimSpace(input.Content) == "" || strings.TrimSpace(requestID) == "" {
		return TodoistTask{}, errors.New("content and durable request ID required")
	}
	body, err := json.Marshal(input)
	if err != nil {
		return TodoistTask{}, err
	}
	return c.request(ctx, http.MethodPost, "/tasks", requestID, body)
}
func (c TodoistClient) GetTask(ctx context.Context, id string) (TodoistTask, error) {
	if id == "" {
		return TodoistTask{}, errors.New("task ID required")
	}
	return c.request(ctx, http.MethodGet, "/tasks/"+url.PathEscape(id), "", nil)
}
func (c TodoistClient) request(ctx context.Context, method, path, requestID string, body []byte) (TodoistTask, error) {
	var task TodoistTask
	base := c.BaseURL
	if base == "" {
		base = "https://api.todoist.com/api/v1"
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1"))) {
		return task, errors.New("invalid Todoist endpoint")
	}
	if c.Token == "" {
		return task, errors.New("Todoist credential required")
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+path, bytes.NewReader(body))
	if err != nil {
		return task, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	if requestID != "" {
		req.Header.Set("X-Request-Id", requestID)
	}
	client := http.Client{Timeout: 20 * time.Second}
	if c.HTTPClient != nil {
		client = *c.HTTPClient
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		if method == http.MethodPost {
			return task, ErrUncertain
		}
		return task, errors.New("Todoist request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if method == http.MethodPost && resp.StatusCode >= 500 {
			return task, ErrUncertain
		}
		return task, fmt.Errorf("Todoist HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
	if err != nil || len(data) > 1<<20 || json.Unmarshal(data, &task) != nil || task.ID == "" {
		if method == http.MethodPost {
			return TodoistTask{}, ErrUncertain
		}
		return TodoistTask{}, errors.New("invalid Todoist response")
	}
	return task, nil
}
