package model

import (
	"context"
	"errors"
	"net"
	"net/url"
	"testing"
)

func TestRequestErrorRetryLooksInsideURLError(t *testing.T) {
	ctx := context.Background()
	badScheme := &url.Error{Op: "Post", URL: "/responses", Err: errors.New(`unsupported protocol scheme ""`)}
	if isRetryableRequestError(ctx, badScheme) {
		t.Fatal("a request that can never be sent must not be retried")
	}
	refused := &url.Error{Op: "Post", URL: "https://example.invalid", Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}}
	if !isRetryableRequestError(ctx, refused) {
		t.Fatal("transport failures must stay retryable")
	}
}
