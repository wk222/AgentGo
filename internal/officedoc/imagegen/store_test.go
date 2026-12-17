package imagegen

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestCacheKeyTellsRequestsApart(t *testing.T) {
	base := CacheKey("relay", "dall-e-3", "1792x1024", "a harbour")
	if base != CacheKey("relay", "dall-e-3", "1792x1024", "  a harbour \n") {
		t.Error("blanks around the prompt must not make a new request")
	}
	for name, other := range map[string]string{
		"provider": CacheKey("other", "dall-e-3", "1792x1024", "a harbour"),
		"model":    CacheKey("relay", "gpt-image-1", "1792x1024", "a harbour"),
		"size":     CacheKey("relay", "dall-e-3", "1024x1024", "a harbour"),
		"prompt":   CacheKey("relay", "dall-e-3", "1792x1024", "a harbor"),
		// "ab"+"c" must not collide with "a"+"bc"
		"boundary": CacheKey("relaydall-e-3", "", "1792x1024", "a harbour"),
	} {
		if other == base {
			t.Errorf("a different %s gives the same key", name)
		}
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"A quiet Harbour at dawn!": "a-quiet-harbour-at-dawn",
		"港口的清晨":                    "image",
		"  --  ":                   "image",
		"a very long prompt that keeps going on and on": "a-very-long-prompt-that-k",
	} {
		got := Slug(in)
		if len(got) > 25 {
			t.Errorf("Slug(%q) = %q is too long", in, got)
		}
		if in == "a very long prompt that keeps going on and on" {
			if !strings.HasPrefix(got, "a-very-long-prompt-that") {
				t.Errorf("Slug(%q) = %q", in, got)
			}
			continue
		}
		if got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSaveWritesThePictureAndItsNoteAndFindFindsThem(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "assets")}
	data := pngBytes(t, 8, 4)
	key := CacheKey("relay", "dall-e-3", "1792x1024", "A quiet harbour")
	pic, meta, err := s.Save(&Picture{Data: data, Ext: "png", Width: 8, Height: 4, RevisedPrompt: "rewritten"},
		Meta{Provider: "relay", Model: "dall-e-3", Size: "1792x1024", Prompt: "A quiet harbour", CacheKey: key})
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}-a-quiet-harbour\.png$`).MatchString(filepath.Base(pic)) {
		t.Errorf("picture name %q", filepath.Base(pic))
	}
	if got, _ := os.ReadFile(pic); string(got) != string(data) {
		t.Error("the picture on disk differs from the bytes saved")
	}
	noteFile := strings.TrimSuffix(pic, ".png") + ".json"
	raw, err := os.ReadFile(noteFile)
	if err != nil {
		t.Fatalf("no note beside the picture: %v", err)
	}
	var onDisk Meta
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatal(err)
	}
	if onDisk != meta {
		t.Errorf("note on disk %+v differs from the returned %+v", onDisk, meta)
	}
	if onDisk.Source != "generated" || onDisk.Provider != "relay" || onDisk.Model != "dall-e-3" || onDisk.Size != "1792x1024" ||
		onDisk.Prompt != "A quiet harbour" || onDisk.RevisedPrompt != "rewritten" || onDisk.Width != 8 || onDisk.Height != 4 ||
		onDisk.Bytes != len(data) || len(onDisk.SHA256) != 64 || onDisk.CreatedAt == "" || onDisk.File != filepath.Base(pic) ||
		!strings.HasPrefix(onDisk.SHA256, onDisk.File[:8]) {
		t.Errorf("note = %+v", onDisk)
	}

	m, path, ok := s.Find(key)
	if !ok || path != pic || m.File != filepath.Base(pic) {
		t.Fatalf("Find = %+v %q %v", m, path, ok)
	}
	if _, _, ok := s.Find(CacheKey("relay", "dall-e-3", "1024x1024", "A quiet harbour")); ok {
		t.Error("Find answered for a request that was never made")
	}
}

func TestFindIgnoresWhatIsNotAGeneratedPictureAnymore(t *testing.T) {
	dir := t.TempDir()
	s := Store{Dir: dir}
	key := CacheKey("p", "m", "s", "x")
	pic, _, err := s.Save(&Picture{Data: pngBytes(t, 2, 2), Ext: "png", Width: 2, Height: 2}, Meta{Prompt: "x", CacheKey: key})
	if err != nil {
		t.Fatal(err)
	}
	// Other files in the folder: data of the user's own, and a note that is not ours.
	_ = os.WriteFile(filepath.Join(dir, "data.json"), []byte(`{"cache_key":"`+key+`","file":"data.png","source":"user"}`), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "broken.json"), []byte(`{`), 0o644)
	if _, _, ok := s.Find(key); !ok {
		t.Fatal("the saved picture is not found among other files")
	}
	if err := os.Remove(pic); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := s.Find(key); ok {
		t.Error("a note whose picture was deleted still counts as a cached picture")
	}
	if _, _, ok := (Store{Dir: filepath.Join(dir, "missing")}).Find(key); ok {
		t.Error("an absent folder holds nothing")
	}
}

func TestSaveOfTheSamePictureTwiceKeepsOneName(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	p := &Picture{Data: pngBytes(t, 3, 3), Ext: "png", Width: 3, Height: 3}
	a, _, err := s.Save(p, Meta{Prompt: "same"})
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := s.Save(p, Meta{Prompt: "same"})
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Errorf("%q and %q", a, b)
	}
	left, _ := filepath.Glob(filepath.Join(s.Dir, ".imagegen-*"))
	if len(left) != 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
	if _, _, err := s.Save(nil, Meta{}); err == nil {
		t.Error("saving nothing must fail")
	}
}
