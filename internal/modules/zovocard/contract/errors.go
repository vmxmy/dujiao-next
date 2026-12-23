package contract

import "errors"

var (
	ErrNotConfigured       = errors.New("zovocard is not configured")
	ErrConfigInvalid       = errors.New("zovocard config is invalid")
	ErrBindingNotFound     = errors.New("zovocard binding not found")
	ErrBindingInvalid      = errors.New("zovocard binding is invalid")
	ErrBindingExists       = errors.New("zovocard binding already exists for this sku")
	ErrTargetSupplied      = errors.New("zovocard target sku is reserved for supplied accounts")
	ErrTargetInvalid       = errors.New("zovocard target product or sku cannot hold card secrets")
	ErrCountInvalid        = errors.New("zovocard import count is out of range")
	ErrJobNotFound         = errors.New("zovocard import job not found")
	ErrJobNotRetryable     = errors.New("zovocard import job is not retryable")
	ErrJobInProgress       = errors.New("zovocard binding has an unfinished import job")
	ErrProviderRejected    = errors.New("zovocard rejected the request")
	ErrProviderUncertain   = errors.New("zovocard request result is uncertain")
	ErrProviderUnreachable = errors.New("zovocard is unreachable")
	ErrPersistFailed       = errors.New("zovocard import could not be saved")
	ErrReconcileInProgress = errors.New("zovocard reconcile is already running")
	ErrCDKNotVisible       = errors.New("zovocard cannot see the selected cdk")
)
