package handlers

import (
	"context"
	"crypto/sha256"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

const oauthCallbackDeduplicationTTL = 30 * time.Second

type oauthCallbackResult struct {
	done      chan struct{}
	expiresAt time.Time
	response  *huma.StreamResponse
	err       error
	waiters   int
}

type oauthCallbackDeduper struct {
	mu      sync.Mutex
	entries map[[sha256.Size]byte]*oauthCallbackResult
}

var sharedOAuthCallbackDeduper = oauthCallbackDeduper{
	entries: make(map[[sha256.Size]byte]*oauthCallbackResult),
}

func oauthCallbackKey(input *OAuthCallbackInput) [sha256.Size]byte {
	if input == nil {
		return sha256.Sum256(nil)
	}
	// Keep raw state and authorization codes out of the in-memory map key.
	return sha256.Sum256([]byte(strings.Join([]string{
		input.Platform, input.State, input.Code, input.Error,
	}, "\x00")))
}

// Do runs one callback per provider/state/code/error tuple. Concurrent
// duplicates wait for the first callback; completed results are replayed for
// a short window so provider/browser retries cannot consume state twice.
func (d *oauthCallbackDeduper) Do(
	ctx context.Context,
	input *OAuthCallbackInput,
	callback func() (*huma.StreamResponse, error),
) (*huma.StreamResponse, error) {
	key := oauthCallbackKey(input)
	d.mu.Lock()
	now := time.Now()
	for existingKey, result := range d.entries {
		if !result.expiresAt.IsZero() && !now.Before(result.expiresAt) {
			delete(d.entries, existingKey)
		}
	}
	if existing := d.entries[key]; existing != nil {
		existing.waiters++
		done := existing.done
		d.mu.Unlock()
		select {
		case <-done:
			return existing.response, existing.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	result := &oauthCallbackResult{done: make(chan struct{})}
	d.entries[key] = result
	d.mu.Unlock()

	response, err := callback()

	d.mu.Lock()
	result.response = response
	result.err = err
	result.expiresAt = time.Now().Add(oauthCallbackDeduplicationTTL)
	close(result.done)
	d.mu.Unlock()
	return response, err
}
