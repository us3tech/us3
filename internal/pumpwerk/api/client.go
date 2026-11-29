package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/us3tech/us3/internal/pumpwerk/daemon"
	"github.com/us3tech/us3/internal/pumpwerk/state"
	"github.com/us3tech/us3/internal/shared/i18n"
)

// JobWithProgress is the response from GET /api/jobs/{id}.
type JobWithProgress struct {
	state.Job
	SegmentsDone int `json:"segments_done"`
	PAR2Done     int `json:"par2_done"`
}

// Client talks to the service. The command line uses it so that only one
// process opens NNTP connections.
type Client struct {
	baseURL string
	token   string
	hc      *http.Client
}

func NewClient(baseURL, token string) *Client {
	return &Client{
		baseURL: strings.TrimSuffix(baseURL, "/"),
		token:   token,
		hc:      &http.Client{Timeout: 30 * time.Second},
	}
}

func (c *Client) call(method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.baseURL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", i18n.Tf(
			"no service reachable at %s — is `pmpwrk serve` running?", c.baseURL), err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		if json.Unmarshal(b, &e) == nil && e.Error != "" {
			return errors.New(i18n.Tf("%s (%d)", e.Error, resp.StatusCode))
		}
		return errors.New(i18n.Tf("%s answered with %d", path, resp.StatusCode))
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Enqueue submits a job. The path is made absolute because the service
// resolves it, and it may run from a different working directory.
func (c *Client) Enqueue(source string) (*state.Job, error) {
	abs, err := filepath.Abs(source)
	if err != nil {
		return nil, err
	}
	var a state.Job
	err = c.call("POST", "/api/jobs", map[string]string{"source": abs}, &a)
	return &a, err
}

func (c *Client) Job(id string) (*JobWithProgress, error) {
	var a JobWithProgress
	err := c.call("GET", "/api/jobs/"+id, nil, &a)
	return &a, err
}

func (c *Client) All() ([]state.Job, error) {
	var all []state.Job
	err := c.call("GET", "/api/jobs", nil, &all)
	return all, err
}

func (c *Client) Status() (*daemon.Status, error) {
	var s daemon.Status
	err := c.call("GET", "/api/status", nil, &s)
	return &s, err
}

func (c *Client) Cancel(id string) error {
	return c.call("DELETE", "/api/jobs/"+id, nil, nil)
}

// Retry puts a job that has ended back into the queue; only what's missing in
// the bitmap goes out again.
func (c *Client) Retry(id string) (*state.Job, error) {
	var a state.Job
	err := c.call("POST", "/api/jobs/"+id+"/retry", nil, &a)
	return &a, err
}

func (c *Client) Pause() error  { return c.call("POST", "/api/pause", nil, nil) }
func (c *Client) Resume() error { return c.call("POST", "/api/resume", nil, nil) }
