package billing

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/songquanpeng/one-api/common/logger"
	"github.com/songquanpeng/one-api/model"
)

type receiptState int

const (
	receiptActive receiptState = iota
	receiptRefunded
	receiptSettled
)

// PreConsumeReceipt records a pre-consumed quota reservation. Refund and Settle
// are idempotent so every exit path can safely attempt to reconcile the ledgers.
type PreConsumeReceipt struct {
	UserId  int
	TokenId int

	quota      int64
	cacheQuota int64

	mu    sync.Mutex
	state receiptState
	err   error
}

func NewPreConsumeReceipt(userId int, tokenId int, quota int64, cacheQuota int64) *PreConsumeReceipt {
	return &PreConsumeReceipt{
		UserId:     userId,
		TokenId:    tokenId,
		quota:      quota,
		cacheQuota: cacheQuota,
	}
}

// Quota returns the amount reserved in the user and token database ledgers.
func (r *PreConsumeReceipt) Quota() int64 {
	if r == nil {
		return 0
	}
	return r.quota
}

// CacheQuota returns the amount reserved in the cache ledger.
func (r *PreConsumeReceipt) CacheQuota() int64 {
	if r == nil {
		return 0
	}
	return r.cacheQuota
}

// Refund restores the reservation to all ledgers. Repeating the call is a no-op.
func (r *PreConsumeReceipt) Refund(ctx context.Context) error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	if r.state == receiptRefunded {
		err := r.err
		r.mu.Unlock()
		return err
	}
	if r.state == receiptSettled {
		r.mu.Unlock()
		return nil
	}
	r.state = receiptRefunded
	r.mu.Unlock()

	var firstErr error
	if r.quota > 0 {
		if err := model.PostConsumeTokenQuota(r.TokenId, -r.quota); err != nil {
			firstErr = fmt.Errorf("refund database quota: %w", err)
			logger.Error(ctx, firstErr.Error())
		}
	}
	if r.cacheQuota > 0 {
		if err := model.CacheIncreaseUserQuota(r.UserId, r.cacheQuota); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("refund cached quota: %w", err)
			}
			logger.Error(ctx, fmt.Sprintf("refund cached quota: %s", err.Error()))
		}
	}

	r.mu.Lock()
	r.err = firstErr
	r.mu.Unlock()
	return firstErr
}

// Settle turns the reservation into actual consumption. quotaDelta is the
// difference between the final charge and the amount held by this receipt.
// The same delta is applied to the database and cache ledgers.
func (r *PreConsumeReceipt) Settle(ctx context.Context, quotaDelta int64) error {
	if r == nil {
		return errors.New("pre-consume receipt is nil")
	}
	r.mu.Lock()
	if r.state != receiptActive {
		r.mu.Unlock()
		return nil
	}
	r.state = receiptSettled
	r.mu.Unlock()

	cacheDelta := quotaDelta + (r.quota - r.cacheQuota)
	var firstErr error
	if quotaDelta != 0 {
		if err := model.PostConsumeTokenQuota(r.TokenId, quotaDelta); err != nil {
			firstErr = fmt.Errorf("settle database quota: %w", err)
			logger.Error(ctx, firstErr.Error())
		}
	}
	if cacheDelta != 0 {
		if err := model.CacheChangeUserQuota(r.UserId, cacheDelta); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("settle cached quota: %w", err)
			}
			logger.Error(ctx, fmt.Sprintf("settle cached quota: %s", err.Error()))
		}
	}

	r.mu.Lock()
	r.err = firstErr
	r.mu.Unlock()
	return firstErr
}
