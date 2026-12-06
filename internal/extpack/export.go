package extpack

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"agentgo/internal/evolution"
)

// ExportAppSource describes one InnerApp to bundle during ExportPack.
type ExportAppSource struct {
	Decl            AppDecl
	SourceBundleDir string
}

// ExportRequest bundles existing AgentGo assets into a standalone installable Extension Pack folder.
type ExportRequest struct {
	ID                   string
	Name                 string
	Version              string
	Description          string
	Author               string
	Category             string
	Icon                 string
	OutputDir            string // parent folder; output pack goes to <OutputDir>/<ID>
	PromptSectionTitle   string
	PromptSectionContent string
	Workflows            map[string][]byte // filename.json -> JSON
	Experts              map[string]string // filename.md -> Markdown
	Skills               map[string]string // skillRef -> SKILL.md content
	Apps                 []ExportAppSource
}

// ExportPack writes a valid, self-contained Extension Pack folder under <req.OutputDir>/<req.ID>.
func ExportPack(req ExportRequest) (string, Manifest, error) {
	req.ID = strings.TrimSpace(req.ID)
	req.Name = strings.TrimSpace(req.Name)
	if err := ValidateID(req.ID); err != nil {
		return "", Manifest{}, err
	}
	if req.Name == "" {
		return "", Manifest{}, fmt.Errorf("请填写扩展包展示名称 name")
	}
	outBase := strings.TrimSpace(req.OutputDir)
	if outBase == "" {
		return "", Manifest{}, fmt.Errorf("导出目录 OutputDir 不能为空")
	}
	if strings.TrimSpace(req.Version) == "" {
		req.Version = "1.0.0"
	}
	if strings.TrimSpace(req.Icon) == "" {
		req.Icon = "Blocks"
	}

	destDir := filepath.Join(outBase, req.ID)
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", Manifest{}, err
	}

	m := Manifest{
		SchemaVersion: 1,
		ID:            req.ID,
		Name:          req.Name,
		Version:       req.Version,
		Description:   strings.TrimSpace(req.Description),
		Author:        strings.TrimSpace(req.Author),
		Category:      strings.TrimSpace(req.Category),
		Icon:          req.Icon,
	}

	if body := strings.TrimSpace(req.PromptSectionContent); body != "" {
		title := strings.TrimSpace(req.PromptSectionTitle)
		if title == "" {
			title = req.Name
		}
		rel := "prompts/rules.md"
		full := filepath.Join(destDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return "", Manifest{}, err
		}
		if err := os.WriteFile(full, []byte(body+"\n"), 0o644); err != nil {
			return "", Manifest{}, err
		}
		m.PromptSections = append(m.PromptSections, PromptSectionDecl{
			ID:       "main",
			Title:    title,
			Priority: 100,
			File:     rel,
		})
	}

	for name, raw := range req.Workflows {
		fn := filepath.Base(strings.TrimSpace(name))
		if fn == "" || fn == "." {
			continue
		}
		if !strings.HasSuffix(strings.ToLower(fn), ".json") {
			fn += ".json"
		}
		full := filepath.Join(destDir, "workflows", fn)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return "", Manifest{}, err
		}
		if err := os.WriteFile(full, raw, 0o644); err != nil {
			return "", Manifest{}, err
		}
	}

	for name, md := range req.Experts {
		fn := filepath.Base(strings.TrimSpace(name))
		if fn == "" || fn == "." {
			continue
		}
		if !strings.HasSuffix(strings.ToLower(fn), ".md") {
			fn += ".md"
		}
		full := filepath.Join(destDir, "experts", fn)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return "", Manifest{}, err
		}
		if err := os.WriteFile(full, []byte(md), 0o644); err != nil {
			return "", Manifest{}, err
		}
	}

	for skillRef, md := range req.Skills {
		cleanRef := filepath.Base(strings.TrimSpace(skillRef))
		if cleanRef == "" || cleanRef == "." {
			continue
		}
		full := filepath.Join(destDir, "skills", cleanRef, "SKILL.md")
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return "", Manifest{}, err
		}
		if err := os.WriteFile(full, []byte(md), 0o644); err != nil {
			return "", Manifest{}, err
		}
	}

	for _, app := range req.Apps {
		decl := app.Decl
		appName := strings.TrimSpace(decl.Name)
		if appName == "" {
			continue
		}
		if strings.TrimSpace(app.SourceBundleDir) != "" {
			relBundle := filepath.ToSlash(filepath.Join("apps", filepath.Base(appName)))
			dstBundle := filepath.Join(destDir, filepath.FromSlash(relBundle))
			if err := copyPackTree(app.SourceBundleDir, dstBundle); err == nil {
				decl.BundleDir = relBundle
			}
		}
		m.Apps = append(m.Apps, decl)
	}

	rawManifest, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", Manifest{}, err
	}
	rawManifest = append(rawManifest, '\n')
	if err := os.WriteFile(filepath.Join(destDir, ManifestFileName), rawManifest, 0o644); err != nil {
		return "", Manifest{}, err
	}

	readme := fmt.Sprintf("# %s\n\n%s\n\n导出自 AgentGo 扩展打包器（`%s`）。\n", req.Name, req.Description, req.ID)
	_ = os.WriteFile(filepath.Join(destDir, "README.md"), []byte(readme), 0o644)

	validated, err := LoadManifest(destDir)
	if err != nil {
		return "", Manifest{}, err
	}
	if err := scanExportedPack(destDir); err != nil {
		_ = os.RemoveAll(destDir)
		return "", Manifest{}, fmt.Errorf("扩展包泄漏与敏感内容安全扫描未通过: %w", err)
	}
	return destDir, validated, nil
}

func scanExportedPack(dir string) error {
	g := evolution.NewGuard()
	g.ForbidVerdictMarkers()
	g.Forbid(
		"credential or private key material",
		"BEGIN PRIVATE KEY",
		"BEGIN OPENSSH PRIVATE KEY",
		"BEGIN RSA PRIVATE KEY",
		"PRIVATE KEY-----",
		"AWS_SECRET_ACCESS_KEY",
	)
	return g.ScanDir(dir)
}
