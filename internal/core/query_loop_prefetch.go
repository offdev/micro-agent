package core

import "context"

type memoryPrefetchHandle struct{}

func (memoryPrefetchHandle) dispose() {}

func startMemoryPrefetchStub(_ context.Context, _ *queryLoopParams) memoryPrefetchHandle {
	return memoryPrefetchHandle{}
}

type skillPrefetchHandle struct{}

func startSkillPrefetchStub(_ context.Context, _ *queryLoopParams) skillPrefetchHandle {
	return skillPrefetchHandle{}
}

func consumePrefetches(_ memoryPrefetchHandle, _ skillPrefetchHandle, _ *queryLoopParams, _ *Conversation) {}
