package officedoc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agentgo/internal/officedoc/imagegen"
)

// ToolGenerateImage makes a picture with an images API.
const ToolGenerateImage = "generate_image"

const (
	maxImagePromptRunes = 4000
	// approvalPromptRunes is how much of the prompt the person approving the call is shown.
	approvalPromptRunes = 300
	defaultImageWait    = 2 * time.Minute
	imageFolder         = "assets"
)

var imageSizePattern = regexp.MustCompile(`^(auto|[0-9]{2,5}x[0-9]{2,5})$`)

type generateImageInput struct {
	Prompt string `json:"prompt" jsonschema:"required,description=What the picture shows\\, in plain words: subject\\, setting\\, style\\, colours\\, mood. Say there is to be no text in it unless you want some (generated lettering is usually wrong)."`
	Size   string `json:"size,omitempty" jsonschema:"description=WIDTHxHEIGHT\\, e.g. 1792x1024 (wide\\, for a slide) or 1024x1024 (square). Default is the configured size. Which sizes exist depends on the model; a refused size comes back as the error."`
}

type generateImageOutput struct {
	Path     string `json:"path"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Cached   bool   `json:"cached"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Note     string `json:"note"`
	Next     string `json:"next"`
}

// imageCall is a generate_image call after its arguments were checked.
type imageCall struct {
	prompt, size, key string
}

func (e Env) imageSize() string {
	if e.ImageSize != nil {
		if s := strings.TrimSpace(e.ImageSize()); s != "" {
			return s
		}
	}
	return "1792x1024"
}

func (e Env) imageCall(in generateImageInput) (imageCall, error) {
	if e.Images == nil || !e.Images.Available() {
		return imageCall{}, errors.New("image generation is off: it needs AGENTGO_IMAGE_GEN=1 and a configured model endpoint with a key")
	}
	prompt := strings.TrimSpace(in.Prompt)
	if prompt == "" {
		return imageCall{}, errors.New("prompt is required")
	}
	if n := len([]rune(prompt)); n > maxImagePromptRunes {
		return imageCall{}, fmt.Errorf("prompt is %d characters; the most is %d", n, maxImagePromptRunes)
	}
	size := strings.ToLower(strings.TrimSpace(in.Size))
	if size == "" {
		size = e.imageSize()
	}
	if !imageSizePattern.MatchString(size) {
		return imageCall{}, fmt.Errorf("size %q is not WIDTHxHEIGHT (for example 1792x1024)", in.Size)
	}
	return imageCall{prompt: prompt, size: size,
		key: imagegen.CacheKey(e.Images.Provider(), e.Images.ModelName(), size, prompt)}, nil
}

func (e Env) imageStore() (imagegen.Store, error) {
	dir, err := e.Resolve(imageFolder)
	return imagegen.Store{Dir: dir}, err
}

// ImageApprovalNote is what the person approving a generate_image call is told on top of the call's arguments: whom the
// request goes to and with what, which is the part that is paid for. A call that cannot be understood says nothing; the
// tool itself will explain why when it runs.
func (e Env) ImageApprovalNote(argumentsJSON string) string {
	var in generateImageInput
	if json.Unmarshal([]byte(argumentsJSON), &in) != nil {
		return ""
	}
	c, err := e.imageCall(in)
	if err != nil {
		return ""
	}
	prompt := []rune(c.prompt)
	shown := string(prompt)
	if len(prompt) > approvalPromptRunes {
		shown = string(prompt[:approvalPromptRunes]) + fmt.Sprintf("… (%d more characters)", len(prompt)-approvalPromptRunes)
	}
	return fmt.Sprintf("Paid image generation. Provider: %s. Model: %s. Size: %s (estimated; the endpoint may return another). Prompt: %s",
		e.Images.Provider(), e.Images.ModelName(), c.size, shown)
}

// ImageAlreadyMade reports whether a generate_image call would be answered from a picture already in the workspace: such a
// call sends nothing and costs nothing, so it needs no approval.
func (e Env) ImageAlreadyMade(argumentsJSON string) (bool, string) {
	var in generateImageInput
	if json.Unmarshal([]byte(argumentsJSON), &in) != nil {
		return false, ""
	}
	c, err := e.imageCall(in)
	if err != nil {
		return false, ""
	}
	store, err := e.imageStore()
	if err != nil {
		return false, ""
	}
	if m, _, ok := store.Find(c.key); ok {
		return true, "the same prompt, model and size was already generated as " + imageFolder + "/" + m.File
	}
	return false, ""
}

func generateImage(ctx context.Context, env Env, in generateImageInput) (generateImageOutput, error) {
	c, err := env.imageCall(in)
	if err != nil {
		return generateImageOutput{}, err
	}
	store, err := env.imageStore()
	if err != nil {
		return generateImageOutput{}, err
	}
	provider, model := env.Images.Provider(), env.Images.ModelName()
	out := generateImageOutput{Provider: provider, Model: model}
	if m, _, ok := store.Find(c.key); ok {
		out.Cached = true
		return env.finishImage(out, m), nil
	}
	wait := env.ImageTimeout
	if wait <= 0 {
		wait = defaultImageWait
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	pic, err := env.Images.Generate(ctx, c.prompt, c.size)
	if err != nil {
		return generateImageOutput{}, err
	}
	_, m, err := store.Save(pic, imagegen.Meta{Provider: provider, Model: model, Size: c.size, Prompt: c.prompt, CacheKey: c.key})
	if err != nil {
		return generateImageOutput{}, err
	}
	return env.finishImage(out, m), nil
}

func (e Env) finishImage(out generateImageOutput, m imagegen.Meta) generateImageOutput {
	out.Path = filepath.ToSlash(filepath.Join(imageFolder, m.File))
	out.Note = strings.TrimSuffix(out.Path, filepath.Ext(out.Path)) + ".json"
	out.Width, out.Height = m.Width, m.Height
	out.Next = "Put it on a slide with create_pptx (layout image, image = path) or edit_pptx replace_image, then draw the deck with render_pptx " +
		"to see whether the crop and the colours fit. The picture is AI-generated: say so in the slide's notes (model and prompt are in the note file)."
	if out.Cached {
		out.Next = "This picture was made earlier from the same prompt, model and size and nothing was sent or paid. " + out.Next
	}
	return out
}
