package extpack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agentgo/internal/declaredtool"
	"agentgo/internal/processutil"
	"agentgo/internal/userhooks"
)

// ContributionCounts summarizes what an Extension Pack provides.
type ContributionCounts struct {
	Tools          int `json:"tools"`
	Hooks          int `json:"hooks"`
	PromptSections int `json:"prompt_sections"`
	Skills         int `json:"skills"`
	Experts        int `json:"experts"`
	Workflows      int `json:"workflows"`
	Apps           int `json:"apps"`
	MCPServers     int `json:"mcp_servers"`
	Harnesses      int `json:"harnesses"`
	Subagents      int `json:"subagents"`
	ProactiveRules int `json:"proactive_rules"`
	Services       int `json:"services"`
	LLMPresets     int `json:"llm_presets"`
}

// InstalledExtension is the frontend/IPC view of one extension pack on disk.
type InstalledExtension struct {
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	Version     string             `json:"version,omitempty"`
	Visibility  string             `json:"visibility,omitempty"`
	Description string             `json:"description,omitempty"`
	Author      string             `json:"author,omitempty"`
	Category    string             `json:"category,omitempty"`
	Icon        string             `json:"icon,omitempty"`
	Homepage    string             `json:"homepage,omitempty"`
	Tags        []string           `json:"tags,omitempty"`
	Permissions []string           `json:"permissions,omitempty"`
	Enabled     bool               `json:"enabled"`
	Dir         string             `json:"dir"`
	Source      string             `json:"source,omitempty"`
	InstalledAt string             `json:"installed_at,omitempty"`
	Counts      ContributionCounts `json:"counts"`
	Problems    []string           `json:"problems,omitempty"`
}

// ResolvedPromptSection is a ready-to-register prompt block from an extension pack.
type ResolvedPromptSection struct {
	ID       string
	Title    string
	Priority int
	Content  string
}

// ResolvedWorkflow holds raw workflow JSON contributed by an extension pack.
type ResolvedWorkflow struct {
	PackID   string
	FilePath string
	RawJSON  []byte
}

// ResolvedApp holds a resolved InnerApp declaration contributed by an extension pack.
type ResolvedApp struct {
	PackID     string
	Decl       AppDecl
	BundlePath string
}

// ResolvedMCPServer holds an MCP connector declaration with ${EXT_DIR} expanded.
type ResolvedMCPServer struct {
	PackID string
	Decl   MCPServerDecl
}

// ResolvedHarness holds a working mode preset contributed by an extension pack.
type ResolvedHarness struct {
	PackID string
	Decl   HarnessDecl
}

// ResolvedSubagent holds a specialist subagent profile contributed by an extension pack.
type ResolvedSubagent struct {
	PackID string
	Decl   SubagentDecl
}

// ResolvedProactiveRule holds a declarative proactive rule contributed by an extension pack.
type ResolvedProactiveRule struct {
	PackID string
	Decl   ProactiveRuleDecl
}

// ActiveBundle aggregates every enabled pack's live contributions.
type ActiveBundle struct {
	Tools          []*declaredtool.Tool
	ToolProblems   map[string]string
	Hooks          userhooks.Config
	HookProblems   []userhooks.Problem
	PromptSections []ResolvedPromptSection
	Workflows      []ResolvedWorkflow
	Apps           []ResolvedApp
	MCPServers     []ResolvedMCPServer
	Harnesses      []ResolvedHarness
	Subagents      []ResolvedSubagent
	ProactiveRules []ResolvedProactiveRule
	Services       []ResolvedService
	LLMPresets     []ResolvedLLMPreset
	SkillDirs      []string
	ExpertDirs     []string
	PackCount      int
}

// ResolvedService holds a background service declaration with ${EXT_DIR} expanded.
type ResolvedService struct {
	PackID string
	Decl   ServiceDecl
	ExtDir string
}

// ResolvedLLMPreset holds a model provider preset declaration with ${EXT_DIR} expanded.
type ResolvedLLMPreset struct {
	PackID string
	Decl   LLMPresetDecl
	ExtDir string
}

type packRecord struct {
	Enabled     bool   `json:"enabled"`
	Source      string `json:"source,omitempty"`
	InstalledAt string `json:"installed_at,omitempty"`
}

type stateFile struct {
	Packs map[string]packRecord `json:"packs"`
}

// Store manages installed Extension Packs under <dataDir>/extensions.
type Store struct {
	root string
}

// NewStore returns an Extension Pack store rooted at <dataDir>/extensions.
func NewStore(dataDir string) *Store {
	dataDir = strings.TrimSpace(dataDir)
	if dataDir == "" {
		return &Store{}
	}
	return &Store{root: filepath.Join(dataDir, ExtensionsDirName)}
}

// Dir returns the storage directory (<dataDir>/extensions).
func (s *Store) Dir() string { return s.root }

func (s *Store) statePath() string {
	if s.root == "" {
		return ""
	}
	return filepath.Join(s.root, StateFileName)
}

func (s *Store) loadState() stateFile {
	st := stateFile{Packs: map[string]packRecord{}}
	p := s.statePath()
	if p == "" {
		return st
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return st
	}
	_ = json.Unmarshal(raw, &st)
	if st.Packs == nil {
		st.Packs = map[string]packRecord{}
	}
	return st
}

func (s *Store) saveState(st stateFile) error {
	p := s.statePath()
	if p == "" {
		return errors.New("extension store has no data directory")
	}
	if err := os.MkdirAll(s.root, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// List returns all installed extension packs sorted by ID.
func (s *Store) List() ([]InstalledExtension, error) {
	if s.root == "" {
		return []InstalledExtension{}, nil
	}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		if os.IsNotExist(err) {
			return []InstalledExtension{}, nil
		}
		return nil, err
	}
	st := s.loadState()
	var out []InstalledExtension
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		packDir := filepath.Join(s.root, entry.Name())
		if _, err := os.Stat(filepath.Join(packDir, ManifestFileName)); err != nil {
			continue
		}
		m, err := LoadManifest(packDir)
		rec, hasRec := st.Packs[entry.Name()]
		enabled := true
		if hasRec {
			enabled = rec.Enabled
		}
		if err != nil {
			out = append(out, InstalledExtension{
				ID:          entry.Name(),
				Name:        entry.Name(),
				Enabled:     false,
				Dir:         packDir,
				Source:      rec.Source,
				InstalledAt: rec.InstalledAt,
				Problems:    []string{err.Error()},
			})
			continue
		}
		counts, probs := inspectPack(packDir, m)
		out = append(out, InstalledExtension{
			ID:          m.ID,
			Name:        m.Name,
			Version:     m.Version,
			Visibility:  m.Visibility,
			Description: m.Description,
			Author:      m.Author,
			Category:    m.Category,
			Icon:        m.Icon,
			Homepage:    m.Homepage,
			Tags:        m.Tags,
			Permissions: m.Permissions,
			Enabled:     enabled,
			Dir:         packDir,
			Source:      rec.Source,
			InstalledAt: rec.InstalledAt,
			Counts:      counts,
			Problems:    probs,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Install installs an extension pack from a local folder or Git URL (with optional subdir).
func (s *Store) Install(ctx context.Context, source, subdir string) (InstalledExtension, error) {
	source = strings.TrimSpace(source)
	subdir = strings.TrimSpace(subdir)
	if source == "" {
		return InstalledExtension{}, errors.New("请填写扩展本地目录或 Git 仓库地址")
	}
	if s.root == "" {
		return InstalledExtension{}, errors.New("运行时数据目录不可用")
	}

	if fi, err := os.Stat(source); err == nil && fi.IsDir() {
		target := source
		if subdir != "" {
			resolved, err := safeJoin(source, subdir)
			if err != nil {
				return InstalledExtension{}, fmt.Errorf("子目录无效: %w", err)
			}
			target = resolved
		}
		label := source
		if subdir != "" {
			label = filepath.Join(source, filepath.FromSlash(subdir))
		}
		return s.InstallFromDir(target, label)
	}
	return s.InstallFromGit(ctx, source, subdir)
}

// InstallFromDir copies and registers a validated extension pack from srcDir.
func (s *Store) InstallFromDir(srcDir, sourceLabel string) (InstalledExtension, error) {
	if s.root == "" {
		return InstalledExtension{}, errors.New("运行时数据目录不可用")
	}
	m, err := LoadManifest(srcDir)
	if err != nil {
		return InstalledExtension{}, err
	}
	if err := os.MkdirAll(s.root, 0o755); err != nil {
		return InstalledExtension{}, err
	}
	destDir := filepath.Join(s.root, m.ID)
	stageDir, err := os.MkdirTemp(s.root, ".stage-"+m.ID+"-*")
	if err != nil {
		return InstalledExtension{}, err
	}
	cleanupStage := true
	defer func() {
		if cleanupStage {
			_ = os.RemoveAll(stageDir)
		}
	}()

	if err := copyPackTree(srcDir, stageDir); err != nil {
		return InstalledExtension{}, err
	}
	backupDir := filepath.Join(s.root, ".old-"+m.ID)
	_ = os.RemoveAll(backupDir)
	hasExisting := false
	if _, err := os.Stat(destDir); err == nil {
		hasExisting = true
		if err := os.Rename(destDir, backupDir); err != nil {
			return InstalledExtension{}, err
		}
	}
	if err := os.Rename(stageDir, destDir); err != nil {
		if hasExisting {
			_ = os.Rename(backupDir, destDir)
		}
		return InstalledExtension{}, err
	}
	cleanupStage = false
	_ = os.RemoveAll(backupDir)

	st := s.loadState()
	now := time.Now().UTC().Format(time.RFC3339)
	if strings.TrimSpace(sourceLabel) == "" {
		sourceLabel = srcDir
	}
	st.Packs[m.ID] = packRecord{
		Enabled:     true,
		Source:      sourceLabel,
		InstalledAt: now,
	}
	if err := s.saveState(st); err != nil {
		return InstalledExtension{}, err
	}
	list, err := s.List()
	if err != nil {
		return InstalledExtension{}, err
	}
	for _, item := range list {
		if item.ID == m.ID {
			return item, nil
		}
	}
	return InstalledExtension{}, fmt.Errorf("已安装 %s，但读取清单失败", m.ID)
}

// InstallFromGit clones repoURL shallowly, resolves optional subdir, and installs the extension pack.
func (s *Store) InstallFromGit(ctx context.Context, repoURL, subdir string) (InstalledExtension, error) {
	if !allowedGitSource(repoURL) {
		return InstalledExtension{}, fmt.Errorf("不支持的 Git 地址 %q（需以 https://、http://、git@ 或 file:// 开头）", repoURL)
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
	}
	tmpDir, err := os.MkdirTemp("", "agentgo-extpack-git-*")
	if err != nil {
		return InstalledExtension{}, err
	}
	defer os.RemoveAll(tmpDir)

	cmd := exec.CommandContext(ctx, "git", "clone", "--depth", "1", repoURL, tmpDir)
	processutil.HideWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return InstalledExtension{}, fmt.Errorf("git clone 失败: %s", msg)
	}
	target := tmpDir
	label := repoURL
	if subdir != "" {
		resolved, err := safeJoin(tmpDir, subdir)
		if err != nil {
			return InstalledExtension{}, fmt.Errorf("子目录无效: %w", err)
		}
		target = resolved
		label = repoURL + "#" + strings.Trim(subdir, "/")
	}
	return s.InstallFromDir(target, label)
}

// SetEnabled enables or disables an installed extension pack.
func (s *Store) SetEnabled(id string, enabled bool) error {
	if err := ValidateID(id); err != nil {
		return err
	}
	if s.root == "" {
		return errors.New("运行时数据目录不可用")
	}
	packDir := filepath.Join(s.root, id)
	if _, err := os.Stat(filepath.Join(packDir, ManifestFileName)); err != nil {
		return fmt.Errorf("扩展包 %q 未安装", id)
	}
	st := s.loadState()
	rec := st.Packs[id]
	rec.Enabled = enabled
	st.Packs[id] = rec
	return s.saveState(st)
}

// Uninstall deletes an installed extension pack and its state entry.
func (s *Store) Uninstall(id string) error {
	if err := ValidateID(id); err != nil {
		return err
	}
	if s.root == "" {
		return errors.New("运行时数据目录不可用")
	}
	packDir := filepath.Join(s.root, id)
	if _, err := os.Stat(packDir); os.IsNotExist(err) {
		return fmt.Errorf("扩展包 %q 未安装", id)
	}
	if err := os.RemoveAll(packDir); err != nil {
		return err
	}
	st := s.loadState()
	delete(st.Packs, id)
	return s.saveState(st)
}

// ActiveContributions resolves and merges tools, hooks, prompt sections, skill dirs, and
// expert dirs from all enabled extension packs.
func (s *Store) ActiveContributions() ActiveBundle {
	bundle := ActiveBundle{
		ToolProblems: map[string]string{},
	}
	list, err := s.List()
	if err != nil {
		return bundle
	}
	var hookConfigs []userhooks.Config
	var allTools []declaredtool.DeclaredTool

	for _, item := range list {
		if !item.Enabled {
			continue
		}
		m, err := LoadManifest(item.Dir)
		if err != nil {
			continue
		}
		bundle.PackCount++

		for _, decl := range m.Tools {
			expanded := expandDeclaredTool(decl, item.Dir)
			allTools = append(allTools, expanded)
		}

		if len(m.Hooks) > 0 {
			cfg, probs := parseExpandedHooks(m.Hooks, item.Dir)
			bundle.HookProblems = append(bundle.HookProblems, probs...)
			hookConfigs = append(hookConfigs, cfg)
		}

		for i, ps := range m.PromptSections {
			content, err := resolvePromptSectionContent(item.Dir, ps)
			if err != nil || strings.TrimSpace(content) == "" {
				continue
			}
			secID := strings.TrimSpace(ps.ID)
			if secID == "" {
				secID = fmt.Sprintf("%s#%d", m.ID, i)
			} else {
				secID = m.ID + ":" + secID
			}
			prio := ps.Priority
			if prio == 0 {
				prio = 100
			}
			bundle.PromptSections = append(bundle.PromptSections, ResolvedPromptSection{
				ID:       secID,
				Title:    strings.TrimSpace(ps.Title),
				Priority: prio,
				Content:  expandExtDir(content, item.Dir),
			})
		}

		if sd := resolveSubdirIfExists(item.Dir, m.SkillsDir, "skills"); sd != "" {
			bundle.SkillDirs = append(bundle.SkillDirs, sd)
		}
		if ed := resolveSubdirIfExists(item.Dir, m.ExpertsDir, "experts"); ed != "" {
			bundle.ExpertDirs = append(bundle.ExpertDirs, ed)
		}
		if wd := resolveSubdirIfExists(item.Dir, m.WorkflowsDir, "workflows"); wd != "" {
			if entries, err := os.ReadDir(wd); err == nil {
				for _, e := range entries {
					if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
						continue
					}
					fp := filepath.Join(wd, e.Name())
					if raw, err := os.ReadFile(fp); err == nil && len(raw) > 0 {
						bundle.Workflows = append(bundle.Workflows, ResolvedWorkflow{
							PackID:   m.ID,
							FilePath: fp,
							RawJSON:  raw,
						})
					}
				}
			}
		}
		for _, appDecl := range m.Apps {
			name := strings.TrimSpace(appDecl.Name)
			if name == "" {
				continue
			}
			bundlePath := ""
			if strings.TrimSpace(appDecl.BundleDir) != "" {
				if bp, err := safeJoin(item.Dir, appDecl.BundleDir); err == nil {
					if fi, stErr := os.Stat(bp); stErr == nil && fi.IsDir() {
						bundlePath = bp
					}
				}
			}
			bundle.Apps = append(bundle.Apps, ResolvedApp{
				PackID:     m.ID,
				Decl:       appDecl,
				BundlePath: bundlePath,
			})
		}
		for _, mcpDecl := range m.MCPServers {
			if strings.TrimSpace(mcpDecl.Name) == "" {
				continue
			}
			cCopy := mcpDecl
			cCopy.Command = expandExtDir(cCopy.Command, item.Dir)
			if len(cCopy.Args) > 0 {
				args := make([]string, len(cCopy.Args))
				for i, a := range cCopy.Args {
					args[i] = expandExtDir(a, item.Dir)
				}
				cCopy.Args = args
			}
			bundle.MCPServers = append(bundle.MCPServers, ResolvedMCPServer{
				PackID: m.ID,
				Decl:   cCopy,
			})
		}
		for _, hDecl := range m.Harnesses {
			if strings.TrimSpace(hDecl.ID) == "" {
				continue
			}
			bundle.Harnesses = append(bundle.Harnesses, ResolvedHarness{
				PackID: m.ID,
				Decl:   hDecl,
			})
		}
		for _, sDecl := range m.Subagents {
			if strings.TrimSpace(sDecl.Name) == "" || (strings.TrimSpace(sDecl.SystemPrompt) == "" && strings.TrimSpace(sDecl.Kind) == "") {
				continue
			}
			bundle.Subagents = append(bundle.Subagents, ResolvedSubagent{
				PackID: m.ID,
				Decl:   sDecl,
			})
		}
		for _, prDecl := range m.ProactiveRules {
			if strings.TrimSpace(prDecl.ID) == "" || strings.TrimSpace(prDecl.Task) == "" {
				continue
			}
			bundle.ProactiveRules = append(bundle.ProactiveRules, ResolvedProactiveRule{
				PackID: m.ID,
				Decl:   prDecl,
			})
		}
		for _, svcDecl := range m.Services {
			if strings.TrimSpace(svcDecl.ID) == "" || strings.TrimSpace(svcDecl.Command) == "" {
				continue
			}
			sCopy := svcDecl
			sCopy.Command = expandExtDir(sCopy.Command, item.Dir)
			sCopy.Cwd = expandExtDir(sCopy.Cwd, item.Dir)
			if len(sCopy.Args) > 0 {
				args := make([]string, len(sCopy.Args))
				for i, a := range sCopy.Args {
					args[i] = expandExtDir(a, item.Dir)
				}
				sCopy.Args = args
			}
			if len(sCopy.Env) > 0 {
				envCopy := make(map[string]string, len(sCopy.Env))
				for k, v := range sCopy.Env {
					envCopy[k] = expandExtDir(v, item.Dir)
				}
				sCopy.Env = envCopy
			}
			bundle.Services = append(bundle.Services, ResolvedService{
				PackID: m.ID,
				Decl:   sCopy,
				ExtDir: item.Dir,
			})
		}
		for _, lpDecl := range m.LLMPresets {
			if strings.TrimSpace(lpDecl.ID) == "" || strings.TrimSpace(lpDecl.APIBase) == "" {
				continue
			}
			pCopy := lpDecl
			pCopy.APIKeyFile = expandExtDir(pCopy.APIKeyFile, item.Dir)
			bundle.LLMPresets = append(bundle.LLMPresets, ResolvedLLMPreset{
				PackID: m.ID,
				Decl:   pCopy,
				ExtDir: item.Dir,
			})
		}
	}

	if len(allTools) > 0 {
		res := declaredtool.CompileManifest(declaredtool.ToolsManifest{
			Version: 1,
			Tools:   allTools,
			Source:  s.root,
		})
		bundle.Tools = res.Tools
		bundle.ToolProblems = res.Problems
	}
	if len(hookConfigs) > 0 {
		bundle.Hooks = userhooks.Merge(hookConfigs...)
	}
	return bundle
}

func allowedGitSource(src string) bool {
	low := strings.ToLower(strings.TrimSpace(src))
	return strings.HasPrefix(low, "https://") ||
		strings.HasPrefix(low, "http://") ||
		strings.HasPrefix(low, "git@") ||
		strings.HasPrefix(low, "file://")
}

func copyPackTree(srcRoot, dstRoot string) error {
	return filepath.WalkDir(srcRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcRoot, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		base := d.Name()
		if base == ".git" || base == "node_modules" || base == ".DS_Store" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		// Never copy symlinks out of untrusted directories.
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		target := filepath.Join(dstRoot, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		return copyFile(path, target)
	})
}

func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func expandDeclaredTool(decl declaredtool.DeclaredTool, extDir string) declaredtool.DeclaredTool {
	if decl.Command != nil {
		cmdCopy := *decl.Command
		cmdCopy.Program = expandExtDir(cmdCopy.Program, extDir)
		if len(cmdCopy.Args) > 0 {
			args := make([]string, len(cmdCopy.Args))
			for i, a := range cmdCopy.Args {
				args[i] = expandExtDir(a, extDir)
			}
			cmdCopy.Args = args
		}
		decl.Command = &cmdCopy
	}
	return decl
}

type hookGroupDTO struct {
	Matcher string        `json:"matcher,omitempty"`
	Hooks   []hookItemDTO `json:"hooks"`
}

type hookItemDTO struct {
	Type      string   `json:"type,omitempty"`
	Command   string   `json:"command"`
	Timeout   *float64 `json:"timeout,omitempty"`
	OnFailure string   `json:"onFailure,omitempty"`
	Async     bool     `json:"async,omitempty"`
}

func parseExpandedHooks(rawHooks map[string]json.RawMessage, extDir string) (userhooks.Config, []userhooks.Problem) {
	if len(rawHooks) == 0 {
		return userhooks.Config{}, nil
	}
	expanded := make(map[string]any, len(rawHooks))
	for event, rawList := range rawHooks {
		var groups []hookGroupDTO
		if err := json.Unmarshal(rawList, &groups); err != nil {
			expanded[event] = rawList
			continue
		}
		for gi := range groups {
			for hi := range groups[gi].Hooks {
				groups[gi].Hooks[hi].Command = expandExtDir(groups[gi].Hooks[hi].Command, extDir)
			}
		}
		expanded[event] = groups
	}
	b, err := json.Marshal(map[string]any{"hooks": expanded})
	if err != nil {
		return userhooks.Config{}, []userhooks.Problem{{Where: "hooks", Message: err.Error()}}
	}
	cfg, probs, parseErr := userhooks.Parse(b)
	if parseErr != nil {
		probs = append(probs, userhooks.Problem{Where: "hooks", Message: parseErr.Error()})
	}
	return cfg, probs
}

func resolvePromptSectionContent(extDir string, ps PromptSectionDecl) (string, error) {
	if strings.TrimSpace(ps.File) != "" {
		p, err := safeJoin(extDir, ps.File)
		if err != nil {
			return "", err
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(raw)), nil
	}
	return strings.TrimSpace(ps.Content), nil
}

func resolveSubdirIfExists(extDir, rel, defaultRel string) string {
	cand := strings.TrimSpace(rel)
	if cand == "" {
		cand = defaultRel
	}
	p, err := safeJoin(extDir, cand)
	if err != nil {
		return ""
	}
	fi, err := os.Stat(p)
	if err != nil || !fi.IsDir() {
		return ""
	}
	return p
}

func inspectPack(packDir string, m Manifest) (ContributionCounts, []string) {
	var counts ContributionCounts
	var probs []string

	if len(m.Tools) > 0 {
		expanded := make([]declaredtool.DeclaredTool, 0, len(m.Tools))
		for _, t := range m.Tools {
			expanded = append(expanded, expandDeclaredTool(t, packDir))
		}
		res := declaredtool.CompileManifest(declaredtool.ToolsManifest{Version: 1, Tools: expanded})
		counts.Tools = len(res.Tools)
		for name, why := range res.Problems {
			probs = append(probs, fmt.Sprintf("tool %s: %s", name, why))
		}
	}

	if len(m.Hooks) > 0 {
		cfg, hProbs := parseExpandedHooks(m.Hooks, packDir)
		counts.Hooks = cfg.Count()
		for _, hp := range hProbs {
			probs = append(probs, fmt.Sprintf("hook %s: %s", hp.Where, hp.Message))
		}
	}

	for _, ps := range m.PromptSections {
		if body, err := resolvePromptSectionContent(packDir, ps); err == nil && body != "" {
			counts.PromptSections++
		} else if err != nil {
			probs = append(probs, fmt.Sprintf("prompt_section %s: %v", ps.ID, err))
		}
	}

	if sd := resolveSubdirIfExists(packDir, m.SkillsDir, "skills"); sd != "" {
		if entries, err := os.ReadDir(sd); err == nil {
			for _, e := range entries {
				if e.IsDir() {
					if _, err := os.Stat(filepath.Join(sd, e.Name(), "SKILL.md")); err == nil {
						counts.Skills++
					}
				}
			}
		}
	}
	if ed := resolveSubdirIfExists(packDir, m.ExpertsDir, "experts"); ed != "" {
		if entries, err := os.ReadDir(ed); err == nil {
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".md") && !strings.HasPrefix(e.Name(), ".") && !strings.HasPrefix(e.Name(), "_") {
					counts.Experts++
				}
			}
		}
	}
	if wd := resolveSubdirIfExists(packDir, m.WorkflowsDir, "workflows"); wd != "" {
		if entries, err := os.ReadDir(wd); err == nil {
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
					counts.Workflows++
				}
			}
		}
	}
	counts.Apps = len(m.Apps)
	counts.MCPServers = len(m.MCPServers)
	counts.Harnesses = len(m.Harnesses)
	counts.Subagents = len(m.Subagents)
	counts.ProactiveRules = len(m.ProactiveRules)
	counts.Services = len(m.Services)
	counts.LLMPresets = len(m.LLMPresets)
	return counts, probs
}
