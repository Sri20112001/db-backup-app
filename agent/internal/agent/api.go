package agent

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"strings"
	"time"
)

// apiError is a rejection from the server, as opposed to a transport failure.
type apiError struct {
	code int
	msg  string
}

func (e *apiError) Error() string { return fmt.Sprintf("server %d: %s", e.code, e.msg) }

type Client struct {
	server  string
	agentID string
	token   string
	http    *http.Client
}

func NewClient(server, token string) *Client {
	return NewClientWithTLS(server, token, false)
}

// NewClientWithTLS optionally skips certificate verification (self-signed
// or lab CAs only — never in production).
func NewClientWithTLS(server, token string, skipVerify bool) *Client {
	transport := http.DefaultTransport
	if skipVerify {
		transport = &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // explicit lab opt-in
		}
	}
	return &Client{
		server: server,
		token:  token,
		http:   &http.Client{Timeout: 60 * time.Second, Transport: transport},
	}
}

// SetAgentID attaches the agent identity sent as X-Agent-ID on every
// authenticated request (required by the server alongside the token).
func (c *Client) SetAgentID(id string) {
	c.agentID = id
}

func (c *Client) do(method, path string, body interface{}, authed bool) ([]byte, int, error) {
	var rdr io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		rdr = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, c.server+path, rdr)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if authed {
		req.Header.Set("Authorization", "Bearer "+c.token)
		if c.agentID != "" {
			req.Header.Set("X-Agent-ID", c.agentID)
		}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode >= 400 {
		var apiErr struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &apiErr) == nil && apiErr.Error != "" {
			return nil, resp.StatusCode, &apiError{resp.StatusCode, apiErr.Error}
		}
		return nil, resp.StatusCode, &apiError{resp.StatusCode, string(data)}
	}
	return data, resp.StatusCode, nil
}

// Enroll exchanges a one-time enrollment token for a permanent credential.
// Errors are sanitized: the token value is never included.
func (c *Client) Enroll(req EnrollRequest) (*enrollResponse, error) {
	data, _, err := c.do("POST", "/agents/enroll", req, false)
	if err != nil {
		return nil, sanitizeClientError(err)
	}
	var out enrollResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	if out.AgentID == "" || out.AgentToken == "" {
		return nil, fmt.Errorf("enrollment response incomplete")
	}
	return &out, nil
}

// sanitizeClientError strips any credential material from request errors.
// Server error bodies never contain the token, but transport errors echo
// URLs — keep only the status/message, never the payload.
func sanitizeClientError(err error) error {
	msg := err.Error()
	if i := strings.Index(msg, "\n"); i >= 0 {
		msg = msg[:i]
	}
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return errors.New(msg)
}

// Heartbeat posts the explicit liveness signal, including the running
// binary version so the dashboard never shows a stale one. The server
// derives ONLINE/OFFLINE from recency; a 401 here means revoked/invalid
// credential. activeRunID (may be empty) names the backup in progress so the
// server knows a silent run is still being worked on.
func (c *Client) Heartbeat(activeRunID string) error {
	body := map[string]string{"agent_version": Version}
	if activeRunID != "" {
		body["active_run_id"] = activeRunID
	}
	_, _, err := c.do("POST", "/agent/heartbeat", body, true)
	return err
}

// Register performs the one-time self-registration with the registration key.
func (c *Client) Register(regKey, hostname, version string) (*registerResponse, error) {
	data, _, err := c.do("POST", "/agents/register", map[string]string{
		"registration_key": regKey,
		"hostname":         hostname,
		"os":               runtime.GOOS,
		"version":          version,
		"ip_address":       outboundIP(),
	}, false)
	if err != nil {
		return nil, err
	}
	var out registerResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// outboundIP returns the preferred outbound IP without sending traffic.
func outboundIP() string {
	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err != nil {
		return ""
	}
	defer conn.Close()
	if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok {
		return addr.IP.String()
	}
	return ""
}
