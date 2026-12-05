package errorhandler

import (
	"fmt"
	"log"
	"sync"
	"time"
)

// ErrorType represents different types of errors
type ErrorType string

const (
	ErrorTypeNetwork    ErrorType = "network"
	ErrorTypeTimeout    ErrorType = "timeout"
	ErrorTypeValidation ErrorType = "validation"
	ErrorTypeSystem     ErrorType = "system"
	ErrorTypeDataCenter ErrorType = "datacenter"
	ErrorTypeSpeedTest  ErrorType = "speedtest"
	ErrorTypeConfig     ErrorType = "config"
	ErrorTypeFileIO     ErrorType = "fileio"
)

// RetryPolicy defines retry behavior for different error types
type RetryPolicy struct {
	MaxRetries    int           `json:"max_retries"`
	InitialDelay  time.Duration `json:"initial_delay"`
	MaxDelay      time.Duration `json:"max_delay"`
	BackoffFactor float64       `json:"backoff_factor"`
	Jitter        bool          `json:"jitter"`
}

// ErrorHandler manages error handling, retries, and logging
type ErrorHandler struct {
	mu            sync.RWMutex
	retryPolicies map[ErrorType]*RetryPolicy
	errorStats    map[ErrorType]*ErrorStats
	logger        *StructuredLogger
	degraded      bool
	degradedUntil time.Time
}

// ErrorStats tracks statistics for each error type
type ErrorStats struct {
	TotalCount   int       `json:"total_count"`
	RetryCount   int       `json:"retry_count"`
	SuccessCount int       `json:"success_count"`
	LastOccurred time.Time `json:"last_occurred"`
	LastSuccess  time.Time `json:"last_success"`
}

// StructuredLogger provides structured logging capabilities
type StructuredLogger struct {
	mu     sync.Mutex
	logger *log.Logger
}

// New creates a new error handler with default policies
func New() *ErrorHandler {
	eh := &ErrorHandler{
		retryPolicies: make(map[ErrorType]*RetryPolicy),
		errorStats:    make(map[ErrorType]*ErrorStats),
		logger:        NewStructuredLogger(),
	}

	// Set default retry policies
	eh.setDefaultPolicies()

	return eh
}

// NewStructuredLogger creates a new structured logger
func NewStructuredLogger() *StructuredLogger {
	return &StructuredLogger{
		logger: log.New(log.Writer(), "", log.LstdFlags|log.Lshortfile),
	}
}

// setDefaultPolicies sets default retry policies for different error types
func (eh *ErrorHandler) setDefaultPolicies() {
	policies := map[ErrorType]*RetryPolicy{
		ErrorTypeNetwork: {
			MaxRetries:    3,
			InitialDelay:  1 * time.Second,
			MaxDelay:      10 * time.Second,
			BackoffFactor: 2.0,
			Jitter:        true,
		},
		ErrorTypeTimeout: {
			MaxRetries:    2,
			InitialDelay:  2 * time.Second,
			MaxDelay:      15 * time.Second,
			BackoffFactor: 2.0,
			Jitter:        true,
		},
		ErrorTypeDataCenter: {
			MaxRetries:    1,
			InitialDelay:  500 * time.Millisecond,
			MaxDelay:      2 * time.Second,
			BackoffFactor: 1.5,
			Jitter:        false,
		},
		ErrorTypeSpeedTest: {
			MaxRetries:    2,
			InitialDelay:  1 * time.Second,
			MaxDelay:      5 * time.Second,
			BackoffFactor: 1.5,
			Jitter:        true,
		},
		ErrorTypeValidation: {
			MaxRetries:    0, // Don't retry validation errors
			InitialDelay:  0,
			MaxDelay:      0,
			BackoffFactor: 1.0,
			Jitter:        false,
		},
		ErrorTypeSystem: {
			MaxRetries:    1,
			InitialDelay:  1 * time.Second,
			MaxDelay:      3 * time.Second,
			BackoffFactor: 2.0,
			Jitter:        false,
		},
		ErrorTypeConfig: {
			MaxRetries:    0, // Don't retry config errors
			InitialDelay:  0,
			MaxDelay:      0,
			BackoffFactor: 1.0,
			Jitter:        false,
		},
		ErrorTypeFileIO: {
			MaxRetries:    2,
			InitialDelay:  500 * time.Millisecond,
			MaxDelay:      2 * time.Second,
			BackoffFactor: 2.0,
			Jitter:        true,
		},
	}

	for errorType, policy := range policies {
		eh.retryPolicies[errorType] = policy
	}
}

// GetErrorStats returns error statistics for all error types
func (eh *ErrorHandler) GetErrorStats() map[ErrorType]*ErrorStats {
	eh.mu.RLock()
	defer eh.mu.RUnlock()

	result := make(map[ErrorType]*ErrorStats)
	for errorType, stats := range eh.errorStats {
		result[errorType] = &ErrorStats{
			TotalCount:   stats.TotalCount,
			RetryCount:   stats.RetryCount,
			SuccessCount: stats.SuccessCount,
			LastOccurred: stats.LastOccurred,
			LastSuccess:  stats.LastSuccess,
		}
	}

	return result
}

// IsInDegradedMode returns whether the system is in degraded mode
func (eh *ErrorHandler) IsInDegradedMode() bool {
	eh.mu.RLock()
	defer eh.mu.RUnlock()

	if !eh.degraded {
		return false
	}

	if time.Now().After(eh.degradedUntil) {
		eh.degraded = false
		eh.logger.LogInfo("Degraded mode automatically disabled", nil)
		return false
	}

	return true
}

// LogInfo logs an informational message
func (sl *StructuredLogger) LogInfo(message string, data map[string]interface{}) {
	sl.mu.Lock()
	defer sl.mu.Unlock()

	logEntry := fmt.Sprintf("[INFO] %s", message)
	if data != nil {
		logEntry += fmt.Sprintf(" | Data: %+v", data)
	}
	sl.logger.Println(logEntry)
}

