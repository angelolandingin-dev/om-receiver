package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type LocalState struct {
	Starred     map[string]bool   `json:"starred"`
	PinnedConv  []string          `json:"pinnedConv"`
	MutedConv   []string          `json:"mutedConv"`
	Drafts      map[string]string `json:"drafts"`
	UserPresets []PresetMessage   `json:"userPresets"`
}

func defaultLocalState() LocalState {
	return LocalState{
		Starred:     make(map[string]bool),
		PinnedConv:  []string{},
		MutedConv:   []string{},
		Drafts:      make(map[string]string),
		UserPresets: []PresetMessage{},
	}
}

func localStatePath() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "om-receiver", "local_state.json")
}

func loadLocalState() LocalState {
	st := defaultLocalState()
	data, err := os.ReadFile(localStatePath())
	if err != nil {
		return st
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return defaultLocalState()
	}
	if st.Starred == nil {
		st.Starred = make(map[string]bool)
	}
	if st.PinnedConv == nil {
		st.PinnedConv = []string{}
	}
	if st.MutedConv == nil {
		st.MutedConv = []string{}
	}
	if st.Drafts == nil {
		st.Drafts = make(map[string]string)
	}
	if st.UserPresets == nil {
		st.UserPresets = []PresetMessage{}
	}
	return st
}

func saveLocalState(st LocalState) error {
	p := localStatePath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o644)
}
