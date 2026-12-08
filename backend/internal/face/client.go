package face

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// Client calls the internal face service (face-service/, Python + OpenCV).
type Client struct {
	URL  string
	Key  string
	HTTP *http.Client
}

func NewClient(url, key string) *Client {
	if url == "" {
		return nil
	}
	return &Client{URL: url, Key: key, HTTP: &http.Client{Timeout: 20 * time.Second}}
}

var ErrDisabled = errors.New("face recognition is not configured (FACE_SERVICE_URL)")

type analyzeResp struct {
	Model  string  `json:"model"`
	Frames []Frame `json:"frames"`
}

// Analyze sends base64 JPEG frames; purpose is "enroll" or "punch".
func (c *Client) Analyze(ctx context.Context, purpose string, images []string) (string, []Frame, error) {
	if c == nil {
		return "", nil, ErrDisabled
	}
	body, _ := json.Marshal(map[string]any{"purpose": purpose, "images": images})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/v1/analyze", bytes.NewReader(body))
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Face-Key", c.Key)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("face service: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("face service: HTTP %d", res.StatusCode)
	}
	var out analyzeResp
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return "", nil, fmt.Errorf("face service: %w", err)
	}
	return out.Model, out.Frames, nil
}
