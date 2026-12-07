package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

// model-recents.json maps a provider key to the catalog ID last activated
// under it, so /model can preselect that model when the provider is reopened.

func readModelRecents(path string) (map[string]string, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read model recents %s: %w", path, err)
	}
	recents := map[string]string{}
	if err := json.Unmarshal(raw, &recents); err != nil {
		return nil, fmt.Errorf("decode model recents %s: %w", path, err)
	}
	return recents, nil
}

func recordModelRecent(path, provider, modelID string) error {
	provider = strings.TrimSpace(provider)
	modelID = strings.TrimSpace(modelID)
	if strings.TrimSpace(path) == "" || provider == "" || modelID == "" {
		return nil
	}
	recents, err := readModelRecents(path)
	if err != nil {
		// A corrupt file only loses earlier preferences; start over.
		recents = map[string]string{}
	}
	if recents[provider] == modelID {
		return nil
	}
	recents[provider] = modelID
	raw, err := json.MarshalIndent(recents, "", "  ")
	if err != nil {
		return fmt.Errorf("encode model recents: %w", err)
	}
	return atomicWriteFile(path, append(raw, '\n'), 0o600)
}
