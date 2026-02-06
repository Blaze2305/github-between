package selector

import (
	"sync"
	"time"

	"github.com/blaze2305/github_proxy/metrics"
)

// CircuitState represents the state of a circuit breaker.
type CircuitState int

const (
	// CircuitClosed means the circuit is healthy and requests are allowed.
	CircuitClosed CircuitState = iota
	// CircuitOpen means the circuit is failing and requests are blocked.
	CircuitOpen
	// CircuitHalfOpen means the circuit is testing recovery with limited requests.
	CircuitHalfOpen
)

// CircuitBreaker implements the circuit breaker pattern for an app.
type CircuitBreaker struct {
	mu           sync.RWMutex
	state        CircuitState
	failures     int
	successes    int
	lastFailure  time.Time
	threshold    int           // failures before opening
	cooldown     time.Duration // time before half-open
	halfOpenMax  int           // successes needed to close from half-open
	appName      string
}

// CircuitBreakerConfig holds circuit breaker configuration.
type CircuitBreakerConfig struct {
	FailureThreshold int
	CooldownSeconds  int
	HalfOpenMax      int
}

// DefaultCircuitBreakerConfig returns sensible defaults.
func DefaultCircuitBreakerConfig() CircuitBreakerConfig {
	return CircuitBreakerConfig{
		FailureThreshold: 5,
		CooldownSeconds:  30,
		HalfOpenMax:      2,
	}
}

// NewCircuitBreaker creates a new circuit breaker.
func NewCircuitBreaker(appName string, cfg CircuitBreakerConfig) *CircuitBreaker {
	if cfg.FailureThreshold <= 0 {
		cfg.FailureThreshold = 5
	}
	if cfg.CooldownSeconds <= 0 {
		cfg.CooldownSeconds = 30
	}
	if cfg.HalfOpenMax <= 0 {
		cfg.HalfOpenMax = 2
	}

	return &CircuitBreaker{
		state:       CircuitClosed,
		threshold:   cfg.FailureThreshold,
		cooldown:    time.Duration(cfg.CooldownSeconds) * time.Second,
		halfOpenMax: cfg.HalfOpenMax,
		appName:     appName,
	}
}

// CanExecute returns true if the circuit allows requests.
func (cb *CircuitBreaker) CanExecute() bool {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	switch cb.state {
	case CircuitClosed:
		return true
	case CircuitOpen:
		// Check if cooldown has passed
		if time.Since(cb.lastFailure) >= cb.cooldown {
			cb.state = CircuitHalfOpen
			cb.successes = 0
			cb.updateMetrics()
			return true
		}
		return false
	case CircuitHalfOpen:
		return true
	default:
		return true
	}
}

// RecordSuccess records a successful request.
func (cb *CircuitBreaker) RecordSuccess() {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	switch cb.state {
	case CircuitHalfOpen:
		cb.successes++
		if cb.successes >= cb.halfOpenMax {
			cb.state = CircuitClosed
			cb.failures = 0
			cb.successes = 0
			cb.updateMetrics()
		}
	case CircuitClosed:
		// Reset failure count on success
		cb.failures = 0
	}
}

// RecordFailure records a failed request.
func (cb *CircuitBreaker) RecordFailure() {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	cb.failures++
	cb.lastFailure = time.Now()

	switch cb.state {
	case CircuitClosed:
		if cb.failures >= cb.threshold {
			cb.state = CircuitOpen
			cb.updateMetrics()
		}
	case CircuitHalfOpen:
		// Any failure in half-open goes back to open
		cb.state = CircuitOpen
		cb.successes = 0
		cb.updateMetrics()
	}
}

// State returns the current circuit state.
func (cb *CircuitBreaker) State() CircuitState {
	cb.mu.RLock()
	defer cb.mu.RUnlock()
	return cb.state
}

// Reset resets the circuit breaker to closed state.
func (cb *CircuitBreaker) Reset() {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	cb.state = CircuitClosed
	cb.failures = 0
	cb.successes = 0
	cb.updateMetrics()
}

// updateMetrics updates Prometheus metrics for the circuit breaker state.
// Must be called with lock held.
func (cb *CircuitBreaker) updateMetrics() {
	metrics.CircuitBreakerState.WithLabelValues(cb.appName).Set(float64(cb.state))
}
