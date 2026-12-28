package workspace

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type Info struct {
	Root              string `json:"root"`
	Name              string `json:"name"`
	GitRoot           string `json:"git_root,omitempty"`
	Branch            string `json:"branch,omitempty"`
	DirtyCount        int    `json:"dirty_count"`
	IsGit             bool   `json:"is_git"`
	Writable          bool   `json:"writable"`
	Warning           string `json:"warning,omitempty"`
	PreviewLimitBytes int64  `json:"preview_limit_bytes"`
	WatchMode         string `json:"watch_mode"`
}

// evalSymlinksLenient resolves links and short Windows names for as much of p
// as exists. A deleted folder makes EvalSymlinks(p) fail outright; resolving
// the nearest existing ancestor and rejoining the rest still tells a short
// spelling (RUNNER~1) from its long one (runneradmin), so a project whose
// folder was removed can still be found by either spelling.
func evalSymlinksLenient(p string) string {
	if eval, err := filepath.EvalSymlinks(p); err == nil {
		return eval
	}
	dir := p
	var rest []string
	for {
		parent := filepath.Dir(dir)
		if parent == dir {
			return p
		}
		rest = append([]string{filepath.Base(dir)}, rest...)
		dir = parent
		if eval, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(append([]string{eval}, rest...)...)
		}
	}
}

func NormalizeRoot(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("workspace root is empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	abs = evalSymlinksLenient(abs)
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("workspace root is not a directory")
	}
	if isFilesystemRoot(abs) {
		return "", fmt.Errorf("workspace root is too broad: %s", abs)
	}
	return filepath.Clean(abs), nil
}

func isFilesystemRoot(abs string) bool {
	abs = filepath.Clean(abs)
	volume := filepath.VolumeName(abs)
	root := string(filepath.Separator)
	if volume != "" {
		root = volume + string(filepath.Separator)
	}
	return strings.EqualFold(abs, filepath.Clean(root))
}

func workspaceRootWarning(abs string) string {
	home, _ := os.UserHomeDir()
	if home != "" && SamePath(abs, home) {
		return "工作区指向用户 Home，建议选择更小的项目目录。"
	}
	base := strings.ToLower(filepath.Base(abs))
	if base == "downloads" || base == "desktop" || base == "documents" {
		return "工作区范围偏大，建议选择具体项目目录，避免 Agent 拉入无关文件。"
	}
	if runtime.GOOS == "windows" && len(filepath.VolumeName(abs)) > 0 && strings.Count(strings.TrimPrefix(abs, filepath.VolumeName(abs)), string(filepath.Separator)) <= 2 {
		return "工作区接近磁盘顶层，建议选择具体仓库目录。"
	}
	return ""
}

// CanonicalPathForCompare reduces a path to the spelling SamePath compares by:
// symlinks resolved, cleaned, and case-folded where the file system ignores
// case. It does not stat the filesystem, so callers can key maps by it even for
// paths that do not exist (yet). The input must already be absolute.
func CanonicalPathForCompare(abs string) string {
	abs = evalSymlinksLenient(abs)
	abs = filepath.Clean(abs)
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.ToLower(abs)
	}
	return abs
}

// SamePath reports whether a and b name the same place, however each is
// spelled: short or long Windows names, a symlink or junction, another letter
// case where the file system ignores it. The spellings are resolved and then
// compared as text; os.SameFile is deliberately not used, because some network
// and virtual file systems hand out identical file IDs to different folders, and
// "this is the folder that is already open" must never be a false yes.
func SamePath(a, b string) bool {
	aa, errA := filepath.Abs(a)
	bb, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return false
	}
	aa = evalSymlinksLenient(aa)
	bb = evalSymlinksLenient(bb)
	aa, bb = filepath.Clean(aa), filepath.Clean(bb)
	if aa == bb {
		return true
	}
	// Windows and macOS file systems ignore case by default; Unix ones do not.
	return (runtime.GOOS == "windows" || runtime.GOOS == "darwin") && strings.EqualFold(aa, bb)
}

func BuildInfo(root string) Info {
	root = filepath.Clean(root)
	info := Info{
		Root:              root,
		Name:              filepath.Base(root),
		PreviewLimitBytes: MaxPreviewBytes,
		WatchMode:         "poll",
		Warning:           workspaceRootWarning(root),
	}
	if info.Name == "." || info.Name == string(filepath.Separator) {
		info.Name = root
	}
	info.Writable = workspaceWritable(root)

	if gitRoot, err := RunGit(root, "rev-parse", "--show-toplevel"); err == nil {
		info.GitRoot = strings.TrimSpace(gitRoot)
		info.IsGit = info.GitRoot != ""
	}
	if branch, err := RunGit(root, "branch", "--show-current"); err == nil {
		info.Branch = strings.TrimSpace(branch)
	}
	if status, err := RunGit(root, "status", "--porcelain"); err == nil {
		for _, line := range strings.Split(status, "\n") {
			if strings.TrimSpace(line) != "" {
				info.DirtyCount++
			}
		}
	}
	return info
}

func workspaceWritable(root string) bool {
	f, err := os.CreateTemp(root, ".agentgo-write-test-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}
