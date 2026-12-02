package logging

import (
	"context"

	"github.com/Jumpst3r/amberglow/backend/logsafe"
)

type requestIDKey struct{}
type jobKey struct{}
type userCtxKey struct{}

type jobInfo struct {
	id   string
	kind string
}

// WithRequestID attaches the HTTP correlation id to ctx. Every record logged
// with the returned context carries it as request_id.
func WithRequestID(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, requestIDKey{}, id)
}

// RequestID returns the correlation id attached by WithRequestID.
func RequestID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(requestIDKey{}).(string)
	return v
}

// WithJob attaches a background job to ctx. Records logged with the returned
// context carry job_id and job_type, so every line about one job — across
// stages and goroutines — can be pulled with a single filter.
func WithJob(ctx context.Context, id, kind string) context.Context {
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, jobKey{}, jobInfo{id: id, kind: kind})
}

// JobID returns the job id attached by WithJob.
func JobID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(jobKey{}).(jobInfo)
	return v.id
}

// WithUser attaches the acting account to ctx. Only a non-reversible
// reference is kept (see logsafe.User): account keys can be email addresses,
// and logs are readable by more people than the account record is.
func WithUser(ctx context.Context, key string) context.Context {
	if key == "" {
		return ctx
	}
	return context.WithValue(ctx, userCtxKey{}, logsafe.User(key))
}

// UserRef returns the user reference attached by WithUser.
func UserRef(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(userCtxKey{}).(string)
	return v
}
