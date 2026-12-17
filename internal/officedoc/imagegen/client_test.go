package imagegen

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func pngBytes(t testing.TB, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		img.Set(x, 0, color.RGBA{R: 200, A: 255})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func jpegBytes(t testing.TB, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func b64Answer(data []byte, revised string) string {
	out, _ := json.Marshal(map[string]any{"data": []map[string]any{{"b64_json": base64.StdEncoding.EncodeToString(data), "revised_prompt": revised}}})
	return string(out)
}

// fake serves the images API of one test and counts the requests that reached it.
type fake struct {
	srv  *httptest.Server
	hits atomic.Int32
}

func newFake(t *testing.T, h http.HandlerFunc) *fake {
	t.Helper()
	f := &fake{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		h(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fake) client(model string) *Client {
	return &Client{
		Endpoint: func() (string, string) { return f.srv.URL + "/v1/", "sk-test" },
		Model:    func() string { return model },
	}
}

func TestGenerateReadsAnInlineBase64Picture(t *testing.T) {
	var got struct {
		Model, Prompt, Size string
		N                   int
	}
	var rawBody map[string]any
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/images/generations" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer sk-test" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		_ = json.NewDecoder(r.Body).Decode(&rawBody)
		b, _ := json.Marshal(rawBody)
		_ = json.Unmarshal(b, &got)
		_, _ = w.Write([]byte(b64Answer(pngBytes(t, 16, 9), "a rewritten prompt")))
	})
	pic, err := f.client("dall-e-3").Generate(context.Background(), "a quiet harbour", "1792x1024")
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "dall-e-3" || got.Prompt != "a quiet harbour" || got.Size != "1792x1024" || got.N != 1 {
		t.Errorf("request body = %+v", got)
	}
	if _, has := rawBody["response_format"]; has {
		t.Error("response_format must not be sent: gpt-image models refuse it")
	}
	if pic.Ext != "png" || pic.Width != 16 || pic.Height != 9 || pic.RevisedPrompt != "a rewritten prompt" {
		t.Errorf("picture = %+v", pic)
	}
}

func TestGenerateDownloadsALinkWithoutSendingTheKey(t *testing.T) {
	var linkAuth atomic.Value
	var f *fake
	f = newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/files/a.jpg" {
			linkAuth.Store(r.Header.Get("Authorization"))
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(jpegBytes(t, 20, 10))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"url":"` + f.srv.URL + `/files/a.jpg"}]}`))
	})
	pic, err := f.client("m").Generate(context.Background(), "x", "")
	if err != nil {
		t.Fatal(err)
	}
	if pic.Ext != "jpg" || pic.Width != 20 || pic.Height != 10 {
		t.Errorf("picture = %+v", pic)
	}
	if v, _ := linkAuth.Load().(string); v != "" {
		t.Errorf("the key went to the download host: %q", v)
	}
	if f.hits.Load() != 2 {
		t.Errorf("hits = %d, want 2 (generation, download)", f.hits.Load())
	}
}

func TestGenerateSendsNoSizeWhenNoneIsAsked(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if _, has := body["size"]; has {
			t.Errorf("size sent although none was asked: %v", body)
		}
		_, _ = w.Write([]byte(b64Answer(pngBytes(t, 4, 4), "")))
	})
	if _, err := f.client("m").Generate(context.Background(), "x", ""); err != nil {
		t.Fatal(err)
	}
}

func TestGenerateErrorsGoBackAsTheyCameAndAreNotRetried(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"refused size", 400, `{"error":{"message":"Invalid size '5x5'. Supported sizes are 1024x1024.","type":"invalid_request_error","code":"invalid_size"}}`, "Invalid size '5x5'"},
		{"no balance", 429, `{"error":{"message":"You exceeded your current quota","code":"insufficient_quota"}}`, "insufficient_quota"},
		{"bad key", 401, `{"error":{"message":"Incorrect API key provided"}}`, "Incorrect API key"},
		{"content policy", 400, `{"error":{"message":"Your request was rejected by the safety system.","code":"content_policy_violation"}}`, "safety system"},
		{"server down", 502, `<html>Bad Gateway</html>`, "Bad Gateway"},
		{"nothing said", 500, ``, "no explanation"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			})
			_, err := f.client("m").Generate(context.Background(), "x", "")
			var api *APIError
			if !errors.As(err, &api) || api.Status != c.status || !strings.Contains(api.Message, c.want) {
				t.Fatalf("err = %v, want HTTP %d mentioning %q", err, c.status, c.want)
			}
			if f.hits.Load() != 1 {
				t.Errorf("hits = %d: a refused request must not be sent again", f.hits.Load())
			}
		})
	}
}

func TestGenerateStopsWhenTheTimeLimitOrTheCallerSays(t *testing.T) {
	slow := func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // the server only notices a dropped connection once the body is read
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}
	t.Run("time limit", func(t *testing.T) {
		f := newFake(t, slow)
		ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := f.client("m").Generate(ctx, "x", "")
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want a deadline error", err)
		}
		if time.Since(start) > 3*time.Second {
			t.Error("the call outlived its time limit")
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		f := newFake(t, slow)
		ctx, cancel := context.WithCancel(context.Background())
		go func() { time.Sleep(50 * time.Millisecond); cancel() }()
		if _, err := f.client("m").Generate(ctx, "x", ""); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want a cancel error", err)
		}
	})
	t.Run("a download that hangs", func(t *testing.T) {
		var f *fake
		f = newFake(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/slow.png" {
				slow(w, r)
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"url":"` + f.srv.URL + `/slow.png"}]}`))
		})
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		defer cancel()
		if _, err := f.client("m").Generate(ctx, "x", ""); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want a deadline error", err)
		}
	})
}

func TestGenerateRefusesWhatCannotGoOnASlide(t *testing.T) {
	gif := append([]byte("GIF89a"), make([]byte, 40)...)
	webp := append([]byte("RIFF\x24\x00\x00\x00WEBPVP8 "), make([]byte, 40)...)
	brokenPNG := append([]byte("\x89PNG\r\n\x1a\n"), []byte("not really a picture")...)
	big := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 3000)...)

	inline := func(data []byte) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(b64Answer(data, ""))) }
	}
	cases := []struct {
		name    string
		handler func(http.ResponseWriter, *http.Request)
		max     int64
		want    string
	}{
		{"gif", inline(gif), 0, "PNG and JPEG"},
		{"webp", inline(webp), 0, "PNG and JPEG"},
		{"broken png", inline(brokenPNG), 0, "does not decode"},
		{"too big inline", inline(big), 2000, "larger than"},
		{"no data", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"data":[]}`)) }, 0, "no picture"},
		{"neither field", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"data":[{}]}`)) }, 0, "neither b64_json nor url"},
		{"not json", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`hello`)) }, 0, "JSON"},
		{"not base64", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"data":[{"b64_json":"***"}]}`)) }, 0, "base64"},
		{"file link", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":[{"url":"file:///etc/passwd"}]}`))
		}, 0, "not an http(s) address"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t, c.handler)
			cl := f.client("m")
			cl.MaxBytes = c.max
			if _, err := cl.Generate(context.Background(), "x", ""); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want it to mention %q", err, c.want)
			}
		})
	}

	t.Run("too big download", func(t *testing.T) {
		var f *fake
		f = newFake(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/big.png" {
				_, _ = w.Write(big)
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"url":"` + f.srv.URL + `/big.png"}]}`))
		})
		cl := f.client("m")
		cl.MaxBytes = 2000
		if _, err := cl.Generate(context.Background(), "x", ""); err == nil || !strings.Contains(err.Error(), "larger than") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("the link serves an error", func(t *testing.T) {
		var f *fake
		f = newFake(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/gone.png" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"url":"` + f.srv.URL + `/gone.png"}]}`))
		})
		var api *APIError
		if _, err := f.client("m").Generate(context.Background(), "x", ""); !errors.As(err, &api) || api.Status != 404 {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestGenerateWithoutAnEndpointSendsNothing(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {})
	for name, c := range map[string]*Client{
		"no key":   {Endpoint: func() (string, string) { return f.srv.URL, "" }, Model: func() string { return "m" }},
		"no base":  {Endpoint: func() (string, string) { return "", "k" }, Model: func() string { return "m" }},
		"no model": {Endpoint: func() (string, string) { return f.srv.URL, "k" }, Model: func() string { return " " }},
		"nothing":  {},
	} {
		if _, err := c.Generate(context.Background(), "x", ""); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if f.hits.Load() != 0 {
		t.Errorf("%d requests were sent", f.hits.Load())
	}
	if (&Client{Endpoint: func() (string, string) { return "http://x", "k" }}).Available() != true {
		t.Error("a base and a key make the endpoint available")
	}
}

func TestProviderIsTheHostOfTheEndpoint(t *testing.T) {
	c := &Client{Endpoint: func() (string, string) { return "https://relay.example.com:8443/v1/", "k" }}
	if got := c.Provider(); got != "relay.example.com:8443" {
		t.Errorf("Provider = %q", got)
	}
}
