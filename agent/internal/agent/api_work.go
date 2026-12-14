package agent

import (
	"encoding/json"
	"fmt"
)

var errClaimed = fmt.Errorf("already claimed")

func (c *Client) PendingRuns() ([]Run, error) {
	data, _, err := c.do("GET", "/agent/runs", nil, true)
	if err != nil {
		return nil, err
	}
	var out []Run
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []Run{}
	}
	return out, nil
}

func (c *Client) ClaimRun(id string) (*ClaimRunResponse, error) {
	data, code, err := c.do("POST", "/agent/runs/"+id+"/claim", nil, true)
	if err != nil {
		if code == 409 {
			return nil, errClaimed
		}
		return nil, err
	}
	var out ClaimRunResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateRunStatus(runID string, u RunStatusUpdate) (bool, error) {
	data, _, err := c.do("PUT", "/backup-runs/"+runID+"/status", u, true)
	if err != nil {
		return false, err
	}
	var out struct {
		CancelRequested bool `json:"cancel_requested"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return false, nil // old server: no flag, assume keep going
	}
	return out.CancelRequested, nil
}

func (c *Client) RegisterArtifact(runID, name string, size int64, checksum, storagePath string) (*ArtifactResponse, error) {
	data, _, err := c.do("POST", "/backup-runs/"+runID+"/artifacts", map[string]interface{}{
		"name":         name,
		"size":         size,
		"checksum":     checksum,
		"storage_path": storagePath,
	}, true)
	if err != nil {
		return nil, err
	}
	var out ArtifactResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) PendingRestores() ([]Restore, error) {
	data, _, err := c.do("GET", "/agent/restores", nil, true)
	if err != nil {
		return nil, err
	}
	var out []Restore
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []Restore{}
	}
	return out, nil
}

func (c *Client) ClaimRestore(id string) (*Restore, error) {
	data, code, err := c.do("POST", "/agent/restores/"+id+"/claim", nil, true)
	if err != nil {
		if code == 409 {
			return nil, errClaimed
		}
		return nil, err
	}
	var out Restore
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) UpdateRestoreStatus(id, status, errMsg string) error {
	_, _, err := c.do("PUT", "/restores/"+id+"/status", map[string]string{
		"status":        status,
		"error_message": errMsg,
	}, true)
	return err
}
