package core

import "context"

func reactiveRecoverNoTools(_ context.Context, _ *queryLoopParams, _ *Response) (recovered bool, err error) {
	return false, nil
}

func withholdRecoverableError(_ error) bool {
	return false
}

func escalateMaxOutputTokens(_ context.Context, _ *queryLoopParams, _ *Response) error {
	return nil
}
