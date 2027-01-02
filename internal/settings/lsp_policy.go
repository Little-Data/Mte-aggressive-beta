package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"

	"mte/internal/pathutil"
)

// LSPPolicy records per-project silenced prompts and explicitly disabled
// project roots outside project directories. Execution trust itself is
// controlled solely by WorkspaceTrustPolicy.
type LSPPolicy struct {
	Ignored  []string `json:"ignored,omitempty"`
	Disabled []string `json:"disabled,omitempty"`
}

func (p LSPPolicy) Clone() LSPPolicy {
	return LSPPolicy{
		Ignored:  slices.Clone(p.Ignored),
		Disabled: slices.Clone(p.Disabled),
	}
}

func (p LSPPolicy) IsDisabled(root string) bool {
	return containsRoot(p.Disabled, root)
}

func (p LSPPolicy) IsIgnored(root string) bool {
	return containsRoot(p.Ignored, root)
}

func (p LSPPolicy) Excludes(root string) bool {
	return p.IsDisabled(root) || p.IsIgnored(root)
}

// Enable clears any disabled or ignored state for root.
func (p *LSPPolicy) Enable(root string) bool {
	if root == "" {
		return false
	}
	changed := false
	if removeRoot(&p.Disabled, root) {
		changed = true
	}
	if removeRoot(&p.Ignored, root) {
		changed = true
	}
	return changed
}

// Ignore silences automatic prompts and auto-start for root.
func (p *LSPPolicy) Ignore(root string) bool {
	if root == "" || p.Excludes(root) {
		return false
	}
	p.Ignored = append(p.Ignored, filepath.Clean(root))
	return true
}

// Disable stops LSP for root and prevents auto-start until explicitly re-enabled.
func (p *LSPPolicy) Disable(root string) bool {
	if root == "" {
		return false
	}
	changed := false
	if removeRoot(&p.Ignored, root) {
		changed = true
	}
	if !p.IsDisabled(root) {
		p.Disabled = append(p.Disabled, filepath.Clean(root))
		changed = true
	}
	return changed
}

func containsRoot(list []string, root string) bool {
	if root == "" {
		return false
	}
	for _, entry := range list {
		if pathutil.Same(entry, root) {
			return true
		}
	}
	return false
}

func removeRoot(list *[]string, root string) bool {
	if root == "" || len(*list) == 0 {
		return false
	}
	before := len(*list)
	*list = slices.DeleteFunc(*list, func(entry string) bool {
		return pathutil.Same(entry, root)
	})
	return len(*list) != before
}

func (s Store) LoadLSPPolicy() (LSPPolicy, error) {
	if s.Dir == "" {
		return LSPPolicy{}, nil
	}
	data, err := readData(filepath.Join(s.Dir, "lsp-policy.json"))
	if os.IsNotExist(err) {
		return LSPPolicy{}, nil
	}
	if err != nil {
		return LSPPolicy{}, err
	}
	var policy LSPPolicy
	if err := json.Unmarshal(data, &policy); err != nil {
		return LSPPolicy{}, err
	}
	return policy, nil
}

func (s Store) SaveLSPPolicy(policy LSPPolicy) error {
	if s.Dir == "" {
		return os.ErrInvalid
	}
	return writeJSON(filepath.Join(s.Dir, "lsp-policy.json"), policy)
}
