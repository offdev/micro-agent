package core

import "context"

func prepareAPIMessages(_ context.Context, _ *queryLoopParams, msgs []Message) ([]Message, error) {
	msgs, err := getMessagesAfterCompactBoundary(msgs)
	if err != nil {
		return nil, err
	}
	msgs = applyToolResultBudget(msgs)
	msgs = historySnip(msgs)
	msgs, err = microcompact(msgs)
	if err != nil {
		return nil, err
	}
	return contextCollapseProjection(msgs)
}

func getMessagesAfterCompactBoundary(msgs []Message) ([]Message, error) {
	return msgs, nil
}

func applyToolResultBudget(msgs []Message) []Message {
	return msgs
}

func historySnip(msgs []Message) []Message {
	return msgs
}

func microcompact(msgs []Message) ([]Message, error) {
	return msgs, nil
}

func contextCollapseProjection(msgs []Message) ([]Message, error) {
	return msgs, nil
}

func checkPreAPITokenBlock(_ context.Context, _ *queryLoopParams, _ []Message) (*Response, bool) {
	return nil, false
}
