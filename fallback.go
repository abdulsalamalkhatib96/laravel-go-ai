package ai

import (
	"context"
	"errors"
)

// GenerateWithFallback tries one operator-approved alternative after an
// explicit overload rejection. It cannot replay tools, streams or lost calls.
func (c *Client) GenerateWithFallback(ctx context.Context, primary, alternate ModelRef, r Request, approve func(context.Context, ModelRef, ModelRef) bool) (Response, error) {
	if len(r.Tools) != 0 || primary == alternate || approve == nil {
		return Response{}, ErrInvalid
	}
	for _, m := range r.Messages {
		for _, p := range m.Parts {
			if p.Call != nil || p.Result != nil {
				return Response{}, ErrInvalid
			}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	out, e := c.Generate(ctx, primary, r)
	var f *Failure
	if errors.Is(e, ErrAmbiguous) || !errors.As(e, &f) || len(out.Parts) > 0 || f.Kind != ErrRateLimit && f.Kind != ErrTransient || !approve(ctx, primary, alternate) {
		return out, e
	}
	return c.Generate(ctx, alternate, r)
}
