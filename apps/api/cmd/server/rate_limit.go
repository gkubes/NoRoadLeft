package main

import (
	"net/http"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"golang.org/x/time/rate"
)

const (
	userRequestsPerSecond = 5
	userRequestBurst      = 60
	userBucketIdleTime    = 10 * time.Minute
)

type userRequestBucket struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

type userRateLimits struct {
	mu        sync.Mutex
	buckets   map[userID]userRequestBucket
	nextSweep time.Time
}

func (limits *userRateLimits) allow(user userID, clock func() time.Time) bool {
	limits.mu.Lock()
	defer limits.mu.Unlock()

	now := clock()

	if !now.Before(limits.nextSweep) {
		for id, bucket := range limits.buckets {
			if now.Sub(bucket.lastSeen) >= userBucketIdleTime {
				delete(limits.buckets, id)
			}
		}
		limits.nextSweep = now.Add(userBucketIdleTime)
	}

	bucket, ok := limits.buckets[user]
	if !ok {
		bucket.limiter = rate.NewLimiter(userRequestsPerSecond, userRequestBurst)
	}
	bucket.lastSeen = now
	limits.buckets[user] = bucket
	return bucket.limiter.AllowN(now, 1)
}

func (limits *userRateLimits) middleware(api huma.API) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		user := ctx.Context().Value(authenticatedUserKey{}).(userID)
		if !limits.allow(user, time.Now) {
			ctx.SetHeader("Retry-After", "1")
			ctx.SetHeader("Cache-Control", "no-store")
			huma.WriteErr(api, ctx, http.StatusTooManyRequests, "Account request rate exceeded. Try again shortly.")
			return
		}
		next(ctx)
	}
}

func documentRateLimit(_ *huma.OpenAPI, op *huma.Operation) {
	if response := op.Responses["429"]; response != nil {
		response.Headers = map[string]*huma.Param{
			"Retry-After": {
				Description: "Suggested wait in seconds before retrying.",
				Schema:      &huma.Schema{Type: "integer", Minimum: new(1.0)},
			},
		}
	}
}
