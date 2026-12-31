package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"luminavault/backend/internal/domain"
	"luminavault/backend/internal/service"
)

// ControlClient communicates with HalideArk control-plane /api/v1/agent/* routes.
type ControlClient struct {
	baseURL string
	token   string
	http    *http.Client
}

// NewControlClient builds a control-plane API client using a dedicated agent machine token.
func NewControlClient(serverURL, token string) *ControlClient {
	base := strings.TrimRight(strings.TrimSpace(serverURL), "/")
	if !strings.HasSuffix(base, "/api/v1") {
		base += "/api/v1"
	}
	return &ControlClient{
		baseURL: base,
		token:   strings.TrimSpace(token),
		http:    &http.Client{Timeout: 2 * time.Minute},
	}
}

func (c *ControlClient) doJSON(ctx context.Context, method, route string, in, out any) (int, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+route, body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return resp.StatusCode, nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("agent API %s %s failed (%d): %s", method, route, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, err
		}
	}
	return resp.StatusCode, nil
}

// Bootstrap fetches full storage endpoint configurations and policies for direct uploads.
func (c *ControlClient) Bootstrap(ctx context.Context) (*service.AgentBootstrapResponse, error) {
	var out service.AgentBootstrapResponse
	if _, err := c.doJSON(ctx, http.MethodGet, "/agent/bootstrap", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Heartbeat updates node liveness, capabilities, and counters.
func (c *ControlClient) Heartbeat(ctx context.Context, node domain.AgentNode) error {
	_, err := c.doJSON(ctx, http.MethodPost, "/agent/heartbeat", node, nil)
	return err
}

// Precheck queries existing BLAKE3 hashes and which endpoints already hold healthy replicas.
func (c *ControlClient) Precheck(ctx context.Context, hashes []string) (map[string]service.AgentPrecheckResult, error) {
	var out struct {
		Results []service.AgentPrecheckResult `json:"results"`
	}
	if _, err := c.doJSON(ctx, http.MethodPost, "/agent/precheck", map[string]any{"hashes": hashes}, &out); err != nil {
		return nil, err
	}
	res := make(map[string]service.AgentPrecheckResult, len(out.Results))
	for _, item := range out.Results {
		res[strings.ToLower(item.Blake3)] = item
	}
	return res, nil
}

// IngestCommit submits metadata, directly uploaded replica records, and compact precomputed derivatives.
func (c *ControlClient) IngestCommit(ctx context.Context, m service.AgentIngestManifest, thumbWebP, previewWebP, posterPNG []byte) (*domain.Asset, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	manifestBytes, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	if err := mw.WriteField("manifest", string(manifestBytes)); err != nil {
		return nil, err
	}
	if len(thumbWebP) > 0 {
		fw, err := mw.CreateFormFile("thumb_file", "thumb.webp")
		if err != nil {
			return nil, err
		}
		if _, err := fw.Write(thumbWebP); err != nil {
			return nil, err
		}
	}
	if len(previewWebP) > 0 {
		fw, err := mw.CreateFormFile("preview_file", "preview.webp")
		if err != nil {
			return nil, err
		}
		if _, err := fw.Write(previewWebP); err != nil {
			return nil, err
		}
	}
	if len(posterPNG) > 0 {
		fw, err := mw.CreateFormFile("poster_file", "poster.webp")
		if err != nil {
			return nil, err
		}
		if _, err := fw.Write(posterPNG); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/agent/ingest-commit", &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("ingest-commit failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var asset domain.Asset
	if err := json.Unmarshal(raw, &asset); err != nil {
		return nil, err
	}
	return &asset, nil
}

// ClaimTask fetches the next pending offloaded derivative compute task, or (nil, nil) if idle.
func (c *ControlClient) ClaimTask(ctx context.Context, agentName string) (*service.AgentTaskPayload, error) {
	var payload service.AgentTaskPayload
	status, err := c.doJSON(ctx, http.MethodPost, "/agent/tasks/claim", map[string]string{"agent_name": agentName}, &payload)
	if err != nil {
		return nil, err
	}
	if status == http.StatusNoContent {
		return nil, nil
	}
	return &payload, nil
}

// CompleteTask uploads computed derivatives and marks the claimed task complete or failed.
func (c *ControlClient) CompleteTask(ctx context.Context, taskID string, meta service.AgentTaskCompleteInput, thumbWebP, previewWebP, posterPNG []byte) error {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	if err := mw.WriteField("metadata", string(metaBytes)); err != nil {
		return err
	}
	if len(thumbWebP) > 0 {
		fw, err := mw.CreateFormFile("thumb_file", "thumb.webp")
		if err != nil {
			return err
		}
		if _, err := fw.Write(thumbWebP); err != nil {
			return err
		}
	}
	if len(previewWebP) > 0 {
		fw, err := mw.CreateFormFile("preview_file", "preview.webp")
		if err != nil {
			return err
		}
		if _, err := fw.Write(previewWebP); err != nil {
			return err
		}
	}
	if len(posterPNG) > 0 {
		fw, err := mw.CreateFormFile("poster_file", "poster.webp")
		if err != nil {
			return err
		}
		if _, err := fw.Write(posterPNG); err != nil {
			return err
		}
	}
	if err := mw.Close(); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/agent/tasks/"+taskID+"/complete", &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("complete task failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}
