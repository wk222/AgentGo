package studio

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"

	"agentgo/internal/processutil"
)

// MediaInfo is what ffmpeg reports about a file. ffprobe is not assumed to be installed, ffmpeg is enough.
type MediaInfo struct {
	DurationS float64 `json:"duration_s"`
	Width     int     `json:"width"`
	Height    int     `json:"height"`
	HasAudio  bool    `json:"has_audio"`
}

var (
	reDuration = regexp.MustCompile(`Duration:\s*(\d+):(\d+):(\d+(?:\.\d+)?)`)
	reVideo    = regexp.MustCompile(`Video:.*?,\s*(\d{2,5})x(\d{2,5})`)
	reAudio    = regexp.MustCompile(`Stream #\d+:\d+.*Audio:`)
)

// parseMediaInfo reads `ffmpeg -i` stderr. A file with no duration line is treated as unreadable.
func parseMediaInfo(stderr string) (MediaInfo, error) {
	var mi MediaInfo
	d := reDuration.FindStringSubmatch(stderr)
	if d == nil {
		return mi, fmt.Errorf("studio: no duration in ffmpeg output")
	}
	h, _ := strconv.Atoi(d[1])
	m, _ := strconv.Atoi(d[2])
	s, _ := strconv.ParseFloat(d[3], 64)
	mi.DurationS = float64(h*3600+m*60) + s
	if v := reVideo.FindStringSubmatch(stderr); v != nil {
		mi.Width, _ = strconv.Atoi(v[1])
		mi.Height, _ = strconv.Atoi(v[2])
	}
	mi.HasAudio = reAudio.MatchString(stderr)
	return mi, nil
}

// ProbeMedia runs `ffmpeg -i path` (which exits non-zero for lack of an output, by design) and parses stderr.
func ProbeMedia(ctx context.Context, ffmpeg, path string) (MediaInfo, error) {
	cmd := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-i", path)
	processutil.HideWindow(cmd)
	out, _ := cmd.CombinedOutput()
	return parseMediaInfo(string(out))
}

// contactSheetArgs is the ffmpeg command line for a 5x2 contact sheet at one frame per second.
// Kept as a pure function so the command is testable without ffmpeg.
func contactSheetArgs(clip, sheet string) []string {
	return []string{"-y", "-v", "error", "-i", clip, "-vf", "fps=1,scale=270:-1,tile=5x2", "-frames:v", "1", sheet}
}

// MakeContactSheet writes <dir>/sheet.jpg from the clip and returns its path.
func MakeContactSheet(ctx context.Context, ffmpeg, clip, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	sheet := filepath.Join(dir, "sheet.jpg")
	cmd := exec.CommandContext(ctx, ffmpeg, contactSheetArgs(clip, sheet)...)
	processutil.HideWindow(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("studio: contact sheet failed: %v: %s", err, truncate(string(out), 300))
	}
	if st, err := os.Stat(sheet); err != nil || st.Size() == 0 {
		return "", fmt.Errorf("studio: contact sheet was not written")
	}
	return sheet, nil
}
