// Package imagegen asks an OpenAI-compatible images API (POST {base}/images/generations) for one picture and keeps the
// result in the workspace with a note of where it came from. It never retries: every request can be billed, so a
// refusal, an empty balance or a time-out goes back to the caller as it came.
package imagegen

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // registers the decoder DecodeConfig uses
	_ "image/png"  // registers the decoder DecodeConfig uses
	"io"
	"net/http"
	"net/url"
	"strings"
)

// DefaultMaxBytes bounds one picture, whether it arrives inline or is downloaded.
const DefaultMaxBytes = 20 << 20

// Client reaches the images API of an endpoint. The endpoint and model are read on every call, so changing the model
// settings needs no restart.
type Client struct {
	Endpoint func() (baseURL, apiKey string)
	Model    func() string
	// HTTP carries the requests; nil uses a client without a time-out of its own (the context bounds every call).
	HTTP *http.Client
	// MaxBytes bounds one picture; zero means DefaultMaxBytes.
	MaxBytes int64
}

// Picture is a finished image: PNG or JPEG bytes that decode.
type Picture struct {
	Data          []byte
	Ext           string // "png" or "jpg"
	Width, Height int
	// RevisedPrompt is the prompt as the model actually used it, when the endpoint says so (dall-e-3 rewrites prompts).
	RevisedPrompt string
}

// APIError is a refusal by the endpoint, with its own words.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("the image endpoint answered HTTP %d: %s", e.Status, e.Message)
}

// Available reports whether an endpoint and a key are configured.
func (c *Client) Available() bool {
	base, key := c.endpoint()
	return base != "" && key != ""
}

// ModelName is the model a request would ask for.
func (c *Client) ModelName() string {
	if c.Model == nil {
		return ""
	}
	return strings.TrimSpace(c.Model())
}

// Provider names the endpoint by its host, which is what a person approving a paid call recognises.
func (c *Client) Provider() string {
	base, _ := c.endpoint()
	if u, err := url.Parse(base); err == nil && u.Host != "" {
		return u.Host
	}
	return base
}

func (c *Client) endpoint() (string, string) {
	if c.Endpoint == nil {
		return "", ""
	}
	base, key := c.Endpoint()
	return strings.TrimRight(strings.TrimSpace(base), "/"), strings.TrimSpace(key)
}

func (c *Client) limit() int64 {
	if c.MaxBytes > 0 {
		return c.MaxBytes
	}
	return DefaultMaxBytes
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{}
}

type generationRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
	N      int    `json:"n"`
	Size   string `json:"size,omitempty"`
}

type generationResponse struct {
	Data []struct {
		B64           string `json:"b64_json"`
		URL           string `json:"url"`
		RevisedPrompt string `json:"revised_prompt"`
	} `json:"data"`
}

// Generate asks for one picture. size is WIDTHxHEIGHT or "auto"; empty leaves it to the endpoint. The request has no
// response_format: models differ on whether they accept it, and both answers (inline base64, or a URL) are understood.
func (c *Client) Generate(ctx context.Context, prompt, size string) (*Picture, error) {
	base, key := c.endpoint()
	if base == "" || key == "" {
		return nil, errors.New("no image endpoint is configured: the model endpoint or its key is empty")
	}
	model := c.ModelName()
	if model == "" {
		return nil, errors.New("no image model is configured (AGENTGO_IMAGE_MODEL)")
	}
	body, err := json.Marshal(generationRequest{Model: model, Prompt: prompt, N: 1, Size: size})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/images/generations", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := c.http().Do(req)
	if err != nil {
		return nil, fmt.Errorf("image request failed: %w", err)
	}
	defer resp.Body.Close()
	// Inline base64 is a third larger than the picture; the rest is room for the envelope.
	raw, err := io.ReadAll(io.LimitReader(resp.Body, c.limit()*2+(64<<10)))
	if err != nil {
		return nil, fmt.Errorf("reading the image response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, &APIError{Status: resp.StatusCode, Message: errorMessage(raw)}
	}
	var out generationResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("the image endpoint did not answer with JSON: %w", err)
	}
	if len(out.Data) == 0 {
		return nil, errors.New("the image endpoint returned no picture")
	}
	item := out.Data[0]
	var data []byte
	switch {
	case item.B64 != "":
		if data, err = base64.StdEncoding.DecodeString(item.B64); err != nil {
			return nil, fmt.Errorf("the inline picture is not base64: %w", err)
		}
	case item.URL != "":
		if data, err = c.download(ctx, item.URL); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("the image endpoint's answer has neither b64_json nor url")
	}
	pic, err := inspect(data, c.limit())
	if err != nil {
		return nil, err
	}
	pic.RevisedPrompt = strings.TrimSpace(item.RevisedPrompt)
	return pic, nil
}

// download fetches a picture the endpoint returned as a link. The link points at a storage host that is not the
// endpoint, so the key is not sent along.
func (c *Client) download(ctx context.Context, link string) ([]byte, error) {
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("the picture link %q is not an http(s) address", clip(link, 80))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return nil, fmt.Errorf("downloading the picture failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &APIError{Status: resp.StatusCode, Message: "the picture link did not serve the picture"}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, c.limit()+1))
	if err != nil {
		return nil, fmt.Errorf("downloading the picture failed: %w", err)
	}
	return data, nil
}

// inspect accepts PNG and JPEG that decode and are not larger than max; those are the types a deck can hold.
func inspect(data []byte, maxBytes int64) (*Picture, error) {
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("the picture is larger than %d MB", maxBytes>>20)
	}
	var ext string
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		ext = "png"
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		ext = "jpg"
	default:
		return nil, fmt.Errorf("the picture is %s; only PNG and JPEG can be put on a slide", http.DetectContentType(data))
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, errors.New("the picture does not decode")
	}
	return &Picture{Data: data, Ext: ext, Width: cfg.Width, Height: cfg.Height}, nil
}

// errorMessage is the endpoint's own explanation: {"error":{"message":...}} where it follows the convention, else the
// start of whatever it sent.
func errorMessage(raw []byte) string {
	var env struct {
		Error struct {
			Message string `json:"message"`
			Code    any    `json:"code"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &env) == nil && env.Error.Message != "" {
		msg := env.Error.Message
		if env.Error.Code != nil {
			msg += fmt.Sprintf(" (code %v)", env.Error.Code)
		}
		return clip(msg, 600)
	}
	if s := strings.TrimSpace(string(raw)); s != "" {
		return clip(s, 300)
	}
	return "no explanation"
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
