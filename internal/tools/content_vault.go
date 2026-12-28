package tools

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"agentgo/internal/contentvault"

	"github.com/cloudwego/eino/components/tool/utils"
)

// vaults keeps one content vault per data directory, shared by the sealing
// tool and every consumer (channel send, extensions): a receipt minted anywhere
// must resolve everywhere in the same process.
var vaults sync.Map // dataDir -> *contentvault.Vault

func vaultFor(dataDir string) (*contentvault.Vault, error) {
	if v, ok := vaults.Load(dataDir); ok {
		return v.(*contentvault.Vault), nil
	}
	v, err := contentvault.New(dataDir + "/contentvault")
	if err != nil {
		return nil, err
	}
	actual, _ := vaults.LoadOrStore(dataDir, v)
	return actual.(*contentvault.Vault), nil
}

type contentVaultInput struct {
	Action  string `json:"action" jsonschema:"required,description='seal' pins text and mints a receipt reference; 'peek' shows what a receipt pins"`
	Text    string `json:"text,omitempty" jsonschema:"description=For seal: the exact text to pin"`
	Receipt string `json:"receipt,omitempty" jsonschema:"description=For peek: the cref: reference to inspect"`
}

type contentVaultOutput struct {
	Success bool   `json:"success"`
	Receipt string `json:"receipt,omitempty"`
	Text    string `json:"text,omitempty"`
	Message string `json:"message,omitempty"`
}

// RegisterContentVaultTool wires the sealing primitive. What sealing proves:
// the bytes are pinned and retrievable by reference, immune to re-transcription
// drift. What it does not prove: that anyone vetted them — minter-bound
// consumers (extensions, vetted flows) are how review becomes mandatory, and
// they mint under their own minter, not this one.
func RegisterContentVaultTool(r *Registry, dataDir string) error {
	v, err := vaultFor(dataDir)
	if err != nil {
		return err
	}
	t, err := utils.InferTool("content_vault",
		"Pin exact text and mint a content-addressed receipt (cref:vault:<hash>), or inspect what a receipt pins. "+
			"Use it for long exact content — tables, formatted reports, code — that must survive being handed to another "+
			"tool byte-identical: pass the receipt instead of re-copying the text. Sealing pins bytes; it is not a review.",
		func(ctx context.Context, in contentVaultInput) (contentVaultOutput, error) {
			switch strings.TrimSpace(in.Action) {
			case "seal":
				ref, err := v.Mint(ctx, "vault", in.Text)
				if err != nil {
					return contentVaultOutput{Message: err.Error()}, nil
				}
				return contentVaultOutput{Success: true, Receipt: ref,
					Message: fmt.Sprintf("已封存（%d 字符）。消费工具带 receipt=%s 即可取回原文，不必再抄一遍。", len([]rune(in.Text)), ref)}, nil
			case "peek":
				text, err := v.Resolve(ctx, in.Receipt)
				if err != nil {
					return contentVaultOutput{Message: err.Error()}, nil
				}
				return contentVaultOutput{Success: true, Text: text}, nil
			}
			return contentVaultOutput{Message: "action 只能是 seal 或 peek"}, nil
		})
	if err != nil {
		return err
	}
	r.AddTool(t)
	return nil
}
