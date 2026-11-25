package declaredtool

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	defaultHTTPTimeout = 30 * time.Second
	defaultHTTPMaxBody = 64 << 10
	// maxDeclaredTimeout caps what a declaration may ask for. A tool that waits ten minutes is a turn
	// that appears hung, and the person cannot tell it from a crash.
	maxDeclaredTimeout = 5 * time.Minute
)

// runHTTP calls the declared endpoint.
//
// Three properties matter and are enforced here rather than trusted:
//
//   - the destination is the declared URL. The model supplies arguments, never the URL: a tool whose
//     address the model chooses is a general-purpose request tool wearing a name, and it would be able
//     to reach anything this process can.
//   - the response is capped. One call returning a megabyte would fill the context window and the model
//     would spend the rest of the turn reading it.
//   - the call is bounded by the declared timeout and by the context. A tool that hangs must fail like
//     anything else, not hold the turn.
func runHTTP(ctx context.Context, d DeclaredTool, argumentsInJSON string) (string, error) {
	if d.HTTP == nil {
		return "", fmt.Errorf("tool %q has no http block", d.Name)
	}
	cfg := d.HTTP
	timeout := defaultHTTPTimeout
	if cfg.TimeoutSeconds > 0 {
		timeout = time.Duration(cfg.TimeoutSeconds) * time.Second
	}
	if timeout > maxDeclaredTimeout {
		timeout = maxDeclaredTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	method := strings.ToUpper(strings.TrimSpace(cfg.Method))
	if method == "" {
		method = http.MethodPost
	}

	target := cfg.URL
	var body io.Reader
	if method == http.MethodGet {
		// GET sends the arguments as a query string: a GET with a JSON body is not something proxies or
		// servers agree on.
		q, err := argumentsAsQuery(argumentsInJSON)
		if err != nil {
			return "", fmt.Errorf("tool %q: %w", d.Name, err)
		}
		if q != "" {
			if strings.Contains(target, "?") {
				target += "&" + q
			} else {
				target += "?" + q
			}
		}
	} else {
		payload := strings.TrimSpace(argumentsInJSON)
		if payload == "" {
			payload = "{}"
		}
		body = bytes.NewReader([]byte(payload))
	}

	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return "", fmt.Errorf("tool %q: %w", d.Name, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	for key, value := range cfg.Headers {
		req.Header.Set(key, expandEnv(value))
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("tool %q: %w", d.Name, err)
	}
	defer resp.Body.Close()

	maxBody := int64(defaultHTTPMaxBody)
	if cfg.MaxResponseBytes > 0 {
		maxBody = int64(cfg.MaxResponseBytes)
	}
	// Read one byte past the cap so a truncated body is reported as truncated rather than silently
	// ending mid-JSON.
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return "", fmt.Errorf("tool %q: reading response: %w", d.Name, err)
	}
	truncated := int64(len(raw)) > maxBody
	if truncated {
		raw = raw[:maxBody]
	}

	// A non-2xx is a failed tool call, and the model needs the status to reason about it: 401 means the
	// credential is wrong, 404 means the path is wrong, and those call for different next steps.
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := strings.TrimSpace(string(raw))
		if len(snippet) > 400 {
			snippet = snippet[:400] + "…"
		}
		return "", fmt.Errorf("tool %q: HTTP %d: %s", d.Name, resp.StatusCode, snippet)
	}

	out := string(raw)
	if path := strings.TrimSpace(cfg.ResultPath); path != "" {
		extracted, err := extractJSONPath(raw, path)
		if err != nil {
			return "", fmt.Errorf("tool %q: result_path %q: %w", d.Name, path, err)
		}
		out = extracted
	}
	if truncated {
		out += "\n… (response truncated to " + strconv.Itoa(int(maxBody)) + " bytes)"
	}
	return out, nil
}

// argumentsAsQuery renders the arguments as a query string. Nested values are sent as JSON text, which
// is what every server that accepts a query parameter will read back correctly.
func argumentsAsQuery(argumentsInJSON string) (string, error) {
	trimmed := strings.TrimSpace(argumentsInJSON)
	if trimmed == "" || trimmed == "{}" {
		return "", nil
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(trimmed), &args); err != nil {
		return "", fmt.Errorf("arguments are not a JSON object: %w", err)
	}
	values := url.Values{}
	for key, v := range args {
		switch typed := v.(type) {
		case string:
			values.Set(key, typed)
		case float64:
			values.Set(key, strconv.FormatFloat(typed, 'f', -1, 64))
		case bool:
			values.Set(key, strconv.FormatBool(typed))
		case nil:
			// A null argument is omitted rather than sent as "null", which most servers read as the
			// literal string.
		default:
			encoded, err := json.Marshal(typed)
			if err != nil {
				return "", err
			}
			values.Set(key, string(encoded))
		}
	}
	return values.Encode(), nil
}

// extractJSONPath walks a dotted path through a JSON object and returns the selected value as text. A
// string is returned as itself, anything else as compact JSON, because handing the model a quoted string
// when the value is one is noise it has to unquote.
func extractJSONPath(raw []byte, path string) (string, error) {
	var current any
	if err := json.Unmarshal(raw, &current); err != nil {
		return "", fmt.Errorf("response is not JSON: %w", err)
	}
	for _, segment := range strings.Split(path, ".") {
		segment = strings.TrimSpace(segment)
		if segment == "" {
			continue
		}
		obj, ok := current.(map[string]any)
		if !ok {
			return "", fmt.Errorf("%q is not an object at %q", segment, path)
		}
		next, ok := obj[segment]
		if !ok {
			return "", fmt.Errorf("no key %q", segment)
		}
		current = next
	}
	if str, ok := current.(string); ok {
		return str, nil
	}
	encoded, err := json.Marshal(current)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// expandEnv replaces ${NAME} with the environment value. A declaration is a file people copy, so a
// literal secret in it is a secret in two places; this is how the declaration says "read it from here".
func expandEnv(s string) string {
	if !strings.Contains(s, "${") {
		return s
	}
	return os.Expand(s, func(name string) string { return os.Getenv(name) })
}
