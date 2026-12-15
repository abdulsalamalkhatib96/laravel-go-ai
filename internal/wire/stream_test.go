package wire

import (
	ai "github.com/abdulsalamalkhatib96/laravel-go-ai"
	"io"
	"net/http"
	"strings"
	"testing"
)

func FuzzSSE(f *testing.F) {
	f.Add("data: hi\n\n")
	f.Add("data: hi\r\ndata: there\r\n\r\n")
	f.Fuzz(func(t *testing.T, b string) {
		s := SSE(t.Context(), &http.Response{Body: io.NopCloser(strings.NewReader(b))}, func(v string) ([]ai.Event, error) { return []ai.Event{{Kind: ai.TextDelta, Text: v}}, nil })
		defer s.Close()
		for i := 0; i <= len(b); i++ {
			if _, e := s.Recv(); e != nil {
				return
			}
		}
		t.Fatal("no progress")
	})
}
