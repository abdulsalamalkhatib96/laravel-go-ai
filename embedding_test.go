package ai_test

import (
	"context"
	"errors"
	ai "github.com/abdulsalamalkhatib96/laravel-go-ai"
	"github.com/abdulsalamalkhatib96/laravel-go-ai/aitest"
	"math"
	"testing"
)

type vectorProvider struct {
	*aitest.Scripted
	value float32
}

func (p vectorProvider) Embed(context.Context, ai.EmbeddingRequest) (ai.EmbeddingResponse, error) {
	return ai.EmbeddingResponse{Vectors: [][]float32{{1, p.value}}}, nil
}
func TestRejectNonFiniteVectors(t *testing.T) {
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		p := vectorProvider{&aitest.Scripted{Caps: ai.Capabilities{Embeddings: true}}, float32(v)}
		c, err := ai.New(ai.Config{}, ai.ProviderRegistration{Name: model.Provider, Provider: p})
		if err != nil {
			t.Fatal(err)
		}
		out, err := c.Embed(t.Context(), model, ai.EmbeddingRequest{Input: []string{"fixture"}})
		if !errors.Is(err, ai.ErrProvider) || len(out.Vectors) > 0 {
			t.Errorf("invalid embedding accepted: %v", err)
		}
	}
}
