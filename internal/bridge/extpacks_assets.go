package bridge

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"strings"

	"agentgo/internal/apps"
	"agentgo/internal/extpack"
	"agentgo/internal/workflow"
)

// An Extension Pack's workflows and inner apps are copied into the shared stores, tagged with the
// pack that owns them and a fingerprint of the content that was copied. The fingerprint is what
// tells an untouched copy (the pack may upgrade or remove it) from one the user has edited (the
// pack leaves it alone).
const (
	extpackSourceKey = "source"
	extpackPackIDKey = "pack_id"
	extpackShaKey    = "pack_sha"
)

func sha256Hex(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// workflowFingerprint covers what a person edits in a workflow: everything but its bookkeeping.
func workflowFingerprint(def workflow.Definition) string {
	def.Meta, def.CreatedAt = nil, 0
	return sha256Hex(def)
}

// appFingerprint covers what a pack declares for an app; Enabled is the person's own switch.
func appFingerprint(a apps.InnerApp) string {
	return sha256Hex(struct {
		Description, Kind, WorkflowID, SystemPrompt, BundlePath string
		Exports                                                 []string
	}{a.Description, a.Kind, a.WorkflowID, a.SystemPrompt, a.BundlePath, append([]string(nil), a.Exports...)})
}

func metaString(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// mirrorPackWorkflow copies one packaged workflow into the store unless a person's own workflow, or
// their edit of an earlier copy, is already there.
func mirrorPackWorkflow(store *workflow.Store, rw extpack.ResolvedWorkflow) {
	var def workflow.Definition
	if err := json.Unmarshal(rw.RawJSON, &def); err != nil {
		log.Printf("[extpacks] workflow %s: %v", rw.FilePath, err)
		return
	}
	if def.ID == "" || def.Name == "" {
		return
	}
	fp := workflowFingerprint(def)
	existing, err := store.Get(def.ID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		log.Printf("[extpacks] read workflow %s: %v", def.ID, err)
		return
	default:
		if metaString(existing.Meta, extpackSourceKey) != "extpack" || metaString(existing.Meta, extpackPackIDKey) != rw.PackID {
			log.Printf("[extpacks] workflow %s already exists and is not owned by pack %s; kept", def.ID, rw.PackID)
			return
		}
		copied := metaString(existing.Meta, extpackShaKey)
		if copied == "" {
			copied = fp
		}
		if workflowFingerprint(existing) != copied {
			log.Printf("[extpacks] workflow %s was edited; pack %s does not overwrite it", def.ID, rw.PackID)
			return
		}
		if copied == fp && metaString(existing.Meta, extpackShaKey) == fp {
			return
		}
	}
	if def.Meta == nil {
		def.Meta = map[string]any{}
	}
	def.Meta[extpackSourceKey] = "extpack"
	def.Meta[extpackPackIDKey] = rw.PackID
	def.Meta[extpackShaKey] = fp
	if err := store.Save(def); err != nil {
		log.Printf("[extpacks] save workflow %s: %v", def.ID, err)
	}
}

// mirrorPackApp is mirrorPackWorkflow for inner apps, which are keyed by name.
func mirrorPackApp(ctx context.Context, store *apps.Store, ra extpack.ResolvedApp) {
	name := strings.TrimSpace(ra.Decl.Name)
	if name == "" {
		return
	}
	kind := strings.TrimSpace(ra.Decl.Kind)
	if kind == "" {
		switch {
		case ra.BundlePath != "":
			kind = "ui"
		case ra.Decl.WorkflowID != "":
			kind = "workflow"
		default:
			kind = "agent"
		}
	}
	app := apps.InnerApp{
		ID:           "ext-" + ra.PackID + "-" + name,
		Name:         name,
		Description:  ra.Decl.Description,
		Kind:         kind,
		WorkflowID:   ra.Decl.WorkflowID,
		SystemPrompt: ra.Decl.SystemPrompt,
		BundlePath:   ra.BundlePath,
		Exports:      ra.Decl.Exports,
		Enabled:      true,
	}
	fp := appFingerprint(app)
	existing, err := store.GetByName(ctx, name)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		log.Printf("[extpacks] read app %s: %v", name, err)
		return
	default:
		if existing.Metadata[extpackSourceKey] != "extpack" || existing.Metadata[extpackPackIDKey] != ra.PackID {
			log.Printf("[extpacks] app %s already exists and is not owned by pack %s; kept", name, ra.PackID)
			return
		}
		copied := existing.Metadata[extpackShaKey]
		if copied == "" {
			copied = fp
		}
		if appFingerprint(existing) != copied {
			log.Printf("[extpacks] app %s was edited; pack %s does not overwrite it", name, ra.PackID)
			return
		}
		if copied == fp && existing.Metadata[extpackShaKey] == fp {
			return
		}
		app.ID, app.Enabled, app.CreatedAt = existing.ID, existing.Enabled, existing.CreatedAt
	}
	app.Metadata = map[string]string{extpackSourceKey: "extpack", extpackPackIDKey: ra.PackID, extpackShaKey: fp}
	if err := store.Upsert(ctx, app); err != nil {
		log.Printf("[extpacks] upsert app %s: %v", name, err)
	}
}

// releasePackAssets runs when a pack is uninstalled: its untouched workflow and app copies are
// removed, and any the user edited become the user's own.
func releasePackAssets(ctx context.Context, wf *workflow.Store, st *apps.Store, packID string) {
	if wf != nil {
		defs, err := wf.List()
		if err != nil {
			log.Printf("[extpacks] list workflows: %v", err)
		}
		for _, listed := range defs {
			if metaString(listed.Meta, extpackSourceKey) != "extpack" || metaString(listed.Meta, extpackPackIDKey) != packID {
				continue
			}
			def, err := wf.Get(listed.ID)
			if err != nil {
				continue
			}
			if workflowFingerprint(def) == metaString(def.Meta, extpackShaKey) {
				err = wf.Delete(def.ID)
			} else {
				delete(def.Meta, extpackSourceKey)
				delete(def.Meta, extpackPackIDKey)
				delete(def.Meta, extpackShaKey)
				err = wf.Save(def)
			}
			if err != nil {
				log.Printf("[extpacks] release workflow %s: %v", def.ID, err)
			}
		}
	}
	if st != nil {
		list, err := st.List(ctx, 100000)
		if err != nil {
			log.Printf("[extpacks] list apps: %v", err)
		}
		for _, a := range list {
			if a.Metadata[extpackSourceKey] != "extpack" || a.Metadata[extpackPackIDKey] != packID {
				continue
			}
			if appFingerprint(a) == a.Metadata[extpackShaKey] {
				err = st.Delete(ctx, a.ID)
			} else {
				delete(a.Metadata, extpackSourceKey)
				delete(a.Metadata, extpackPackIDKey)
				delete(a.Metadata, extpackShaKey)
				err = st.Upsert(ctx, a)
			}
			if err != nil {
				log.Printf("[extpacks] release app %s: %v", a.Name, err)
			}
		}
	}
}
