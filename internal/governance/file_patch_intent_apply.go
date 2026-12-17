package governance

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// applyPatchIntent reads the files and line counts out of an apply_patch call. The hash is of
// the patch text itself, so the same patch always reviews as the same intent.
func applyPatchIntent(raw map[string]json.RawMessage) *FilePatchIntent {
	var patch string
	if json.Unmarshal(raw["patch"], &patch) != nil || strings.TrimSpace(patch) == "" {
		return nil
	}
	seen := map[string]bool{}
	var paths []string
	sections, added, removed := 0, 0, 0
	for _, line := range strings.Split(strings.ReplaceAll(patch, "\r\n", "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "*** Add File: "), strings.HasPrefix(line, "*** Update File: "),
			strings.HasPrefix(line, "*** Delete File: "), strings.HasPrefix(line, "*** Move to: "):
			p := strings.TrimSpace(line[strings.Index(line, ": ")+2:])
			if p != "" && !seen[p] {
				seen[p] = true
				paths = append(paths, p)
			}
			if !strings.HasPrefix(line, "*** Move to: ") {
				sections++
			}
		case strings.HasPrefix(line, "+"):
			added++
		case strings.HasPrefix(line, "-"):
			removed++
		}
	}
	if len(paths) == 0 {
		return nil
	}
	sort.Strings(paths)
	sum := sha256.Sum256([]byte("apply_patch\x00" + patch))
	return &FilePatchIntent{
		Kind: "apply_patch", Files: paths, Hash: hex.EncodeToString(sum[:]), Added: added, Removed: removed, Edits: sections,
		Summary: fmt.Sprintf("%d file%s, %d edit%s, +%d/-%d lines", len(paths), pluralSuffix(len(paths)), sections, pluralSuffix(sections), added, removed),
	}
}
