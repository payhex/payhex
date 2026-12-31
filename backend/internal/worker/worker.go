package worker

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/payhex/payhex/backend/internal/gateway"
	"github.com/payhex/payhex/backend/internal/kit"
)

// Runner executes all background work on exactly 2 clean standard-library ticker loops (zero gocron):
//  1. Strictly serial ledger & chain loop (scan -> expire -> check sweeps -> auto sweep -> watchdogs),
//     eliminating inter-job races and SQLite writer contention.
//  2. Independent 3s webhook outbox dispatch loop so slow merchant endpoints never stall chain scanning.
//
// All schedules operate strictly in UTC.
type Runner struct {
	svc     *gateway.Service
	alerter gateway.Alerter
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

func Start(parent context.Context, svc *gateway.Service, alerter gateway.Alerter) *Runner {
	ctx, cancel := context.WithCancel(parent)
	r := &Runner{svc: svc, alerter: alerter, cancel: cancel}

	r.wg.Add(2)
	go r.runLedgerLoop(ctx)
	go r.runWebhookLoop(ctx)
	return r
}

func (r *Runner) Shutdown() {
	r.cancel()
	r.wg.Wait()
}

func (r *Runner) safeCall(ctx context.Context, name string, fn func(context.Context) error) {
	if fn == nil {
		return
	}
	defer func() {
		if rec := recover(); rec != nil {
			msg := kit.RedactSensitive(fmt.Sprint(rec))
			slog.Error("worker panic", "task", name, "error", msg)
			if r.alerter != nil {
				r.alerter.Notify(ctx, "p0", "Background worker panic: "+name, msg)
			}
		}
	}()
	if err := fn(ctx); err != nil && ctx.Err() == nil {
		msg := kit.RedactSensitive(err.Error())
		slog.Error("worker failed", "task", name, "error", msg)
		if r.alerter != nil {
			r.alerter.Notify(ctx, "p1", "Background task failed: "+name, msg)
		}
	}
}

func (r *Runner) runLedgerLoop(ctx context.Context) {
	defer r.wg.Done()

	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	var (
		lastExpire     time.Time
		lastCheckSweep time.Time
		lastAutoSweep  time.Time
		lastWALCheck   time.Time
		lastGasCheck   time.Time
		lastDailyDay   string
	)

	step := func() {
		now := time.Now().UTC()

		// 1. Scan all configured EVM chains, including previously issued addresses (every 30s)
		r.safeCall(ctx, "scan_chains", r.svc.ScanAllChains)

		// 2. Expire stale zero-paid open orders and emit order.expired (every 60s)
		if now.Sub(lastExpire) >= 60*time.Second {
			r.safeCall(ctx, "expire_orders", r.svc.ExpireStaleOrders)
			lastExpire = now
		}

		// 3. Check pending sweep receipts (every 45s)
		if now.Sub(lastCheckSweep) >= 45*time.Second {
			r.safeCall(ctx, "check_sweeps", r.svc.CheckPendingSweeps)
			lastCheckSweep = now
		}

		// 4. Evaluate clean auto-sweep groups (every 10m; no-op in zero-hot-key mode)
		if now.Sub(lastAutoSweep) >= 10*time.Minute {
			r.safeCall(ctx, "auto_sweep", r.svc.RunAutoSweepTick)
			lastAutoSweep = now
		}

		// 5. SQLite WAL bloat monitor (every 10m)
		if now.Sub(lastWALCheck) >= 10*time.Minute {
			r.safeCall(ctx, "check_wal", r.svc.CheckWALHealth)
			lastWALCheck = now
		}

		// 6. Executor native gas balance monitor (every 15m)
		if now.Sub(lastGasCheck) >= 15*time.Minute {
			r.safeCall(ctx, "check_executor_gas", r.svc.CheckExecutorGas)
			lastGasCheck = now
		}

		// 7. Daily UTC 04:00 silent financial invariant watchdog + GC + PRAGMA optimize
		today := now.Format("2006-01-02")
		if now.Hour() >= 4 && lastDailyDay != today {
			r.safeCall(ctx, "daily_watchdog", r.svc.RunDailyWatchdog)
			lastDailyDay = today
		}
	}

	step()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			step()
		}
	}
}

func (r *Runner) runWebhookLoop(ctx context.Context) {
	defer r.wg.Done()

	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.safeCall(ctx, "dispatch_webhooks", r.svc.DispatchDueWebhooks)
		}
	}
}
