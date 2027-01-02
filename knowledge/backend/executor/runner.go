package executor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/gorm"
)

// Runner is configured by the Knowledge deployment, never from request fields.
// It handles one bounded execution per call and starts no polling loop.
type Runner struct {
	BackendDir    string
	Worker        string
	LeaseDuration time.Duration
	// ExecutionID restricts the queue to one online submission. Empty selects
	// the oldest eligible execution in the tenant for the standalone worker.
	ExecutionID string
	protected   bool
	textOnly    bool
}

// RunNext returns the claimed execution ID even if work stops partway through.
// The caller must not requeue it. A crashed worker is handled by expiry recovery.
func (r Runner) RunNext(ctx context.Context, db *gorm.DB, tenant int) (string, error) {
	child, err := r.prepare(ctx)
	if err != nil {
		return "", err
	}
	return r.runNext(ctx, db, tenant, child)
}

// Check runs the same local preflight as RunNext without touching the queue.
// Its result indicates whether the deployment can also process PDF batches.
func (r Runner) Check(ctx context.Context) (bool, error) {
	_, err := r.prepare(ctx)
	return err == nil && !r.textOnly, err
}

func (r *Runner) prepare(ctx context.Context) (func(context.Context) *exec.Cmd, error) {
	if !filepath.IsAbs(r.BackendDir) {
		return nil, ErrScope
	}
	// Check the deployment before consuming the single permitted attempt.
	python, err := exec.LookPath(filepath.Join(r.BackendDir, "venv", "bin", "python"))
	if err != nil {
		return nil, err
	}
	env, err := r.childEnvironment()
	if err != nil {
		return nil, err
	}
	child := func(ctx context.Context) *exec.Cmd {
		cmd := exec.CommandContext(ctx, python, "-E", "-s", "-B", "-m", "batch_child")
		cmd.Dir, cmd.Env = r.BackendDir, env
		return cmd
	}
	check := child(ctx)
	check.Args = append(check.Args, "--check")
	if err := check.Run(); err != nil {
		return nil, err
	}
	return child, nil
}

// Freeze the same deployment settings for preflight, every child and the Go
// publication guard. Do not forward user credentials or Python path overrides.
func (r *Runner) childEnvironment() ([]string, error) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("KNOWLEDGE_SECURITY_ENABLED"))) {
	case "1", "true", "yes":
		r.protected = true
	case "", "0", "false", "no":
		r.protected = false
	default:
		return nil, ErrScope
	}
	keys := []string{"KNOWLEDGE_DSN", "SYSTEM_URL", "META_URL", "MEILISEARCH_URL",
		"KNOWLEDGE_SEARCH_KEY", "KNOWLEDGE_SERVICE_CLIENT_SECRET"}
	if r.protected {
		keys = append(keys, "KNOWLEDGE_SECURITY_URL")
	}
	r.textOnly = os.Getenv("KNOWLEDGE_READER") == ""
	if !r.textOnly || os.Getenv("KNOWLEDGE_DOCREADER_PORT") != "" {
		keys = append(keys, "KNOWLEDGE_READER", "KNOWLEDGE_DOCREADER_PORT", "GRPC_AUTH_TOKEN")
	}
	env := []string{fmt.Sprintf("KNOWLEDGE_SECURITY_ENABLED=%t", r.protected)}
	for _, key := range keys {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return env, nil
}

func (r Runner) runNext(ctx context.Context, db *gorm.DB, tenant int, child func(context.Context) *exec.Cmd) (string, error) {
	// A caller transaction would hide the reservation from the child and
	// keep its locks across System, protection and index requests.
	if _, nested := db.Statement.ConnPool.(gorm.TxCommitter); nested {
		return "", ErrScope
	}
	a, err := r.claimNext(ctx, db, tenant)
	if err != nil || a == nil {
		return "", err
	}
	id := a.Lease.ExecutionID
	for {
		doc, err := a.advance(ctx, db, true)
		if err != nil || doc == nil {
			return id, err
		}
		if err := r.process(ctx, db, *doc, child); err != nil {
			// No further dispatch after an unconfirmed child result. Only
			// settle a proven terminal batch. Expiry handles unfinished work.
			if ctx.Err() != nil {
				return id, ctx.Err()
			}
			if stopErr := doc.Interrupt(ctx, db); stopErr != nil {
				return id, errors.Join(err, stopErr)
			}
			_, settleErr := a.advance(ctx, db, false)
			return id, errors.Join(err, settleErr)
		}
	}
}

// Claim the first pending item in frozen plan order and reserve its generation
// in the same transaction. The child only sees the committed pair.
func (a Attempt) advance(ctx context.Context, db *gorm.DB, dispatch bool) (*ReservedDocument, error) {
	var doc *ReservedDocument
	p := a.Grant.Pending
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		job, config, err := a.lockAttempt(ctx, tx)
		if err != nil {
			return err
		}
		batch, err := lockBatchProgress(tx, p, config)
		if err != nil {
			return err
		}
		if batch.unknown {
			// A cancellation marks all in-flight work uncertain. After
			// the child exits, require proof for every reserved version.
			if dispatch || !batch.canceled {
				return ErrScope
			}
			var outstanding []CleanupTarget
			if err := recoverBatch(tx, p.Actor.Tenant, job, &outstanding); err != nil {
				return err
			}
			if len(outstanding) > 0 {
				return ErrScope
			}
			return a.CloseCanceled(ctx, tx)
		}
		switch batch.state {
		case "canceled":
			return a.CloseCanceled(ctx, tx)
		case "succeeded", "partial_failed", "failed":
			return a.CloseSettled(ctx, tx)
		case "running":
			if batch.canceled || !dispatch {
				return ErrScope
			}
		default:
			return ErrScope
		}
		var item int64
		var key string
		for _, entry := range config.Entries {
			k := fmt.Sprintf("%d:%s", entry.ItemID, entry.SourceDigest)
			switch batch.items[k] {
			case "pending":
				if item == 0 {
					item, key = entry.ItemID, k
				}
			case "succeeded", "skipped", "failed":
			default:
				return ErrScope
			}
		}
		if item == 0 {
			return ErrScope
		}
		change := tx.Exec(`UPDATE knowledge_batch SET item_states=item_states||jsonb_build_object(?::text,'building'),
			updated_at=clock_timestamp() WHERE tenant=? AND library=? AND batch=?`, key, p.Actor.Tenant, p.Library, p.Batch)
		if change.Error != nil {
			return change.Error
		}
		if change.RowsAffected != 1 {
			return ErrScope
		}
		doc, err = a.ReserveDocument(ctx, tx, item)
		return err
	})
	if err != nil {
		return nil, err
	}
	return doc, nil
}

func (r Runner) process(ctx context.Context, db *gorm.DB, doc ReservedDocument, child func(context.Context) *exec.Cmd) error {
	// Bound pipe I/O even if the parser never responds. A renewal cannot
	// extend the lifetime of the System authorization.
	ctx, cancel := context.WithDeadline(ctx, doc.attempt.Grant.ExpiresAt)
	defer cancel()
	cmd := child(ctx)
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer out.Close()
	if err := cmd.Start(); err != nil {
		return err
	}
	result := doc.PublishDocument(ctx, db, r.protected, r.LeaseDuration, out, in)
	in.Close()
	out.Close()
	if result != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	// Commit is authoritative. A lost ACK or exit after commit must
	// never interrupt or republish that generation.
	if result == nil || errors.Is(result, ErrPublicationAckLost) {
		return nil
	}
	return errors.Join(result, waitErr)
}
