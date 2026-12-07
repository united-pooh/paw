package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// discoveryEndpointFingerprint identifies a provider's discovery target so a
// live result is only applied while the provider still points at the same
// endpoint and format.
func discoveryEndpointFingerprint(provider Provider) string {
	if provider.Discovery == nil {
		return ""
	}
	resolved, err := discoveryURL(provider.Endpoint, provider.Discovery.Path)
	if err != nil {
		return ""
	}
	request, err := http.NewRequest(http.MethodGet, resolved, nil)
	if err != nil {
		return ""
	}
	normalizedURL, ok := normalizedDiscoveryFingerprintURL(request.URL)
	if !ok {
		return ""
	}
	fingerprintInput := struct {
		URL    string `json:"url"`
		Format string `json:"format"`
	}{
		URL:    normalizedURL,
		Format: strings.ToLower(strings.TrimSpace(provider.Discovery.Format)),
	}
	raw, _ := json.Marshal(fingerprintInput)
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func normalizedDiscoveryFingerprintURL(parsed *url.URL) (string, bool) {
	if parsed == nil || parsed.User != nil || parsed.Opaque != "" {
		return "", false
	}
	scheme := strings.ToLower(parsed.Scheme)
	hostname := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if (scheme != "http" && scheme != "https") || hostname == "" {
		return "", false
	}

	port := parsed.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	host := hostname
	if port != "" {
		host = net.JoinHostPort(hostname, port)
	} else if strings.Contains(hostname, ":") {
		host = "[" + hostname + "]"
	}

	// EscapedPath returns RawPath when it is a valid spelling of Path. Do not
	// clean or decode it: repeated/trailing slashes, dot segments, and escape
	// spelling all affect the exact request target when redirects are disabled.
	return scheme + "://" + host + parsed.EscapedPath(), true
}
