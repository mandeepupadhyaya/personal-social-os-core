package handlers

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/stretchr/testify/require"
)

func TestOAuthCallbackDeduperCoalescesConcurrentDuplicates(t *testing.T) {
	const callers = 24
	deduper := &oauthCallbackDeduper{entries: make(map[[32]byte]*oauthCallbackResult)}
	input := &OAuthCallbackInput{Platform: "facebook", State: "state-value", Code: "authorization-code"}
	response := &huma.StreamResponse{}
	callbackErr := errors.New("callback failed")
	var executions atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	results := make([]*huma.StreamResponse, callers)
	errs := make([]error, callers)
	var wg sync.WaitGroup
	wg.Add(callers)

	for i := 0; i < callers; i++ {
		go func(index int) {
			defer wg.Done()
			results[index], errs[index] = deduper.Do(context.Background(), input, func() (*huma.StreamResponse, error) {
				executions.Add(1)
				close(started)
				<-release
				return response, callbackErr
			})
		}(i)
	}
	<-started

	key := oauthCallbackKey(input)
	deadline := time.Now().Add(2 * time.Second)
	for {
		deduper.mu.Lock()
		waiters := deduper.entries[key].waiters
		deduper.mu.Unlock()
		if waiters == callers-1 {
			break
		}
		if time.Now().After(deadline) {
			close(release)
			wg.Wait()
			t.Fatalf("only %d duplicate callbacks joined the in-flight request", waiters)
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	wg.Wait()

	require.EqualValues(t, 1, executions.Load())
	for i := range results {
		require.Same(t, response, results[i])
		require.ErrorIs(t, errs[i], callbackErr)
	}
}

func TestOAuthCallbackDeduperReplaysCompletedResultWithinTTL(t *testing.T) {
	deduper := &oauthCallbackDeduper{entries: make(map[[32]byte]*oauthCallbackResult)}
	input := &OAuthCallbackInput{Platform: "instagram", State: "s", Code: "c"}
	response := &huma.StreamResponse{}
	calls := 0
	callback := func() (*huma.StreamResponse, error) {
		calls++
		return response, nil
	}

	first, err := deduper.Do(context.Background(), input, callback)
	require.NoError(t, err)
	second, err := deduper.Do(context.Background(), input, callback)
	require.NoError(t, err)
	require.Same(t, first, second)
	require.Equal(t, 1, calls)
}
