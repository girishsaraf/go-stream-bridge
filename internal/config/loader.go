package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Validator is implemented by every configuration type loaded from disk.
type Validator interface {
	Validate() error
}

// Load reads, expands environment references in, parses, and validates a JSON
// configuration file.
func Load[T Validator](path string) (T, error) {
	var cfg T

	data, err := readExpanded(path)
	if err != nil {
		return cfg, err
	}

	if err := decode(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %q: %w", path, err)
	}

	if err := cfg.Validate(); err != nil {
		return cfg, fmt.Errorf("validate config %q: %w", path, err)
	}

	return cfg, nil
}

// LoadOptional behaves like Load but returns defaults when the file does not
// exist. Fields present in the file override the supplied defaults.
func LoadOptional[T Validator](path string, defaults T) (T, error) {
	data, err := readExpanded(path)
	if errors.Is(err, fs.ErrNotExist) {
		if validateErr := defaults.Validate(); validateErr != nil {
			return defaults, fmt.Errorf("validate default config: %w", validateErr)
		}
		return defaults, nil
	}
	if err != nil {
		return defaults, err
	}

	cfg := defaults
	if err := decode(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %q: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return cfg, fmt.Errorf("validate config %q: %w", path, err)
	}
	return cfg, nil
}

func decode[T any](data []byte, target *T) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(target); err != nil {
		return err
	}

	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return errors.New("multiple JSON values are not allowed")
		}
		return err
	}
	return nil
}

// LoadBridge loads optional bridge.json runtime tuning from dir.
func LoadBridge(dir string) (Bridge, error) {
	return LoadOptional(File(dir, "bridge.json"), DefaultBridge())
}

// File returns the path to a named configuration file inside dir.
func File(dir, name string) string {
	return filepath.Join(dir, name)
}

func readExpanded(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}
	expanded, err := ExpandEnv(data)
	if err != nil {
		return nil, fmt.Errorf("expand config %q: %w", path, err)
	}
	return expanded, nil
}
