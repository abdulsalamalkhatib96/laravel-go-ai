// Package laravel registers an application-owned AI client.
package laravel

import (
	"context"
	ai "github.com/abdulsalamalkhatib96/laravel-go-ai"
	framework "go.laravel.com"
)

type Package struct{ Client *ai.Client }

func (p Package) Register(r *framework.Registrar) error {
	if p.Client == nil {
		return ai.ErrInvalid
	}
	r.Services(p.Client)
	return nil
}

// From requires a Laravel application scope with Package installed.
func From(ctx context.Context) *ai.Client { return framework.ServicesOf[*ai.Client](ctx) }
