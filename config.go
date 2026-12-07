package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type AppConfig struct {
	ProfileDir       string   `json:"profileDir"`
	Theme            string   `json:"theme"`
	Accent           string   `json:"accent"`
	Density          string   `json:"density"`
	FontSize         int      `json:"fontSize"`
	AlwaysOnTop      bool     `json:"alwaysOnTop"`
	SoundEnabled     bool     `json:"soundEnabled"`
	AlertTypes       []string `json:"alertTypes"`
	AutoCheckUpdates bool     `json:"autoCheckUpdates"`
}

func defaultConfig() AppConfig {
	return AppConfig{
		ProfileDir:       "",
		Theme:            "midnight",
		Accent:           "#5b9cf6",
		Density:          "comfortable",
		FontSize:         14,
		AlwaysOnTop:      false,
		SoundEnabled:     true,
		AlertTypes:       []string{},
		AutoCheckUpdates: true,
	}
}

func configFilePath() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "om-receiver", "config.json")
}

func loadConfig() AppConfig {
	cfg := defaultConfig()
	data, err := os.ReadFile(configFilePath())
	if err != nil {
		return cfg
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return defaultConfig()
	}
	if cfg.Theme == "" {
		cfg.Theme = "midnight"
	}
	if cfg.Accent == "" {
		cfg.Accent = "#5b9cf6"
	}
	if cfg.Density == "" {
		cfg.Density = "comfortable"
	}
	if cfg.FontSize < 11 || cfg.FontSize > 22 {
		cfg.FontSize = 14
	}
	if cfg.AlertTypes == nil {
		cfg.AlertTypes = []string{}
	}
	return cfg
}

func saveConfigFile(cfg AppConfig) error {
	p := configFilePath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o644)
}
