package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/ncecere/open-mcp-portal/internal/auth"
	"github.com/ncecere/open-mcp-portal/internal/automation"
	"github.com/ncecere/open-mcp-portal/internal/config"
	"github.com/ncecere/open-mcp-portal/internal/httpapi"
	"github.com/ncecere/open-mcp-portal/internal/providers"
	"github.com/ncecere/open-mcp-portal/internal/scim"
)

// cleanupLoop deletes expired sessions and sign-in states, and expired
// authorization states and consent links of delegated credentials. Deletes
// are idempotent, so every replica may run it; no leader election is needed.
func cleanupLoop(ctx context.Context, a *auth.Service, p *providers.Service, tokens *automation.Service, prov *scim.Service, log *slog.Logger) {
	t := time.NewTicker(cleanupInterval)
	defer t.Stop()
	for {
		sessions, logins, err := a.Cleanup(ctx)
		switch {
		case err != nil && ctx.Err() == nil:
			log.Warn("session cleanup failed", "err", err)
		case sessions+logins > 0:
			log.Debug("expired sessions deleted", "sessions", sessions, "loginStates", logins)
		}
		if n, err := p.Cleanup(ctx); err != nil && ctx.Err() == nil {
			log.Warn("connect request cleanup failed", "err", err)
		} else if n > 0 {
			log.Debug("expired connect requests and states deleted", "count", n)
		}
		if n, err := tokens.Cleanup(ctx); err != nil && ctx.Err() == nil {
			log.Warn("automation token clean-up failed", "err", err)
		} else if n > 0 {
			log.Debug("old automation tokens deleted", "count", n)
		}
		// Deprovisioning clean-up of deleted directory lives (decision 92):
		// SKIP LOCKED claims, bounded passes; contention retries next tick.
		if prov != nil {
			if res, err := prov.Cleanup(ctx); err != nil && ctx.Err() == nil {
				log.Warn("deprovisioning clean-up failed", "err", err)
			} else if res.Completed+res.Incomplete > 0 {
				log.Info("deprovisioning clean-up", "completed", res.Completed, "incomplete", res.Incomplete)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// waitLoops waits for tracked background loops to exit, bounded by timeout,
// so pool.Close() does not race against in-flight DB work on shutdown (#135).
func waitLoops(wg *sync.WaitGroup, timeout time.Duration, log *slog.Logger) {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		log.Warn("background loops did not exit before shutdown timeout", "timeout", timeout)
	}
}

// serve runs srv until ctx is cancelled or the server fails.
func serve(ctx context.Context, srv *http.Server, log *slog.Logger) error {
	serveErr := make(chan error, 1)
	go func() {
		log.Info("http listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
		close(serveErr)
	}()
	select {
	case err := <-serveErr:
		if err != nil {
			return fmt.Errorf("http server: %w", err)
		}
	case <-ctx.Done():
	}
	return nil
}

// shutdown drains traffic before stopping: readiness fails first so the load
// balancer removes the pod, then in-flight requests get SHUTDOWN_TIMEOUT to
// finish.
func shutdown(cfg config.Config, log *slog.Logger, health *httpapi.Health, servers ...*http.Server) error {
	log.Info("shutting down", "drain_delay", cfg.ShutdownDelay, "timeout", cfg.ShutdownTimeout)
	health.SetDraining()
	time.Sleep(cfg.ShutdownDelay)

	ctx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	var errs []error
	for _, srv := range servers {
		if err := srv.Shutdown(ctx); err != nil {
			errs = append(errs, fmt.Errorf("http shutdown (%s): %w", srv.Addr, err))
		}
	}
	if len(errs) == 0 {
		log.Info("shutdown complete")
	}
	return errors.Join(errs...)
}
