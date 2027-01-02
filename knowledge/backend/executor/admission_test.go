package executor

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"testing"
	"time"

	"github.com/addp/common/execution"
)

type dropBindingAck struct{ io.Writer }

func (w dropBindingAck) Write(b []byte) (int, error) {
	if bytes.Contains(b, []byte(`"bound"`)) {
		return 0, io.ErrClosedPipe
	}
	return w.Writer.Write(b)
}

func TestOnlineAdmission(t *testing.T) {
	for _, phase := range []string{"success", "deny", "cancel", "digest", "change-user", "version", "revoke", "replace-directory", "ack-lost"} {
		t.Run(phase, func(t *testing.T) {
			db, batch, raw, schema := plannedFixture(t, 2)
			_, digest, err := execution.ParseKnowledgeBatch(raw)
			must(t, err)
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "venv/bin/python", "-m", "tests.batch_admission_probe", schema, batch, phase, digest)
			cmd.Dir = ".."
			input, err := cmd.StdinPipe()
			must(t, err)
			output, err := cmd.StdoutPipe()
			must(t, err)
			must(t, cmd.Start())
			var writer io.Writer = input
			if phase == "ack-lost" {
				writer = dropBindingAck{input}
			}
			var sent bytes.Buffer
			result := Admit(ctx, db, io.TeeReader(output, &sent), writer)
			input.Close()
			output.Close()
			if err := cmd.Wait(); err != nil {
				t.Fatalf("online probe failed: %v (executor: %v)", err, result)
			}
			if bytes.Contains(sent.Bytes(), []byte("addp_at_")) || bytes.Contains(sent.Bytes(), []byte("document 910")) {
				t.Fatal("user credential or document content crossed the pipe")
			}
			if (result == nil) != (phase == "success") || errors.Is(result, ErrBindingAckLost) != (phase == "ack-lost") {
				t.Fatal("unexpected binding outcome", result)
			}
			if phase == "replace-directory" {
				var replaced bool
				must(t, db.Raw("SELECT id<>1 FROM library_directory WHERE name='资料'").Row().Scan(&replaced))
				if !replaced || !errors.Is(result, ErrScope) {
					t.Fatal("expected replacement to invalidate binding", result)
				}
			}
			var job execution.TaskExecution
			must(t, executions(db).Where("source_task_id=?", batch).First(&job).Error)
			bound := phase == "success" || phase == "ack-lost"
			if job.Status != "pending" || job.Attempt != 0 || (job.ExecutionAuthorizationID != nil) != bound ||
				(job.AuthorizationExpiresAt != nil) != bound || *job.ActorPrincipalID != 11 || *job.ActorTenantMembershipID != 1 ||
				*job.IssuedAuthorizationVersion != 3 || (bound && *job.ExecutionAuthorizationID != 31) {
				t.Fatal("incorrect frozen identity or binding")
			}
			if bound {
				// The online process has exited. Only the machine-side child
				// can run now, including after the final acknowledgement was lost.
				r := Runner{Worker: "test", LeaseDuration: 20 * time.Second}
				id, err := r.runNext(ctx, db, 7, func(ctx context.Context) *exec.Cmd {
					return runnerProbe(ctx, schema, "success")
				})
				must(t, err)
				var published bool
				must(t, db.Raw(`SELECT state='succeeded' AND
					(SELECT count(*) FROM pdf_generation WHERE state='active' AND NOT writer_open)=2
					FROM knowledge_batch WHERE batch=?`, batch).Row().Scan(&published))
				if id != job.ExecutionID || !published {
					t.Fatal("bound execution did not publish after online exit")
				}
			}
			a, err := ClaimNext(ctx, db, 7, "test", time.Minute)
			must(t, err)
			if a != nil {
				t.Fatal("wrong claim decision after online confirmation")
			}
		})
	}
}
