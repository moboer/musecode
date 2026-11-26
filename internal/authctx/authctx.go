// Package authctx carries the authenticated identity. TenantID is ONLY
// ever populated from a validated session/token, never from request params.
package authctx

import "context"

type Scope string

const (
	ScopeAll       Scope = "all"
	ScopeDeptBelow Scope = "dept_below"
	ScopeDept      Scope = "dept"
	ScopeSelf      Scope = "self"
)

type Context struct {
	UserID   string
	TenantID string
	DeptID   string
	Scope    Scope
	Token    string
}

type key struct{}

func With(ctx context.Context, ac Context) context.Context {
	return context.WithValue(ctx, key{}, ac)
}

func From(ctx context.Context) (Context, bool) {
	v, ok := ctx.Value(key{}).(Context)
	return v, ok
}
