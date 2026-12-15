package main

import (
	"bytes"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

type fakeWriteCloser struct {
	buf    bytes.Buffer
	closed bool
}

func (f *fakeWriteCloser) Write(p []byte) (int, error) {
	if f.closed {
		return 0, errors.New("write on closed pipe")
	}
	return f.buf.Write(p)
}

func (f *fakeWriteCloser) Close() error {
	f.closed = true
	return nil
}

// fakeCodexSession returns a session that looks already started (so
// startLocked is a no-op and no real codex process is spawned), with the
// given JSON-RPC lines preloaded as responses. nextID starts at 1, so the
// first request readRateLimits sends has id 2, matching the preloads below.
func fakeCodexSession(lines ...string) (*codexSession, *fakeWriteCloser) {
	in := &fakeWriteCloser{}
	ch := make(chan []byte, 32)
	for _, line := range lines {
		ch <- []byte(line)
	}
	s := &codexSession{
		cmd:    &exec.Cmd{},
		in:     in,
		lines:  ch,
		done:   make(chan struct{}),
		nextID: 1,
	}
	return s, in
}

const codexErrResponse2 = `{"id":2,"error":{"code":-32603,"message":"failed to fetch codex rate limits: error sending request for url (https://chatgpt.com/backend-api/wham/usage)"}}`
const codexErrResponse3 = `{"id":3,"error":{"code":-32603,"message":"failed to fetch codex rate limits: error sending request for url (https://chatgpt.com/backend-api/wham/usage)"}}`
const codexEmptyResponse2 = `{"id":2,"result":{"rateLimits":{"primary":null,"secondary":null}}}`
const codexOKResponse3 = `{"id":3,"result":{"rateLimits":{"primary":{"usedPercent":9,"windowDurationMins":300,"resetsAt":1797158211},"secondary":{"usedPercent":11,"windowDurationMins":10080,"resetsAt":1797653837}}}}`
const codexAuthErrResponse2 = `{"id":2,"error":{"code":-32603,"message":"failed to fetch codex rate limits: GET https://chatgpt.com/backend-api/wham/usage failed: 401 Unauthorized; body={ \"error\": { \"message\": \"Encountered invalidated oauth token for user, failing request\", \"code\": \"token_revoked\" }, \"status\": 401 }"}}`

func zeroCodexRetryDelay(t *testing.T) {
	t.Helper()
	old := codexRetryDelay
	codexRetryDelay = 0
	t.Cleanup(func() { codexRetryDelay = old })
}

func TestCodexWaitSurfacesRPCErrorAsSameSessionRetry(t *testing.T) {
	s, _ := fakeCodexSession(codexErrResponse2)
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()

	result, retry, err := s.waitRateLimitsLocked(2, timer)
	if result != nil {
		t.Fatalf("expected no quotas, got %+v", result)
	}
	if retry != codexRetrySameSession {
		t.Fatalf("expected same-session retry, got %v", retry)
	}
	if err == nil || !strings.Contains(err.Error(), "failed to fetch codex rate limits") {
		t.Fatalf("expected the RPC error message to be surfaced, got %v", err)
	}
	if strings.HasPrefix(err.Error(), "Codex limits unavailable") {
		t.Fatalf("expected the RPC message without the duplicated generic prefix, got %q", err.Error())
	}
}

func TestCodexWaitAuthErrorRetriesFreshSession(t *testing.T) {
	s, _ := fakeCodexSession(codexAuthErrResponse2)
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()

	_, retry, err := s.waitRateLimitsLocked(2, timer)
	if retry != codexRetryFreshSession {
		t.Fatalf("expected fresh-session retry for a revoked token, got %v", retry)
	}
	if err == nil || !strings.Contains(err.Error(), "token_revoked") {
		t.Fatalf("expected the auth error to be surfaced, got %v", err)
	}
	if !codexAuthError("401 Unauthorized") || codexAuthError(codexErrResponse2) {
		t.Fatalf("codexAuthError misclassifies a plain or transient error")
	}
}

func TestCodexWaitEmptyResultRetriesSameSession(t *testing.T) {
	s, _ := fakeCodexSession(codexEmptyResponse2)
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()

	_, retry, err := s.waitRateLimitsLocked(2, timer)
	if retry != codexRetrySameSession {
		t.Fatalf("expected same-session retry, got %v", retry)
	}
	if err == nil || err.Error() != "Codex limits unavailable" {
		t.Fatalf("expected generic unavailable error, got %v", err)
	}
}

func TestCodexWaitProcessDeathRetriesFreshSession(t *testing.T) {
	s, _ := fakeCodexSession()
	close(s.done)
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()

	_, retry, err := s.waitRateLimitsLocked(2, timer)
	if retry != codexRetryFreshSession {
		t.Fatalf("expected fresh-session retry, got %v", retry)
	}
	if err == nil || err.Error() != "Codex limits unavailable" {
		t.Fatalf("expected generic unavailable error, got %v", err)
	}
}

func TestCodexWaitTimeoutDoesNotRetry(t *testing.T) {
	s, _ := fakeCodexSession()
	timer := time.NewTimer(5 * time.Millisecond)
	defer timer.Stop()

	_, retry, err := s.waitRateLimitsLocked(2, timer)
	if retry != codexRetryNone {
		t.Fatalf("expected no retry on timeout, got %v", retry)
	}
	if err == nil || err.Error() != "Codex limits timed out" {
		t.Fatalf("expected timeout error, got %v", err)
	}
}

func TestReadRateLimitsRetriesRPCErrorOnSameSession(t *testing.T) {
	zeroCodexRetryDelay(t)
	s, in := fakeCodexSession(codexErrResponse2, codexOKResponse3)

	result, err := s.readRateLimits(time.Minute)
	if err != nil {
		t.Fatalf("expected retry to succeed, got %v", err)
	}
	if len(result) != 2 {
		t.Fatalf("expected both windows after retry, got %+v", result)
	}
	if s.cmd == nil || in.closed {
		t.Fatalf("expected session to be kept after an RPC-error retry")
	}
	if !strings.Contains(in.buf.String(), `"id":2`) || !strings.Contains(in.buf.String(), `"id":3`) {
		t.Fatalf("expected both attempts to be written, got %q", in.buf.String())
	}
}

func TestReadRateLimitsSurfacesRPCErrorAfterRetryAndKeepsSession(t *testing.T) {
	zeroCodexRetryDelay(t)
	s, in := fakeCodexSession(codexErrResponse2, codexErrResponse3)

	_, err := s.readRateLimits(time.Minute)
	if err == nil || !strings.Contains(err.Error(), "wham/usage") {
		t.Fatalf("expected the upstream RPC error to be surfaced, got %v", err)
	}
	if s.cmd == nil || in.closed {
		t.Fatalf("expected session to be kept after RPC errors")
	}
}

func TestReadRateLimitsEmptyResultRetriesOnceOnSameSession(t *testing.T) {
	zeroCodexRetryDelay(t)
	s, in := fakeCodexSession(codexEmptyResponse2, codexOKResponse3)

	result, err := s.readRateLimits(time.Minute)
	if err != nil {
		t.Fatalf("expected retry after empty result to succeed, got %v", err)
	}
	if len(result) != 2 {
		t.Fatalf("expected both windows after retry, got %+v", result)
	}
	if s.cmd == nil || in.closed {
		t.Fatalf("expected session to be kept after an empty-result retry")
	}
}

func TestReadRateLimitsTimeoutResetsSession(t *testing.T) {
	zeroCodexRetryDelay(t)
	s, in := fakeCodexSession()

	_, err := s.readRateLimits(20 * time.Millisecond)
	if err == nil || err.Error() != "Codex limits timed out" {
		t.Fatalf("expected timeout error, got %v", err)
	}
	if s.cmd != nil || !in.closed {
		t.Fatalf("expected wedged session to be reset on timeout")
	}
}
