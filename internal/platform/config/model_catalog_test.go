package config

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestBuildEffectiveCatalogManualOverridesDiscovered(t *testing.T) {
	stream := false
	document := Document{
		Providers: map[string]Provider{"local": {Discovery: &DiscoveryConfig{Enabled: boolPointer(true)}}},
		Models: map[string]Model{
			"custom-id": {
				Provider: "local", Name: "chat-model", Adapter: AdapterDeepSeek,
				ContextWindow: 128000, Stream: &stream,
			},
		},
	}
	discovered := map[string][]DiscoveredModel{
		"local": {{ProviderID: "local", Name: "chat-model"}, {ProviderID: "local", Name: "other"}},
	}

	catalog, stats := buildEffectiveCatalog(document, discovered, "")

	if len(catalog) != 2 || stats.Merged != 2 {
		t.Fatalf("catalog=%#v stats=%#v", catalog, stats)
	}
	got := catalog["custom-id"]
	if got.Source != ModelSourceConfigured || got.Model.Adapter != AdapterDeepSeek || got.Model.ContextWindow != 128000 {
		t.Fatalf("manual override lost: %#v", got)
	}
	if got.Model.Stream == nil || *got.Model.Stream {
		t.Fatalf("manual stream override lost: %#v", got.Model.Stream)
	}
}

func TestBuildEffectiveCatalogSameNameDifferentProvidersDoNotConflict(t *testing.T) {
	document := Document{
		Providers: map[string]Provider{
			"first":  {Discovery: &DiscoveryConfig{Enabled: boolPointer(true)}},
			"second": {Discovery: &DiscoveryConfig{Enabled: boolPointer(true)}},
		},
		Models: map[string]Model{},
	}
	discovered := map[string][]DiscoveredModel{
		"first":  {{ProviderID: "first", Name: "shared"}},
		"second": {{ProviderID: "second", Name: "shared"}},
	}

	catalog, stats := buildEffectiveCatalog(document, discovered, "")

	if stats.Merged != 2 {
		t.Fatalf("catalog=%#v stats=%#v", catalog, stats)
	}
	for _, id := range []string{"first/shared", "second/shared"} {
		if got, ok := catalog[id]; !ok || got.Model.Provider+"/"+got.Model.Name != id {
			t.Fatalf("catalog[%q]=%#v present=%v", id, got, ok)
		}
	}
}

func TestBuildEffectiveCatalogStableIDCollisionAppendsHash(t *testing.T) {
	document := Document{
		Providers: map[string]Provider{
			"local": {Discovery: &DiscoveryConfig{Enabled: boolPointer(true)}},
			"other": {},
		},
		Models: map[string]Model{
			"local/chat": {Provider: "other", Name: "manual"},
		},
	}
	discovered := map[string][]DiscoveredModel{
		"local": {{ProviderID: "local", Name: "chat"}},
	}

	catalog, _ := buildEffectiveCatalog(document, discovered, "")

	hash := sha256.Sum256([]byte("local\x00chat"))
	id := fmt.Sprintf("local/chat~%x", hash[:4])
	got, ok := catalog[id]
	if !ok {
		t.Fatalf("catalog=%#v, missing collision ID %q", catalog, id)
	}
	if got.Source != ModelSourceDiscovered || got.Model.Provider != "local" || got.Model.Name != "chat" {
		t.Fatalf("discovered collision entry=%#v", got)
	}
	if manual := catalog["local/chat"]; manual.Source != ModelSourceConfigured || manual.Model.Provider != "other" {
		t.Fatalf("manual collision entry=%#v", manual)
	}
}

func TestBuildEffectiveCatalogIgnoresDiscoveryUnlessResolvedEnabled(t *testing.T) {
	disabled := false
	document := Document{
		Providers: map[string]Provider{
			"absent":      {},
			"unspecified": {Discovery: &DiscoveryConfig{Path: "models"}},
			"disabled":    {Discovery: &DiscoveryConfig{Enabled: &disabled}},
		},
		Models: map[string]Model{
			"configured-absent":      {Provider: "absent", Name: "configured"},
			"configured-unspecified": {Provider: "unspecified", Name: "configured"},
			"configured-disabled":    {Provider: "disabled", Name: "configured"},
		},
	}
	discovered := map[string][]DiscoveredModel{
		"absent":      {{ProviderID: "absent", Name: "retained"}},
		"unspecified": {{ProviderID: "unspecified", Name: "retained"}},
		"disabled":    {{ProviderID: "disabled", Name: "retained"}},
	}

	catalog, stats := buildEffectiveCatalog(document, discovered, "")

	if len(catalog) != len(document.Models) || stats.Merged != len(document.Models) {
		t.Fatalf("catalog=%#v stats=%#v", catalog, stats)
	}
	if stats.Discovered != 0 || stats.Filtered != 0 {
		t.Fatalf("disabled discovery affected stats: %#v", stats)
	}
	for id := range document.Models {
		if got, ok := catalog[id]; !ok || got.Source != ModelSourceConfigured {
			t.Fatalf("configured model %q lost: %#v present=%v", id, got, ok)
		}
	}
}

func TestBuildEffectiveCatalogPreservesConfiguredAliases(t *testing.T) {
	document := Document{
		ActiveModel: "alias-z",
		Providers: map[string]Provider{
			"local": {Discovery: &DiscoveryConfig{Enabled: boolPointer(true)}},
		},
		Models: map[string]Model{
			"alias-a": {Provider: "local", Name: "chat", Adapter: AdapterGPT},
			"alias-z": {Provider: "local", Name: "chat", Adapter: AdapterDeepSeek, ContextWindow: 128000},
		},
	}
	discovered := map[string][]DiscoveredModel{
		"local": {{ProviderID: "local", Name: "chat"}},
	}

	catalog, stats := buildEffectiveCatalog(document, discovered, "")

	if len(catalog) != 2 || stats.Merged != 2 {
		t.Fatalf("catalog=%#v stats=%#v", catalog, stats)
	}
	if _, exists := catalog["local/chat"]; exists {
		t.Fatalf("discovered-only duplicate was retained: %#v", catalog["local/chat"])
	}
	for _, id := range []string{"alias-a", document.ActiveModel} {
		if got, ok := catalog[id]; !ok || got.Source != ModelSourceConfigured {
			t.Fatalf("configured alias %q lost: %#v present=%v", id, got, ok)
		}
	}
	active := catalog[document.ActiveModel]
	if active.Model.Adapter != AdapterDeepSeek || active.Model.ContextWindow != 128000 {
		t.Fatalf("active alias metadata changed: %#v", active)
	}
}

func TestFilterDiscoveredModelsIncludeRestoresAndExcludeWins(t *testing.T) {
	cfg := DiscoveryConfig{Include: []string{"text-embedding-*"}, Exclude: []string{"*-private"}}
	got, filtered := filterDiscoveredModels([]string{"text-embedding-3", "text-embedding-private", "chat"}, cfg)
	if !slices.Equal([]string{"text-embedding-3"}, got) {
		t.Fatalf("models=%v", got)
	}
	if filtered != 2 {
		t.Fatalf("filtered=%d", filtered)
	}
}

func TestFilterDiscoveredModelsRejectsUnsafeRawNamesBeforeTrimAndDedup(t *testing.T) {
	oversized := strings.Repeat("界", 171)
	if len(oversized) <= 512 {
		t.Fatalf("oversized test name is only %d bytes", len(oversized))
	}
	paddedOverlong := " " + strings.Repeat("x", 512) + " "
	if len(paddedOverlong) <= 512 || len(strings.TrimSpace(paddedOverlong)) > 512 {
		t.Fatalf("padded overlong test name lengths = raw %d trimmed %d", len(paddedOverlong), len(strings.TrimSpace(paddedOverlong)))
	}
	unicodeName := "模型/聊天-β"
	got, filtered := filterDiscoveredModels([]string{
		"bad\x1bmodel",
		"\nchat-model",
		oversized,
		"bad\x1bmodel",
		paddedOverlong,
		"   ",
		unicodeName,
	}, DiscoveryConfig{})
	if !slices.Equal([]string{unicodeName}, got) {
		t.Fatalf("models=%q", got)
	}
	if filtered != 6 {
		t.Fatalf("filtered=%d want=6", filtered)
	}
}

func TestBuildEffectiveCatalogTrimsProviderIDsWithoutChangingDocumentIdentity(t *testing.T) {
	const providerKey = " local "
	document := Document{
		Providers: map[string]Provider{
			providerKey: {Discovery: &DiscoveryConfig{Enabled: boolPointer(true)}},
		},
		Models: map[string]Model{
			"manual-alias": {Provider: providerKey, Name: "manual"},
		},
	}
	discovered := map[string][]DiscoveredModel{
		providerKey: {
			{ProviderID: "local", Name: "manual"},
			{ProviderID: " local ", Name: "chat"},
		},
	}

	catalog, stats := buildEffectiveCatalog(document, discovered, "")

	if len(catalog) != 2 || stats.Discovered != 2 || stats.Filtered != 0 || stats.Merged != 2 {
		t.Fatalf("catalog=%#v stats=%#v", catalog, stats)
	}
	if _, exists := catalog["local/manual"]; exists {
		t.Fatalf("exact configured identity did not suppress discovery: %#v", catalog["local/manual"])
	}
	discoveredChat, ok := catalog["local/chat"]
	if !ok {
		t.Fatalf("catalog=%#v, missing normalized base ID", catalog)
	}
	if discoveredChat.Source != ModelSourceDiscovered || discoveredChat.Model.Provider != providerKey || discoveredChat.Model.Name != "chat" {
		t.Fatalf("discovered model lost exact provider identity: %#v", discoveredChat)
	}

	occupied := map[string]CatalogModel{
		"local/chat": {Model: Model{Provider: "local", Name: "chat"}},
	}
	hash := sha256.Sum256([]byte("local\x00chat"))
	wantCollisionID := fmt.Sprintf("local/chat~%x", hash[:4])
	if got := stableDiscoveredModelID(providerKey, "chat", occupied); got != wantCollisionID {
		t.Fatalf("trim-equivalent identity collision ID=%q want=%q", got, wantCollisionID)
	}
}

func TestDiscoveryConfigPathPresenceSurvivesJSONCCloneMergeAndRoundTrip(t *testing.T) {
	explicitRaw := []byte(`{
		// Explicit empty path retains the provider endpoint path.
		"schemaVersion": 2,
		"providers": {
			"openai": {
				"preset": "openai",
				"endpoint": "https://example.com/v1",
				"discovery": {"path": "",},
			},
		},
		"models": {},
	}`)
	explicit, _, err := parseAndValidateGlobal(explicitRaw, "config.jsonc")
	if err != nil {
		t.Fatal(err)
	}
	explicitDiscovery := explicit.Providers["openai"].Discovery
	if explicitDiscovery == nil || !explicitDiscovery.PathSet || explicitDiscovery.Path != "" {
		t.Fatalf("explicit JSON path presence = %#v", explicitDiscovery)
	}
	cloned := cloneProvider(explicit.Providers["openai"])
	if cloned.Discovery == nil || !cloned.Discovery.PathSet || cloned.Discovery.Path != "" {
		t.Fatalf("clone lost explicit empty path: %#v", cloned.Discovery)
	}
	resolved := mergePreset("openai", explicit.Providers["openai"])
	if resolved.Discovery == nil || !resolved.Discovery.PathSet || resolved.Discovery.Path != "" {
		t.Fatalf("explicit empty path did not override preset: %#v", resolved.Discovery)
	}
	if got, err := discoveryURL(resolved.Endpoint, resolved.Discovery.Path); err != nil || got != "https://example.com/v1" {
		t.Fatalf("explicit empty discovery URL = %q, err=%v", got, err)
	}
	roundTrip, err := json.Marshal(explicitDiscovery)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(roundTrip), `"path":""`) {
		t.Fatalf("explicit empty path was omitted: %s", roundTrip)
	}
	var decoded DiscoveryConfig
	if err := json.Unmarshal(roundTrip, &decoded); err != nil {
		t.Fatal(err)
	}
	if !decoded.PathSet || decoded.Path != "" {
		t.Fatalf("round trip lost explicit empty path: %#v", decoded)
	}

	omittedRaw := []byte(`{
		"schemaVersion": 2,
		"providers": {
			"openai": {
				"preset": "openai",
				"endpoint": "https://example.com/v1",
				"discovery": {"enabled": true},
			}
		},
		"models": {}
	}`)
	omitted, _, err := parseAndValidateGlobal(omittedRaw, "config.jsonc")
	if err != nil {
		t.Fatal(err)
	}
	omittedDiscovery := omitted.Providers["openai"].Discovery
	if omittedDiscovery == nil || omittedDiscovery.PathSet {
		t.Fatalf("omitted JSON path acquired presence: %#v", omittedDiscovery)
	}
	resolved = mergePreset("openai", omitted.Providers["openai"])
	if resolved.Discovery == nil || !resolved.Discovery.PathSet || resolved.Discovery.Path != "models" {
		t.Fatalf("omitted path did not inherit preset: %#v", resolved.Discovery)
	}
	roundTrip, err = json.Marshal(omittedDiscovery)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(roundTrip), `"path"`) {
		t.Fatalf("omitted path was serialized: %s", roundTrip)
	}

	programmatic := cloneDiscoveryConfig(&DiscoveryConfig{Path: "custom-models"})
	if programmatic == nil || !programmatic.PathSet {
		t.Fatalf("nonempty programmatic path did not count as present: %#v", programmatic)
	}
	preset := BuiltinPresets()["openai"].Provider.Discovery
	if preset == nil || !preset.PathSet || preset.Path != "models" {
		t.Fatalf("preset path did not count as present: %#v", preset)
	}
}

func TestMergePresetDiscoveryDefaultsAndExplicitDisable(t *testing.T) {
	resolved := mergePreset("openai", Provider{})
	if resolved.Discovery == nil || resolved.Discovery.Enabled == nil || !*resolved.Discovery.Enabled {
		t.Fatalf("openai discovery=%#v", resolved.Discovery)
	}
	if resolved.Discovery.Path != "models" || resolved.Discovery.Format != DiscoveryFormatOpenAIList {
		t.Fatalf("openai discovery=%#v", resolved.Discovery)
	}

	disabled := false
	resolved = mergePreset("openai", Provider{Discovery: &DiscoveryConfig{Enabled: &disabled, Exclude: []string{"preview-*"}}})
	if resolved.Discovery == nil || resolved.Discovery.Enabled == nil || *resolved.Discovery.Enabled {
		t.Fatalf("explicit disable lost: %#v", resolved.Discovery)
	}
	if resolved.Discovery.Path != "models" || resolved.Discovery.Format != DiscoveryFormatOpenAIList || !slices.Equal(resolved.Discovery.Exclude, []string{"preview-*"}) {
		t.Fatalf("field merge failed: %#v", resolved.Discovery)
	}

	ollama := mergePreset("ollama", Provider{})
	if ollama.Discovery == nil || ollama.Discovery.Path != "/api/tags" || ollama.Discovery.Format != DiscoveryFormatOllamaTags {
		t.Fatalf("ollama discovery=%#v", ollama.Discovery)
	}
}

func TestMergePresetPreservesNilAndExplicitEmptyDiscoveryFilters(t *testing.T) {
	resolved := mergePreset("openai", Provider{Discovery: &DiscoveryConfig{Include: []string{}, Exclude: nil}})
	if resolved.Discovery == nil || resolved.Discovery.Include == nil || len(resolved.Discovery.Include) != 0 {
		t.Fatalf("explicitly empty include was lost: %#v", resolved.Discovery)
	}
	if resolved.Discovery.Exclude != nil {
		t.Fatalf("nil exclude became non-nil: %#v", resolved.Discovery.Exclude)
	}

	resolved = mergePreset("openai", Provider{Discovery: &DiscoveryConfig{Include: nil, Exclude: []string{}}})
	if resolved.Discovery == nil || resolved.Discovery.Exclude == nil || len(resolved.Discovery.Exclude) != 0 {
		t.Fatalf("explicitly empty exclude was lost: %#v", resolved.Discovery)
	}
	if resolved.Discovery.Include != nil {
		t.Fatalf("nil include became non-nil: %#v", resolved.Discovery.Include)
	}
}

func TestValidateProviderDiscovery(t *testing.T) {
	enabled := true
	valid := DiscoveryConfig{
		Enabled: &enabled, Path: "models", Format: DiscoveryFormatOpenAIList,
		TimeoutSeconds: 3, Include: []string{"org/*"}, Exclude: []string{"*-private"},
	}
	if err := validateDiscoveryConfig("local", valid); err != nil {
		t.Fatalf("valid discovery: %v", err)
	}

	tests := []struct {
		name string
		cfg  DiscoveryConfig
		want string
	}{
		{name: "format", cfg: DiscoveryConfig{Format: "xml"}, want: "format is unsupported"},
		{name: "mode", cfg: DiscoveryConfig{Mode: "mirror"}, want: "mode is unsupported"},
		{name: "negative timeout", cfg: DiscoveryConfig{TimeoutSeconds: -1}, want: "between 1 and 10"},
		{name: "large timeout", cfg: DiscoveryConfig{TimeoutSeconds: 11}, want: "between 1 and 10"},
		{name: "absolute URL", cfg: DiscoveryConfig{Path: "https://evil.invalid/models"}, want: "same-origin path"},
		{name: "network path", cfg: DiscoveryConfig{Path: "//evil.invalid/models"}, want: "same-origin path"},
		{name: "query", cfg: DiscoveryConfig{Path: "models?token=no"}, want: "query or fragment"},
		{name: "parent segment", cfg: DiscoveryConfig{Path: "models/../secrets"}, want: "parent path segment"},
		{name: "glob", cfg: DiscoveryConfig{Include: []string{"[broken"}}, want: "syntax error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateDiscoveryConfig("local", tt.cfg)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error=%v want substring %q", err, tt.want)
			}
		})
	}
}

func TestValidateDocumentRejectsCanonicalAPIPathTransportMismatch(t *testing.T) {
	provider := func(transport, apiPath string) Document {
		return Document{
			SchemaVersion: SchemaVersion,
			Providers: map[string]Provider{
				"local": {
					Transport: transport,
					Endpoint:  "http://127.0.0.1:1234/v1",
					APIPath:   apiPath,
				},
			},
			Models: map[string]Model{},
		}
	}

	tests := []struct {
		name      string
		transport string
		apiPath   string
		want      string
	}{
		{name: "Responses with Chat Completions path", transport: TransportOpenAIResponses, apiPath: "/chat/completions", want: "/responses"},
		{name: "Chat Completions with Responses path", transport: TransportOpenAICompatible, apiPath: "/responses", want: "/chat/completions"},
		{name: "Anthropic with Responses path", transport: TransportAnthropicCompatible, apiPath: "/responses", want: "/messages"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validateDocument(provider(tt.transport, tt.apiPath), "config.jsonc")
			if err == nil || !strings.Contains(err.Error(), "apiPath") || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error=%v want apiPath conflict with expected path %q", err, tt.want)
			}
		})
	}

	valid := []struct {
		name      string
		transport string
		apiPath   string
	}{
		{name: "empty path uses transport default", transport: TransportOpenAIResponses},
		{name: "matching canonical path", transport: TransportOpenAICompatible, apiPath: "/chat/completions"},
		{name: "custom gateway path", transport: TransportOpenAIResponses, apiPath: "/gateway/generate"},
	}
	for _, tt := range valid {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := validateDocument(provider(tt.transport, tt.apiPath), "config.jsonc"); err != nil {
				t.Fatalf("valid transport/path rejected: %v", err)
			}
		})
	}
}

func TestValidateDocumentRejectsUnsafeProviderHeaders(t *testing.T) {
	documentWithHeaders := func(headers map[string]string) Document {
		return Document{
			SchemaVersion: SchemaVersion,
			Providers: map[string]Provider{
				"local": {Transport: TransportOpenAICompatible, Endpoint: "http://127.0.0.1:1234/v1", Headers: headers},
			},
			Models: map[string]Model{},
		}
	}
	if _, err := validateDocument(documentWithHeaders(map[string]string{"X-Trace": "trace-value"}), "config.jsonc"); err != nil {
		t.Fatalf("valid headers: %v", err)
	}

	tests := []struct {
		name    string
		headers map[string]string
		want    string
	}{
		{name: "case insensitive duplicate", headers: map[string]string{"X-Trace": "one", "x-trace": "two"}, want: "duplicate header name"},
		{name: "leading whitespace", headers: map[string]string{" X-Trace": "value"}, want: "leading or trailing whitespace"},
		{name: "trailing whitespace", headers: map[string]string{"X-Trace ": "value"}, want: "leading or trailing whitespace"},
		{name: "invalid token character", headers: map[string]string{"X@Trace": "value"}, want: "invalid token"},
		{name: "carriage return value", headers: map[string]string{"X-Trace": "safe\rsecret"}, want: "invalid value"},
		{name: "line feed value", headers: map[string]string{"X-Trace": "safe\nsecret"}, want: "invalid value"},
		{name: "protected header", headers: map[string]string{"Authorization": "Bearer secret"}, want: "protected"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validateDocument(documentWithHeaders(tt.headers), "config.jsonc")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error=%v want substring %q", err, tt.want)
			}
			if strings.ContainsAny(err.Error(), "\r\n") {
				t.Fatalf("unsafe validation error=%q", err)
			}
		})
	}
}

func TestValidateDocumentProviderHeaderErrorsAreDeterministic(t *testing.T) {
	document := Document{
		SchemaVersion: SchemaVersion,
		Providers: map[string]Provider{
			"local": {
				Transport: TransportOpenAICompatible,
				Endpoint:  "http://127.0.0.1:1234/v1",
				Headers: map[string]string{
					"Z@Invalid": "value",
					"A@Invalid": "value",
					"X-Trace":   "safe\nsecret",
				},
			},
		},
		Models: map[string]Model{},
	}
	var want string
	for range 100 {
		_, err := validateDocument(document, "config.jsonc")
		if err == nil {
			t.Fatal("unsafe headers were accepted")
		}
		if want == "" {
			want = err.Error()
			continue
		}
		if err.Error() != want {
			t.Fatalf("nondeterministic errors: first=%q current=%q", want, err)
		}
	}
}

func TestParseAndValidateGlobalDiscoverySchema(t *testing.T) {
	valid := []byte(`{"schemaVersion":2,"providers":{"local":{"transport":"openai-compatible","endpoint":"http://127.0.0.1:1234/v1","discovery":{"enabled":true,"path":"models","format":"openai-list","timeoutSeconds":3,"include":["org/*"],"exclude":[]}}},"models":{}}`)
	if _, _, err := parseAndValidateGlobal(valid, "config.jsonc"); err != nil {
		t.Fatalf("valid schema: %v", err)
	}
	invalid := []byte(`{"schemaVersion":2,"providers":{"local":{"transport":"openai-compatible","endpoint":"http://127.0.0.1:1234/v1","discovery":{"unknown":true}}},"models":{}}`)
	if _, _, err := parseAndValidateGlobal(invalid, "config.jsonc"); err == nil {
		t.Fatal("unknown discovery property was accepted")
	}
}

func TestCloneProviderPreservesNilAndExplicitEmptyDiscoveryFilters(t *testing.T) {
	tests := []struct {
		name     string
		include  []string
		exclude  []string
		wantIncl bool
		wantExcl bool
	}{
		{name: "nil", include: nil, exclude: nil},
		{name: "empty include", include: []string{}, exclude: nil, wantIncl: true},
		{name: "empty exclude", include: nil, exclude: []string{}, wantExcl: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cloned := cloneProvider(Provider{Discovery: &DiscoveryConfig{Include: tt.include, Exclude: tt.exclude}})
			if got := cloned.Discovery.Include != nil; got != tt.wantIncl {
				t.Fatalf("include non-nil=%v want=%v (%#v)", got, tt.wantIncl, cloned.Discovery.Include)
			}
			if got := cloned.Discovery.Exclude != nil; got != tt.wantExcl {
				t.Fatalf("exclude non-nil=%v want=%v (%#v)", got, tt.wantExcl, cloned.Discovery.Exclude)
			}
		})
	}
}

func TestSnapshotClonePreservesNilAndExplicitEmptyDiscoveryFilters(t *testing.T) {
	snapshot := Snapshot{Document: Document{Providers: map[string]Provider{
		"empty-include": {Discovery: &DiscoveryConfig{Include: []string{}, Exclude: nil}},
		"empty-exclude": {Discovery: &DiscoveryConfig{Include: nil, Exclude: []string{}}},
	}}}

	cloned := snapshot.Clone()
	include := cloned.Document.Providers["empty-include"].Discovery
	if include.Include == nil || include.Exclude != nil {
		t.Fatalf("include clone lost nil/empty distinction: %#v", include)
	}
	exclude := cloned.Document.Providers["empty-exclude"].Discovery
	if exclude.Include != nil || exclude.Exclude == nil {
		t.Fatalf("exclude clone lost nil/empty distinction: %#v", exclude)
	}
}

func TestSnapshotCloneDeepCopiesEffectiveCatalogAndDiscoveryConfig(t *testing.T) {
	enabled := true
	stream := false
	attemptedAt := time.Unix(10, 20).UTC()
	snapshot := Snapshot{
		Document: Document{
			Providers: map[string]Provider{"local": {Discovery: &DiscoveryConfig{Enabled: &enabled, Include: []string{"a*"}, Exclude: []string{"b*"}}}},
			Models:    map[string]Model{},
		},
		EffectiveModels: map[string]CatalogModel{
			"local/chat": {ID: "local/chat", Source: ModelSourceDiscovered, Model: Model{Provider: "local", Name: "chat", Stream: &stream, Parameters: map[string]any{"nested": map[string]any{"value": true}}}},
		},
		Discovery: DiscoveryStatus{Attempted: true, AttemptedAt: attemptedAt},
	}

	clone := snapshot.Clone()
	*clone.Document.Providers["local"].Discovery.Enabled = false
	clone.Document.Providers["local"].Discovery.Include[0] = "changed"
	item := clone.EffectiveModels["local/chat"]
	*item.Model.Stream = true
	item.Model.Parameters["nested"].(map[string]any)["value"] = false
	clone.EffectiveModels["local/chat"] = item

	originalDiscovery := snapshot.Document.Providers["local"].Discovery
	if !*originalDiscovery.Enabled || originalDiscovery.Include[0] != "a*" {
		t.Fatalf("provider discovery was aliased: %#v", originalDiscovery)
	}
	original := snapshot.EffectiveModels["local/chat"].Model
	if *original.Stream || original.Parameters["nested"].(map[string]any)["value"] != true {
		t.Fatalf("catalog model was aliased: %#v", original)
	}
	if clone.Discovery.AttemptedAt != attemptedAt || snapshot.Discovery.AttemptedAt != attemptedAt {
		t.Fatalf("discovery time changed: clone=%v original=%v", clone.Discovery.AttemptedAt, snapshot.Discovery.AttemptedAt)
	}
}

func TestEnsureSchemaUpdatesChangedContentAndSkipsMatchingContent(t *testing.T) {
	root := t.TempDir()
	paths := Paths{Schemas: filepath.Join(root, "schemas"), Schema: filepath.Join(root, "schemas", "config-v2.schema.json")}
	if err := os.MkdirAll(paths.Schemas, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.Schema, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ensureSchema(paths); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(paths.Schema)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, SchemaBytes()) {
		t.Fatal("changed schema was not updated")
	}
	info, err := os.Stat(paths.Schema)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("updated schema mode=%v", info.Mode().Perm())
	}

	if err := os.Chmod(paths.Schema, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ensureSchema(paths); err != nil {
		t.Fatal(err)
	}
	info, err = os.Stat(paths.Schema)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("matching schema was unexpectedly rewritten: mode=%v", info.Mode().Perm())
	}
}

func TestBuildEffectiveCatalogReplaceSupersedesManualWithMetadata(t *testing.T) {
	enabled := true
	stream := false
	document := Document{
		Providers: map[string]Provider{
			"local": {Discovery: &DiscoveryConfig{Enabled: &enabled, Mode: DiscoveryModeReplace}},
		},
		Models: map[string]Model{
			"manual-chat": {
				Provider: "local", Name: "chat-model",
				Adapter: AdapterDeepSeek, ContextWindow: 128000, Stream: &stream,
				Capabilities: Capabilities{Vision: boolPointer(true)},
				Parameters:   map[string]any{"reasoning": map[string]any{"effort": "max"}},
			},
			"manual-retired": {Provider: "local", Name: "retired-model"},
		},
	}
	discovered := map[string][]DiscoveredModel{
		"local": {{ProviderID: "local", Name: "chat-model"}, {ProviderID: "local", Name: "fresh-model"}},
	}

	catalog, stats := buildEffectiveCatalog(document, discovered, "")

	if len(catalog) != 2 || stats.Merged != 2 {
		t.Fatalf("catalog=%#v stats=%#v", catalog, stats)
	}
	if _, ok := catalog["manual-chat"]; ok {
		t.Fatalf("manual model retained in replace mode: %#v", catalog["manual-chat"])
	}
	if _, ok := catalog["manual-retired"]; ok {
		t.Fatalf("retired manual model retained in replace mode: %#v", catalog["manual-retired"])
	}
	chat, ok := catalog["local/chat-model"]
	if !ok {
		t.Fatalf("catalog=%#v, missing discovered chat-model", catalog)
	}
	if chat.Source != ModelSourceDiscovered {
		t.Fatalf("chat-model source=%v want discovered", chat.Source)
	}
	if chat.Model.Adapter != AdapterDeepSeek || chat.Model.ContextWindow != 128000 {
		t.Fatalf("metadata not inherited: %#v", chat.Model)
	}
	if chat.Model.Stream == nil || *chat.Model.Stream {
		t.Fatalf("stream not inherited: %#v", chat.Model.Stream)
	}
	if chat.Model.Capabilities.Vision == nil || !*chat.Model.Capabilities.Vision {
		t.Fatalf("capabilities not inherited: %#v", chat.Model.Capabilities)
	}
	if chat.Model.Parameters == nil {
		t.Fatalf("parameters not inherited: %#v", chat.Model.Parameters)
	}
	if fresh, ok := catalog["local/fresh-model"]; !ok || fresh.Source != ModelSourceDiscovered {
		t.Fatalf("fresh-model=%#v present=%v", fresh, ok)
	}
}

func TestBuildEffectiveCatalogReplaceFallsBackToManualWhenNoDiscovery(t *testing.T) {
	enabled := true
	document := Document{
		Providers: map[string]Provider{
			"local": {Discovery: &DiscoveryConfig{Enabled: &enabled, Mode: DiscoveryModeReplace}},
		},
		Models: map[string]Model{
			"manual-chat": {Provider: "local", Name: "chat-model"},
		},
	}

	for _, discovered := range []map[string][]DiscoveredModel{
		{},
		{"local": {}},
	} {
		catalog, _ := buildEffectiveCatalog(document, discovered, "")
		got, ok := catalog["manual-chat"]
		if !ok || got.Source != ModelSourceConfigured {
			t.Fatalf("manual fallback lost for discovered=%#v: %#v present=%v", discovered, got, ok)
		}
	}
}

func TestBuildEffectiveCatalogReplaceFilteredEmptySupersedesManual(t *testing.T) {
	enabled := true
	document := Document{
		Providers: map[string]Provider{
			"local": {Discovery: &DiscoveryConfig{Enabled: &enabled, Mode: DiscoveryModeReplace, Include: []string{"nothing-*"}}},
		},
		Models: map[string]Model{
			"manual-chat": {Provider: "local", Name: "chat-model"},
		},
	}
	discovered := map[string][]DiscoveredModel{
		"local": {{ProviderID: "local", Name: "chat-model"}},
	}

	catalog, stats := buildEffectiveCatalog(document, discovered, "")

	if len(catalog) != 0 || stats.Merged != 0 {
		t.Fatalf("replace with fully filtered discovery should supersede manual: catalog=%#v stats=%#v", catalog, stats)
	}
	if stats.Discovered != 1 || stats.Filtered != 1 {
		t.Fatalf("stats=%#v", stats)
	}
}

func TestDiscoveryConfigModeRoundTripAndValidation(t *testing.T) {
	raw := []byte(`{"schemaVersion":2,"providers":{"local":{"transport":"openai-compatible","endpoint":"http://127.0.0.1:1234/v1","discovery":{"enabled":true,"mode":"replace"}}},"models":{}}`)
	doc, _, err := parseAndValidateGlobal(raw, "config.jsonc")
	if err != nil {
		t.Fatal(err)
	}
	discovery := doc.Providers["local"].Discovery
	if discovery == nil || discovery.Mode != DiscoveryModeReplace {
		t.Fatalf("mode=%#v", discovery)
	}
	roundTrip, err := json.Marshal(discovery)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(roundTrip), `"mode":"replace"`) {
		t.Fatalf("mode omitted: %s", roundTrip)
	}

	invalid := []byte(`{"schemaVersion":2,"providers":{"local":{"transport":"openai-compatible","endpoint":"http://127.0.0.1:1234/v1","discovery":{"enabled":true,"mode":"mirror"}}},"models":{}}`)
	if _, _, err := parseAndValidateGlobal(invalid, "config.jsonc"); err == nil {
		t.Fatal("unsupported discovery mode was accepted")
	}
}

func TestMergePresetDiscoveryModeDefaultsAndOverrides(t *testing.T) {
	resolved := mergePreset("openai", Provider{})
	if resolved.Discovery == nil || resolved.Discovery.Mode != "" {
		t.Fatalf("openai discovery mode default=%#v", resolved.Discovery)
	}

	resolved = mergePreset("openai", Provider{Discovery: &DiscoveryConfig{Mode: DiscoveryModeReplace}})
	if resolved.Discovery == nil || resolved.Discovery.Mode != DiscoveryModeReplace {
		t.Fatalf("mode override lost: %#v", resolved.Discovery)
	}
	if resolved.Discovery.Path != "models" || resolved.Discovery.Format != DiscoveryFormatOpenAIList {
		t.Fatalf("preset fields lost during mode override: %#v", resolved.Discovery)
	}
}

func TestBuildEffectiveCatalogHidesManualModelsMissingUpstream(t *testing.T) {
	document := Document{
		Providers: map[string]Provider{
			"live":    {Discovery: &DiscoveryConfig{Enabled: boolPointer(true), Mode: DiscoveryModeMerge}},
			"offline": {Discovery: &DiscoveryConfig{Enabled: boolPointer(true), Mode: DiscoveryModeMerge}},
		},
		Models: map[string]Model{
			"live/current": {Provider: "live", Name: "current", ContextWindow: 64000},
			"live/expired": {Provider: "live", Name: "expired"},
			"live/using":   {Provider: "live", Name: "using-but-gone"},
			"offline/kept": {Provider: "offline", Name: "kept"},
		},
	}
	discovered := map[string][]DiscoveredModel{
		"live": {{ProviderID: "live", Name: "current"}, {ProviderID: "live", Name: "new"}},
	}

	catalog, stats := buildEffectiveCatalog(document, discovered, "live/using")

	if _, ok := catalog["live/expired"]; ok {
		t.Fatalf("manual model missing upstream stayed visible: %#v", catalog)
	}
	if got := catalog["live/current"]; got.Source != ModelSourceConfigured || got.Model.ContextWindow != 64000 || got.Stale {
		t.Fatalf("manual model still served upstream changed: %#v", got)
	}
	if got, ok := catalog["live/using"]; !ok || !got.Stale {
		t.Fatalf("active model missing upstream must stay selectable and be marked stale: %#v", got)
	}
	if _, ok := catalog["offline/kept"]; !ok {
		t.Fatalf("provider without a live result must keep manual models: %#v", catalog)
	}
	if _, ok := catalog["live/new"]; !ok {
		t.Fatalf("discovered model missing: %#v", catalog)
	}
	if stats.Stale != 1 {
		t.Fatalf("stale count = %d, want 1", stats.Stale)
	}
}
