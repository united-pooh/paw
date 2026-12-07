package config

import (
	"regexp"
	"strings"
	"testing"
)

func TestModelDiscoveryEndpointFingerprintHashesResolvedURL(t *testing.T) {
	base := Provider{
		Endpoint: "https://example.com/v1",
		Discovery: &DiscoveryConfig{
			Path:   "models",
			Format: DiscoveryFormatOpenAIList,
		},
	}
	baseFingerprint := discoveryEndpointFingerprint(base)
	if !validFingerprintForTest(baseFingerprint) {
		t.Fatalf("fingerprint=%q", baseFingerprint)
	}

	equivalent := base
	equivalent.Endpoint = "HTTPS://EXAMPLE.COM:443?token=secret#fragment"
	equivalent.Discovery = &DiscoveryConfig{
		Enabled:        boolPointer(false),
		Path:           "v1/models",
		Format:         DiscoveryFormatOpenAIList,
		TimeoutSeconds: 10,
		Include:        []string{"one-*"},
		Exclude:        []string{"two-*"},
	}
	equivalent.APIPath = "/responses"
	equivalent.Auth = Auth{Credential: "credential-secret", Env: []string{"API_KEY"}}
	equivalent.Headers = map[string]string{"Authorization": "Bearer secret", "Cookie": "session=secret"}
	equivalent.Body = map[string]any{"api_key": "body-secret"}
	equivalent.TimeoutSeconds = 99
	equivalent.Retries = intPointer(5)
	equivalent.Stream = boolPointer(false)
	if got := discoveryEndpointFingerprint(equivalent); got != baseFingerprint {
		t.Fatalf("equivalent resolved URL changed fingerprint: got=%q want=%q", got, baseFingerprint)
	}

	changedFormat := base
	changedFormat.Discovery = &DiscoveryConfig{Path: "models", Format: DiscoveryFormatOllamaTags}
	if got := discoveryEndpointFingerprint(changedFormat); got == baseFingerprint {
		t.Fatalf("format did not change fingerprint: %q", got)
	}
}

func TestModelDiscoveryEndpointFingerprintPreservesRequestPathSemantics(t *testing.T) {
	tests := []struct {
		name  string
		left  string
		right string
	}{
		{name: "trailing slash", left: "models", right: "models/"},
		{name: "repeated slash", left: "models/list", right: "models//list"},
		{name: "dot segment", left: "models/list", right: "models/./list"},
		{name: "escaped path spelling", left: "models/list", right: "models/%6cist"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			provider := Provider{Endpoint: "https://example.com/v1", Discovery: &DiscoveryConfig{Path: tt.left, Format: DiscoveryFormatOpenAIList}}
			left := discoveryEndpointFingerprint(provider)
			provider.Discovery = &DiscoveryConfig{Path: tt.right, Format: DiscoveryFormatOpenAIList}
			right := discoveryEndpointFingerprint(provider)
			if !validFingerprintForTest(left) || !validFingerprintForTest(right) {
				t.Fatalf("left=%q right=%q", left, right)
			}
			if left == right {
				t.Fatalf("distinct request paths collided: %q and %q => %q", tt.left, tt.right, left)
			}
		})
	}
}

func TestModelDiscoveryEndpointFingerprintRejectsInvalidDiscoveryURLs(t *testing.T) {
	tests := []struct {
		name     string
		provider Provider
	}{
		{name: "missing discovery config", provider: Provider{Endpoint: "https://example.com/v1"}},
		{name: "invalid endpoint", provider: Provider{Endpoint: "://bad", Discovery: &DiscoveryConfig{Path: "models", Format: DiscoveryFormatOpenAIList}}},
		{name: "endpoint userinfo", provider: Provider{Endpoint: "https://user:password@example.com/v1", Discovery: &DiscoveryConfig{Path: "models", Format: DiscoveryFormatOpenAIList}}},
		{name: "invalid endpoint port", provider: Provider{Endpoint: "https://example.com:bad/v1", Discovery: &DiscoveryConfig{Path: "models", Format: DiscoveryFormatOpenAIList}}},
		{name: "invalid discovery path", provider: Provider{Endpoint: "https://example.com/v1", Discovery: &DiscoveryConfig{Path: "models/../secret", Format: DiscoveryFormatOpenAIList}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := discoveryEndpointFingerprint(tt.provider); got != "" {
				t.Fatalf("invalid discovery URL produced reusable fingerprint %q", got)
			}
		})
	}
}

func testDiscoveryFingerprint(hexCharacter string) string {
	return "sha256:" + strings.Repeat(hexCharacter, 64)
}

func validFingerprintForTest(fingerprint string) bool {
	return regexp.MustCompile(`^sha256:[0-9a-f]{64}$`).MatchString(fingerprint)
}
