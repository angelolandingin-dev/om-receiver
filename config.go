package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type AppConfig struct {
	ServerHost       string   `json:"serverHost"`
	ServerPort       int      `json:"serverPort"`
	Username         string   `json:"username"`
	SavedPassword    string   `json:"savedPassword"`
	RememberLogin    bool     `json:"rememberLogin"`
	ProfileDir       string   `json:"profileDir"`
	Theme            string   `json:"theme"`
	Accent           string   `json:"accent"`
	ChatStyle        string   `json:"chatStyle"`
	Density          string   `json:"density"`
	FontSize         int      `json:"fontSize"`
	AlwaysOnTop      bool     `json:"alwaysOnTop"`
	SoundEnabled     bool     `json:"soundEnabled"`
	ShowInlineImages bool     `json:"showInlineImages"`
	AlertTypes       []string `json:"alertTypes"`
	StarredKeys      []string `json:"starredKeys"`
	AutoCheckUpdates bool     `json:"autoCheckUpdates"`
}

func defaultConfig() AppConfig {
	return AppConfig{
		ServerHost:       "",
		ServerPort:       14121,
		Username:         "",
		SavedPassword:    "",
		RememberLogin:    true,
		ProfileDir:       "",
		Theme:            "obsidian",
		Accent:           "#638cff",
		ChatStyle:        "bubbles",
		Density:          "comfortable",
		FontSize:         14,
		AlwaysOnTop:      false,
		SoundEnabled:     true,
		ShowInlineImages: true,
		AlertTypes:       []string{},
		StarredKeys:      []string{},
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

func normalizeTheme(t string) string {
	switch t {
	case "obsidian", "warm", "midnight", "light":
		return t
	default:
		return "obsidian"
	}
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
	cfg.Theme = normalizeTheme(cfg.Theme)
	if cfg.ServerPort <= 0 {
		cfg.ServerPort = 14121
	}
	if cfg.Accent == "" {
		cfg.Accent = "#638cff"
	}
	if cfg.ChatStyle != "bubbles" && cfg.ChatStyle != "thread" {
		cfg.ChatStyle = "bubbles"
	}
	if cfg.Density != "compact" && cfg.Density != "comfortable" {
		cfg.Density = "comfortable"
	}
	if cfg.FontSize < 12 || cfg.FontSize > 18 {
		cfg.FontSize = 14
	}
	if cfg.AlertTypes == nil {
		cfg.AlertTypes = []string{}
	}
	if cfg.StarredKeys == nil {
		cfg.StarredKeys = []string{}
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
