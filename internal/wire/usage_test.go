package wire

import (
	"context"
	"errors"
	ai "github.com/abdulsalamalkhatib96/laravel-go-ai"
	"strings"
	"testing"
)

func TestAmbiguousRejections(t *testing.T) {
	failure := &ai.Failure{Kind: ai.ErrRateLimit, Status: 429}
	for _, body := range []string{`{"error":{"message":"busy","usage":{"input_tokens":3}}}`, `{"choices":[]}`, `{"error":{"message":"busy"},"error":{"message":"busy"}}`, `{"type":"error","error":{"message":"busy"},"content":[]}`, "{", strings.Repeat("x", 65537)} {
		e := rejected(t.Context(), strings.NewReader(body), failure)
		if !errors.Is(e, ai.ErrAmbiguous) || !errors.Is(e, ai.ErrRateLimit) {
			t.Error("unsafe retry", e)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	e := rejected(ctx, strings.NewReader(""), failure)
	if !errors.Is(e, context.Canceled) || !errors.Is(e, ai.ErrAmbiguous) || !errors.Is(e, ai.ErrRateLimit) {
		t.Error("lost cause", e)
	}
}
