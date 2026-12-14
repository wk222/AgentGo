package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

// Config is what logq.json can set. A command-line flag beats the file, the file beats the default.
type Config struct {
	Top    int    `json:"top"`
	Format string `json:"format"`
}

// DefaultConfig is used when there is no config file.
func DefaultConfig() Config {
	return Config{Top: 3, Format: "text"}
}

// ValidateFormat accepts the output formats logq knows.
func ValidateFormat(format string) error {
	switch format {
	case "text", "json":
		return nil
	}
	return fmt.Errorf("unknown format %q (want text or json)", format)
}

// LoadConfig reads the config file at path over the defaults. A missing file is fine unless required is set (the
// user named it with -config); an unknown key or bad JSON is an error, so a typo does not go unnoticed.
func LoadConfig(path string, required bool) (Config, error) {
	cfg := DefaultConfig()
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !required {
			return cfg, nil
		}
		return cfg, fmt.Errorf("config: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("config %s: %w", path, err)
	}
	if err := ValidateFormat(cfg.Format); err != nil {
		return cfg, fmt.Errorf("config %s: %w", path, err)
	}
	return cfg, nil
}
