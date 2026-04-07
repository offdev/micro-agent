package core

import "context"

// PermissionView is a stub for Claude's getToolPermissionContext snapshot (allowed tools,
// policy flags, etc.). QueryLoopHooks.BeforeModelCall receives this view; BeforeToolExecution
// on Agent remains the enforcement point for each invocation.
type PermissionView struct{}

// QueryLoopHooks groups optional post/pre model behaviors. Zero value is all no-ops.
type QueryLoopHooks struct {
	BeforeModelCall func(ctx context.Context, view *PermissionView) error

	PostSampling func(ctx context.Context, resp *Response) error

	RunStopHooks func(ctx context.Context) error

	ContinueTokenBudget func(ctx context.Context) (continueLoop bool, err error)
}

func (h QueryLoopHooks) beforeModel(ctx context.Context) error {
	if h.BeforeModelCall == nil {
		return nil
	}
	return h.BeforeModelCall(ctx, &PermissionView{})
}

func (h QueryLoopHooks) postSampling(ctx context.Context, resp *Response) error {
	if h.PostSampling == nil {
		return nil
	}
	return h.PostSampling(ctx, resp)
}

func (h QueryLoopHooks) stopHooks(ctx context.Context) error {
	if h.RunStopHooks == nil {
		return nil
	}
	return h.RunStopHooks(ctx)
}

func (h QueryLoopHooks) tokenBudget(ctx context.Context) (bool, error) {
	if h.ContinueTokenBudget == nil {
		return false, nil
	}
	return h.ContinueTokenBudget(ctx)
}
