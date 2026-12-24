package ai

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

var (
	sharedAITransport = &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   24,
		MaxConnsPerHost:       32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	modelCooldownMu sync.RWMutex
	modelCooldowns  = make(map[string]time.Time)
)

const maxModelCooldownEntries = 128

// SharedHTTPClient returns an http.Client backed by the package's pooled
// HTTP/2 keep-alive transport so concurrent users reuse upstream TLS sessions
// to Gemini, Groq, OpenRouter, and Mistral instead of re-handshaking per request.
func SharedHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	return &http.Client{
		Transport: sharedAITransport,
		Timeout:   timeout,
	}
}

type upstreamStatusError struct {
	provider   string
	statusCode int
}

func (e *upstreamStatusError) Error() string {
	return fmt.Sprintf("%s status %d", e.provider, e.statusCode)
}

func modelCooldownKey(provider, baseURL, model string) string {
	return strings.ToLower(strings.TrimSpace(provider)) + "|" +
		strings.TrimRight(strings.ToLower(strings.TrimSpace(baseURL)), "/") + "|" +
		strings.ToLower(strings.TrimSpace(model))
}

func isModelCoolingDown(key string) bool {
	if key == "" {
		return false
	}
	now := time.Now()
	modelCooldownMu.RLock()
	until, ok := modelCooldowns[key]
	modelCooldownMu.RUnlock()
	return ok && now.Before(until)
}

func cooldownDurationForStatus(statusCode int) time.Duration {
	switch {
	case statusCode == http.StatusTooManyRequests:
		return 60 * time.Second
	case statusCode == http.StatusNotFound || statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden:
		return 5 * time.Minute
	case statusCode >= 500 || statusCode == 0:
		return 20 * time.Second
	default:
		return 0
	}
}

func recordModelFailure(key string, statusCode int) {
	dur := cooldownDurationForStatus(statusCode)
	if key == "" || dur <= 0 {
		return
	}
	now := time.Now()
	modelCooldownMu.Lock()
	defer modelCooldownMu.Unlock()
	if len(modelCooldowns) >= maxModelCooldownEntries {
		for k, v := range modelCooldowns {
			if !now.Before(v) {
				delete(modelCooldowns, k)
			}
		}
		if len(modelCooldowns) >= maxModelCooldownEntries {
			for k := range modelCooldowns {
				delete(modelCooldowns, k)
				break
			}
		}
	}
	modelCooldowns[key] = now.Add(dur)
}

func recordModelSuccess(key string) {
	if key == "" {
		return
	}
	modelCooldownMu.Lock()
	delete(modelCooldowns, key)
	modelCooldownMu.Unlock()
}

func statusCodeFromError(err error) int {
	if err == nil {
		return 0
	}
	if se, ok := err.(*upstreamStatusError); ok {
		return se.statusCode
	}
	return 0
}

// resetModelCooldownsForTest clears the shared circuit breaker state in unit tests.
func resetModelCooldownsForTest() {
	modelCooldownMu.Lock()
	clear(modelCooldowns)
	modelCooldownMu.Unlock()
}
