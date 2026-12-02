package model

import (
	"testing"

	"github.com/songquanpeng/one-api/common/config"
)

func TestRetrySafetyCacheSelectionExcludesAndDegrades(t *testing.T) {
	previousMemoryCacheEnabled := config.MemoryCacheEnabled
	config.MemoryCacheEnabled = true
	defer func() {
		config.MemoryCacheEnabled = previousMemoryCacheEnabled
		channelSyncLock.Lock()
		group2model2channels = nil
		channelSyncLock.Unlock()
	}()

	channelSyncLock.Lock()
	group2model2channels = map[string]map[string][]*Channel{
		"default": {
			"gpt-4": {
				{Id: 1, Priority: retrySafetyPriorityPtr(10)},
				{Id: 2, Priority: retrySafetyPriorityPtr(5)},
			},
		},
	}
	channelSyncLock.Unlock()

	channel, err := CacheGetRandomSatisfiedChannel("default", "gpt-4", false, 1)
	if err != nil {
		t.Fatal(err)
	}
	if channel.Id != 2 {
		t.Fatalf("expected channel 2 after top tier was exhausted, got %d", channel.Id)
	}
}

func retrySafetyPriorityPtr(value int64) *int64 {
	return &value
}

func TestRetrySafetyCandidateExcludesFailedChannel(t *testing.T) {
	candidates := []channelCandidate{
		{ChannelId: 1, Priority: 10},
		{ChannelId: 2, Priority: 10},
		{ChannelId: 3, Priority: 5},
	}

	for i := 0; i < 100; i++ {
		candidate, ok := selectChannelCandidate(candidates, false, []int{1})
		if !ok {
			t.Fatal("expected a candidate")
		}
		if candidate.ChannelId == 1 {
			t.Fatal("excluded channel was selected")
		}
		if candidate.Priority != 10 {
			t.Fatalf("expected same-priority fallback, got priority %d", candidate.Priority)
		}
	}
}

func TestRetrySafetyCandidateDegradesWhenPriorityLevelIsExhausted(t *testing.T) {
	candidates := []channelCandidate{
		{ChannelId: 1, Priority: 10},
		{ChannelId: 2, Priority: 5},
	}

	candidate, ok := selectChannelCandidate(candidates, false, []int{1})
	if !ok {
		t.Fatal("expected a lower-priority candidate")
	}
	if candidate.ChannelId != 2 {
		t.Fatalf("expected channel 2 after top priority was exhausted, got %d", candidate.ChannelId)
	}
}

func TestRetrySafetyCandidateRespectsZeroPriorityLevels(t *testing.T) {
	candidates := []channelCandidate{
		{ChannelId: 1, Priority: 0},
		{ChannelId: 2, Priority: -1},
	}

	candidate, ok := selectChannelCandidate(candidates, false, nil)
	if !ok {
		t.Fatal("expected a candidate")
	}
	if candidate.ChannelId != 1 {
		t.Fatalf("expected the zero-priority tier, got channel %d", candidate.ChannelId)
	}
}

func TestRetrySafetyCandidateIgnoreFirstPriority(t *testing.T) {
	candidates := []channelCandidate{
		{ChannelId: 1, Priority: 10},
		{ChannelId: 2, Priority: 5},
	}

	candidate, ok := selectChannelCandidate(candidates, true, nil)
	if !ok {
		t.Fatal("expected a candidate")
	}
	if candidate.ChannelId != 2 {
		t.Fatalf("expected the lower-priority tier, got channel %d", candidate.ChannelId)
	}
}

func TestRetrySafetyCandidateNoCandidateRemaining(t *testing.T) {
	candidates := []channelCandidate{
		{ChannelId: 1, Priority: 10},
	}

	if _, ok := selectChannelCandidate(candidates, false, []int{1}); ok {
		t.Fatal("expected no candidate after exclusions")
	}
}
