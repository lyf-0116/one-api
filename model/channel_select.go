package model

import (
	"errors"
	"math/rand"
	"sort"
)

var ErrNoAvailableChannel = errors.New("no available channel")

type channelCandidate struct {
	ChannelId int
	Priority  int64
}

// selectChannelCandidate applies the retry exclusion set first, then picks a
// candidate from the highest remaining priority level. If ignoreFirstPriority
// is set, the highest remaining priority level is skipped when a lower level
// exists. Both the memory cache and the database path use this function so
// retries see the same candidate set regardless of MEMORY_CACHE_ENABLED.
func selectChannelCandidate(candidates []channelCandidate, ignoreFirstPriority bool, excludedChannelIds []int) (channelCandidate, bool) {
	if len(candidates) == 0 {
		return channelCandidate{}, false
	}

	excluded := make(map[int]struct{}, len(excludedChannelIds))
	for _, channelId := range excludedChannelIds {
		excluded[channelId] = struct{}{}
	}

	available := make([]channelCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		if _, ok := excluded[candidate.ChannelId]; ok {
			continue
		}
		available = append(available, candidate)
	}
	if len(available) == 0 {
		return channelCandidate{}, false
	}

	sort.SliceStable(available, func(i, j int) bool {
		return available[i].Priority > available[j].Priority
	})

	firstPriorityEnd := 1
	for firstPriorityEnd < len(available) && available[firstPriorityEnd].Priority == available[0].Priority {
		firstPriorityEnd++
	}

	start, end := 0, firstPriorityEnd
	if ignoreFirstPriority && firstPriorityEnd < len(available) {
		start, end = firstPriorityEnd, len(available)
	}
	return available[start+rand.Intn(end-start)], true
}
